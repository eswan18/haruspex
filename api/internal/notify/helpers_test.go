package notify

import (
	"io"
	"log/slog"
	"time"
)

const (
	testBase   = "https://haruspex.test"
	testSecret = "test-secret"
	fixedID    = "11111111-2222-4333-8444-555555555555"
)

var fixedNow = time.Date(2026, 11, 27, 12, 34, 56, 789_000_000, time.UTC)

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func testBuilder() *Builder {
	b := NewBuilder(testBase, testSecret)
	b.Now = func() time.Time { return fixedNow }
	b.NewID = func() string { return fixedID }
	return b
}

var (
	alice = Recipient{ID: 11, Email: "alice@example.com", Name: "Alice"}
	bob   = Recipient{ID: 12, Email: "bob@example.com", Name: "Bob"}
)
