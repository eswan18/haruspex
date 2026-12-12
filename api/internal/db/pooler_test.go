package db

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// TestBehindATransactionPooler runs the pool against a transaction-mode
// pooler (PgBouncer, which is what Neon's "-pooler" host is). It needs one
// to exist, so it is skipped unless POOLER_DATABASE_URL names it:
//
//	docker network create hx-pooler
//	docker run -d --name hx-pg --network hx-pooler -e POSTGRES_PASSWORD=pw postgres:17-alpine
//	docker run -d --name hx-bouncer --network hx-pooler -p 127.0.0.1:6543:5432 \
//	  -e DB_HOST=hx-pg -e DB_USER=postgres -e DB_PASSWORD=pw -e DB_NAME=postgres \
//	  -e POOL_MODE=transaction -e DEFAULT_POOL_SIZE=3 -e AUTH_TYPE=scram-sha-256 edoburu/pgbouncer
//	POOLER_DATABASE_URL='postgres://postgres:pw@127.0.0.1:6543/postgres?sslmode=disable' \
//	  go test ./internal/db -run TestBehindATransactionPooler -v
//
// AUTH_TYPE must be scram-sha-256. Postgres 14 and later store passwords as
// SCRAM, and with md5 PgBouncer cannot log in to the server ("server login
// failed: wrong password type"), so every query fails and the test reports
// that rather than anything about pooling.
//
// The pooler hands a server connection to another client as soon as the
// server says it is ready, so a query sent in two round trips can have its
// second half run on a connection that never saw the first. Many clients
// share few server connections here, which is what makes that happen.
//
// Queries outside a transaction are the ones at risk: the user lookup on
// every request is one. The old mode is run too, to show the test can see
// the failure it guards against.
func TestBehindATransactionPooler(t *testing.T) {
	base := os.Getenv("POOLER_DATABASE_URL")
	if base == "" {
		t.Skip("POOLER_DATABASE_URL is not set; see the comment for how to start a pooler")
	}

	run := func(t *testing.T, url string) (failed, wrong int64) {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		pool, err := Open(ctx, url)
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()

		var wg sync.WaitGroup
		for worker := 0; worker < 10; worker++ {
			wg.Add(1)
			go func(worker int) {
				defer wg.Done()
				for i := 0; i < 300; i++ {
					// Two shapes of statement, so a second half that lands on
					// another client's first half is visible as an error or
					// as someone else's answer.
					want := fmt.Sprintf("w%d-%d", worker, i)
					var got string
					var err error
					if i%2 == 0 {
						err = pool.QueryRow(ctx, `SELECT $1::text`, want).Scan(&got)
					} else {
						var n int
						err = pool.QueryRow(ctx, `SELECT $1::int + 1`, i).Scan(&n)
						got, want = fmt.Sprint(n), fmt.Sprint(i+1)
					}
					switch {
					case err != nil:
						atomic.AddInt64(&failed, 1)
					case got != want:
						atomic.AddInt64(&wrong, 1)
					}
				}
			}(worker)
		}
		wg.Wait()
		return failed, wrong
	}

	t.Run("the mode Open chooses: every query answers, with its own answer", func(t *testing.T) {
		failed, wrong := run(t, base)
		if failed != 0 || wrong != 0 {
			t.Fatalf("%d queries failed and %d got another query's answer, of 3000", failed, wrong)
		}
	})

	t.Run("row-level security's transaction still sets the user for its own queries", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		pool, err := Open(ctx, base)
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		var wg sync.WaitGroup
		var bad int64
		for worker := 1; worker <= 10; worker++ {
			wg.Add(1)
			go func(id int64) {
				defer wg.Done()
				for i := 0; i < 100; i++ {
					var got string
					err := pool.WithRLS(ctx, User(id), func(tx pgx.Tx) error {
						return tx.QueryRow(ctx, `SELECT current_setting('app.current_user_id', true)`).Scan(&got)
					})
					if err != nil || got != fmt.Sprint(id) {
						atomic.AddInt64(&bad, 1)
					}
				}
			}(int64(worker))
		}
		wg.Wait()
		if bad != 0 {
			t.Fatalf("%d of 1000 transactions did not see their own user", bad)
		}
	})

	t.Run("the two-round-trip mode fails here, which is why it is not used", func(t *testing.T) {
		separator := "?"
		if strings.Contains(base, "?") {
			separator = "&"
		}
		failed, wrong := run(t, base+separator+"default_query_exec_mode=describe_exec")
		t.Logf("describe_exec behind the pooler: %d failed, %d wrong answers, of 3000", failed, wrong)
		if failed == 0 && wrong == 0 {
			t.Skip("the old mode happened to survive this run; the pooler may not be in transaction mode")
		}
	})
}
