package notify

import (
	"context"
	"errors"
	"sync"
	"time"
)

// An announcement's fan-out (one publish per recipient, eight at a time) must
// finish once it has started. If it ran on the request's context, a browser
// that disconnected, or a request deadline, would cancel the publishes not
// yet made, and the only way to reach the rest would be to send the whole
// announcement again, mailing everyone who already had it a second time.
//
// So the fan-out runs on a context detached from the request's cancellation
// and deadline (context.WithoutCancel keeps its values, so log lines keep
// their request id), under a deadline of its own sized to the work. The
// request waits for it either way: the counts the admin is shown are always
// the final ones, and the HTTP server's graceful shutdown waits for the
// fan-out as it waits for any request in flight. When the server stops
// waiting, Drain (called through ops.Service.Wait) cancels what is left, so
// each recipient not reached is logged by user id rather than lost with the
// process. See DECISIONS.md, 82.

const (
	// maxFanOutTime caps an announcement's fan-out however large its
	// audience. At eight publishes at a time and a tenth of a second or so
	// each, two minutes is several thousand recipients; when Pub/Sub is
	// struggling, it is a few rounds of full retries, after which waiting
	// longer helps nobody and every recipient left is logged as missed.
	maxFanOutTime = 2 * time.Minute
)

var (
	// errFanOutDeadline is why an event fails when the fan-out's own
	// deadline passed before it could be published.
	errFanOutDeadline = errors.New("the fan-out's deadline passed before this event was published")
	// errShuttingDown is why an event fails when the server stopped before
	// it could be published.
	errShuttingDown = errors.New("the server shut down before this event was published")
)

// publishBudget is the longest one publish can take: every attempt running
// to its timeout, plus the waits between attempts.
func publishBudget() time.Duration {
	d := time.Duration(publishAttempts) * publishAttemptTimeout
	for _, b := range publishBackoff {
		d += b
	}
	return d
}

// fanOutTimeout is the deadline for publishing events at width at a time:
// enough for every round to run its publishes to the end of their retries,
// capped at maxFanOutTime.
func fanOutTimeout(events, width int) time.Duration {
	if width < 1 {
		width = 1
	}
	rounds := (events + width - 1) / width
	if rounds < 1 {
		rounds = 1
	}
	budget := publishBudget()
	if rounds > int(maxFanOutTime/budget) {
		return maxFanOutTime
	}
	return time.Duration(rounds) * budget
}

// fanOut is one fan-out in progress, for Drain.
type fanOut struct {
	cancel context.CancelCauseFunc
	done   chan struct{}
}

// fanOuts is the set of fan-outs in progress. The zero value is ready.
type fanOuts struct {
	mu  sync.Mutex
	set map[*fanOut]struct{}
}

func (s *fanOuts) add(f *fanOut) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.set == nil {
		s.set = map[*fanOut]struct{}{}
	}
	s.set[f] = struct{}{}
}

func (s *fanOuts) remove(f *fanOut) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.set, f)
}

func (s *fanOuts) snapshot() []*fanOut {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*fanOut, 0, len(s.set))
	for f := range s.set {
		out = append(out, f)
	}
	return out
}

// startFanOut returns the context to publish events on, detached from ctx's
// cancellation and deadline and bounded by its own, and the function to call
// once the fan-out's last line is logged. Until then Drain can see it.
func (n *Notifier) startFanOut(ctx context.Context, events int) (context.Context, time.Duration, func()) {
	width := widthFor(n.Publisher)
	limit := fanOutTimeout(events, width)
	if n.fanOutTimeout != nil {
		limit = n.fanOutTimeout(events, width)
	}
	timed, stopTimer := context.WithTimeoutCause(context.WithoutCancel(ctx), limit, errFanOutDeadline)
	fctx, cancel := context.WithCancelCause(timed)
	f := &fanOut{cancel: cancel, done: make(chan struct{})}
	n.running.add(f)
	return fctx, limit, func() {
		cancel(nil)
		stopTimer()
		n.running.remove(f)
		close(f.done)
	}
}

// Drain is for shutdown. It waits for the announcement fan-outs in progress
// to finish, until ctx is done; then it cancels those still going, so each
// fails its remaining publishes at once and logs every recipient it did not
// reach, and waits for them to finish logging. Fan-outs that start after
// Drain was called are not waited for. ops.Service.Wait calls it.
func (n *Notifier) Drain(ctx context.Context) {
	pending := n.running.snapshot()
wait:
	for _, f := range pending {
		select {
		case <-f.done:
		case <-ctx.Done():
			break wait
		}
	}
	for _, f := range pending {
		f.cancel(errShuttingDown)
	}
	for _, f := range pending {
		<-f.done
	}
}
