package auth

import (
	"context"
	"strings"
	"sync"
	"testing"
)

// panickingDays is a user store whose active-day write panics.
type panickingDays struct {
	*MemoryUserStore
	mu    sync.Mutex
	calls int
}

func (p *panickingDays) RecordActiveDay(context.Context, int64, string) error {
	p.mu.Lock()
	p.calls++
	p.mu.Unlock()
	panic("active day store exploded")
}

func (p *panickingDays) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func TestRecordActiveDaySurvivesAPanic(t *testing.T) {
	logs := captureLogs(t)
	c := newClock()
	store := &panickingDays{MemoryUserStore: NewMemoryUserStore()}
	svc := New(Options{Config: baseConfig("http://identity.invalid"), Users: store, Now: c.Now})

	svc.recordActiveDay(7)
	svc.Wait() // returns, so the goroutine finished rather than taking the process with it

	if !strings.Contains(logs.String(), "Recording an active day panicked") ||
		!strings.Contains(logs.String(), "active day store exploded") {
		t.Fatalf("the panic was not logged: %s", logs.String())
	}
	// Like a failed write, the mark is forgotten so a later request tries
	// again.
	svc.recordActiveDay(7)
	svc.Wait()
	if got := store.count(); got != 2 {
		t.Fatalf("RecordActiveDay called %d times, want 2", got)
	}
}
