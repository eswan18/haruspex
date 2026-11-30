package db

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgproto3"
)

// These tests put the TLS rule against a real handshake. The server is a
// stand-in for Postgres that answers the SSLRequest and then presents a
// certificate: the refusal happens before Postgres would say anything else,
// so no database is needed. Its certificates come from a CA made here, which
// no system trusts.

// testCA is a certificate authority made for one test.
type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	file string // the CA's certificate as PEM, for sslrootcert
}

func newTestCA(t *testing.T) testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "haruspex test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return testCA{cert: cert, key: key, file: file}
}

// serverCert is a server certificate for dnsName, signed by the CA.
func (ca testCA) serverCert(t *testing.T, dnsName string) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: dnsName},
		DNSNames:     []string{dnsName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// attempt is what the stand-in server saw of one connection.
type attempt struct {
	plaintext bool  // the first message was a startup message, not an SSLRequest
	handshake error // for an SSLRequest: nil if the TLS handshake completed
}

// startTLSServer listens on loopback and reports each connection's attempt.
func startTLSServer(t *testing.T, cert tls.Certificate) (port string, attempts <-chan attempt) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	seen := make(chan attempt, 8)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
				msg, err := pgproto3.NewBackend(conn, conn).ReceiveStartupMessage()
				if err != nil {
					seen <- attempt{handshake: err}
					return
				}
				if _, ok := msg.(*pgproto3.SSLRequest); !ok {
					seen <- attempt{plaintext: true}
					return
				}
				if _, err := conn.Write([]byte{'S'}); err != nil {
					seen <- attempt{handshake: err}
					return
				}
				tlsConn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}})
				seen <- attempt{handshake: tlsConn.Handshake()}
			}()
		}
	}()
	_, port, _ = net.SplitHostPort(ln.Addr().String())
	return port, seen
}

// connect opens one connection the way Open's pool would, except that every
// host name resolves to the stand-in server on loopback. The TLS settings,
// server name included, are the ones parseConfig made.
func connect(t *testing.T, connString string) error {
	t.Helper()
	cfg, err := parseConfig(connString)
	if err != nil {
		t.Fatalf("parseConfig: %v", err)
	}
	cc := cfg.ConnConfig
	cc.LookupFunc = func(context.Context, string) ([]string, error) { return []string{"127.0.0.1"}, nil }
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, cc)
	if err == nil {
		_ = conn.Close(ctx)
	}
	return err
}

func nextAttempt(t *testing.T, attempts <-chan attempt) attempt {
	t.Helper()
	select {
	case a := <-attempts:
		return a
	case <-time.After(10 * time.Second):
		t.Fatal("the server saw no connection")
		return attempt{}
	}
}

// noMoreAttempts fails if the client tried again, in plaintext or otherwise.
func noMoreAttempts(t *testing.T, attempts <-chan attempt) {
	t.Helper()
	select {
	case a := <-attempts:
		t.Errorf("the client tried again after being refused: %+v", a)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestARemoteServerWithAnUntrustedCertificateIsRefused(t *testing.T) {
	ca := newTestCA(t)
	port, attempts := startTLSServer(t, ca.serverCert(t, "db.example.test"))

	err := connect(t, "postgres://u:hunter2@db.example.test:"+port+"/d")
	if err == nil {
		t.Fatal("connected to a server whose certificate no system trusts")
	}
	var verification *tls.CertificateVerificationError
	if !errors.As(err, &verification) {
		t.Errorf("want a certificate verification failure, got: %v", err)
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("the error carries the password: %v", err)
	}

	a := nextAttempt(t, attempts)
	if a.plaintext {
		t.Fatal("the client spoke plaintext")
	}
	if a.handshake == nil {
		t.Error("the server saw the handshake complete; the client should have aborted it")
	}
	noMoreAttempts(t, attempts)
}

func TestTheSameServerIsAcceptedWhenItsCAIsTrusted(t *testing.T) {
	// The control for the test above: the same server and certificate, with
	// only the trust changed, completes the handshake. So the refusal there
	// was the certificate's, not the stand-in's.
	ca := newTestCA(t)
	port, attempts := startTLSServer(t, ca.serverCert(t, "db.example.test"))

	// No sslmode, so the rule's verify-full applies, against this CA.
	_ = connect(t, "postgres://u:p@db.example.test:"+port+"/d?sslrootcert="+ca.file)

	if a := nextAttempt(t, attempts); a.plaintext || a.handshake != nil {
		t.Fatalf("want a completed handshake, got %+v", a)
	}
}

func TestACertificateForAnotherHostIsRefused(t *testing.T) {
	// verify-full, not verify-ca: a certificate from a trusted CA is not
	// enough if it names another host.
	ca := newTestCA(t)
	port, attempts := startTLSServer(t, ca.serverCert(t, "other.example.test"))

	err := connect(t, "postgres://u:p@db.example.test:"+port+"/d?sslrootcert="+ca.file)
	if err == nil {
		t.Fatal("connected to a server whose certificate names another host")
	}
	var hostname x509.HostnameError
	if !errors.As(err, &hostname) {
		t.Errorf("want a host name mismatch, got: %v", err)
	}
	if a := nextAttempt(t, attempts); a.plaintext || a.handshake == nil {
		t.Errorf("want an aborted handshake, got %+v", a)
	}
	noMoreAttempts(t, attempts)
}

func TestAnExplicitSSLModeIsTakenAtItsWord(t *testing.T) {
	// The documented way out: sslmode=require in the URL is TLS without
	// verification, as pgx and libpq define it.
	ca := newTestCA(t)
	port, attempts := startTLSServer(t, ca.serverCert(t, "db.example.test"))

	_ = connect(t, "postgres://u:p@db.example.test:"+port+"/d?sslmode=require")

	if a := nextAttempt(t, attempts); a.plaintext || a.handshake != nil {
		t.Fatalf("want a completed, unverified handshake, got %+v", a)
	}
}

func TestALoopbackServerIsReachedWithoutTLS(t *testing.T) {
	ca := newTestCA(t)
	port, attempts := startTLSServer(t, ca.serverCert(t, "db.example.test"))

	_ = connect(t, "postgres://u:p@127.0.0.1:"+port+"/d")

	if a := nextAttempt(t, attempts); !a.plaintext {
		t.Fatalf("want a plaintext startup message, got %+v", a)
	}
}
