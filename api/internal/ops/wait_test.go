package ops_test

import (
	"context"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/notify"
	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
)

// drainingNotifier records how Wait drains it.
type drainingNotifier struct {
	opstest.FakeNotifier
	drained  int
	deadline time.Duration
}

func (d *drainingNotifier) Drain(ctx context.Context) {
	d.drained++
	if dl, ok := ctx.Deadline(); ok {
		d.deadline = time.Until(dl)
	}
}

// At shutdown main calls Wait, which must reach announcements still
// publishing (notify.Notifier.Drain) and give them only a short grace: the
// HTTP server has already waited for them for most of the pod's thirty
// seconds.
func TestWaitDrainsAnnouncementsStillPublishing(t *testing.T) {
	d := &drainingNotifier{}
	svc := ops.New(ops.Options{Notifier: d})
	svc.Wait()
	if d.drained != 1 {
		t.Fatalf("Drain called %d times, want 1", d.drained)
	}
	if d.deadline <= 0 || d.deadline > 5*time.Second {
		t.Errorf("Drain's grace = %v, want at most five seconds", d.deadline)
	}
	var _ interface{ Drain(context.Context) } = (*notify.Notifier)(nil)
}
