package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/eswan18/haruspex/api/internal/db"
	"github.com/jackc/pgx/v5/pgtype"
)

// A committed claim fences all replicas before a single-use grant goes to
// Identity. No connection is held during the HTTP call. A crashed owner's
// claim expires after its request deadline and a short recovery interval.
type sharedRefresh struct {
	db   *db.Pool
	call func(context.Context, string) (tokenResponse, error)
}

type savedRefresh struct {
	Tokens  tokenResponse
	Outcome refreshOutcome
}

func (s sharedRefresh) run(ctx context.Context, grant, proof string) (tokenResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, refreshTimeout+5*time.Second)
	defer cancel()
	key := sha256.Sum256([]byte(grant))
	var owner pgtype.UUID
	rand.Read(owner.Bytes[:])
	owner.Valid = true
	tag, err := s.db.Exec(ctx, `
		WITH expired AS (
			DELETE FROM browser_refresh_claims WHERE grant_hash IN (
				SELECT grant_hash FROM browser_refresh_claims WHERE expires_at <= now()
				AND grant_hash <> $1 ORDER BY expires_at LIMIT 64 FOR UPDATE SKIP LOCKED
			)
		)
		INSERT INTO browser_refresh_claims (grant_hash, owner, expires_at)
		VALUES ($1, $2, now() + interval '45 seconds')
		ON CONFLICT (grant_hash) DO UPDATE SET owner = EXCLUDED.owner,
		    expires_at = EXCLUDED.expires_at, result = NULL
		WHERE browser_refresh_claims.expires_at <= now()`, key[:], owner)
	if err != nil {
		return tokenResponse{}, err
	}
	// Neither the stored digest nor the database contents suffice to open
	// the result. Replaying it requires the same grant and companion cookie.
	secret := refreshPairHash(grant, proof)
	block, err := aes.NewCipher(secret[:])
	if err != nil {
		return tokenResponse{}, err
	}
	box, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return tokenResponse{}, err
	}
	if tag.RowsAffected() == 0 {
		return s.wait(ctx, key[:], box)
	}

	tokens, callErr := s.call(ctx, grant)
	saved := savedRefresh{Tokens: tokens, Outcome: refreshSucceeded}
	ttl := int(refreshMemory.Seconds())
	if errors.Is(callErr, errRefreshRejected) {
		saved.Outcome = refreshRejected
	} else if callErr != nil {
		saved.Outcome = refreshFailed
		ttl = int(refreshFailureMemory.Seconds())
	}
	data, err := json.Marshal(saved)
	if err != nil {
		return tokenResponse{}, err
	}
	sealed := box.Seal(nil, nil, data, key[:])
	_, err = s.db.Exec(ctx, `UPDATE browser_refresh_claims SET result = $3,
		expires_at = now() + make_interval(secs => $4)
		WHERE grant_hash = $1 AND owner = $2`, key[:], owner, sealed, float64(ttl))
	if err != nil {
		// Identity may already have rotated. Deliver its answer to the
		// initiating browser even when the cache write failed.
		slog.WarnContext(ctx, "Could not save refresh result for other replicas")
	}
	return tokens, callErr
}

func (s sharedRefresh) wait(ctx context.Context, key []byte, box cipher.AEAD) (tokenResponse, error) {
	for delay := 100 * time.Millisecond; ; delay = min(2*delay, time.Second) {
		var sealed []byte
		err := s.db.QueryRow(ctx, `SELECT result FROM browser_refresh_claims
			WHERE grant_hash = $1 AND expires_at > now()`, key).Scan(&sealed)
		if err != nil {
			return tokenResponse{}, err
		}
		if sealed != nil {
			if len(sealed) < box.Overhead() {
				return tokenResponse{}, errors.New("invalid cached refresh")
			}
			data, err := box.Open(nil, nil, sealed, key)
			if err != nil {
				return tokenResponse{}, errors.New("refresh belongs to a different cookie pair")
			}
			var saved savedRefresh
			if err := json.Unmarshal(data, &saved); err != nil {
				return tokenResponse{}, err
			}
			switch saved.Outcome {
			case refreshSucceeded:
				return saved.Tokens, nil
			case refreshRejected:
				return tokenResponse{}, errRefreshRejected
			default:
				return tokenResponse{}, errors.New("previous renewal temporarily failed")
			}
		}
		select {
		case <-ctx.Done():
			return tokenResponse{}, ctx.Err()
		case <-time.After(delay):
		}
	}
}
