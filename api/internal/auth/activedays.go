package auth

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"
)

// activeDayTimeout bounds the background write.
const activeDayTimeout = 10 * time.Second

// recordActiveDay notes that the user used the app today (UTC), for the
// admin Stats page (lib/active-days.ts). It is called for the REAL user on
// every cookie-authenticated request: an impersonating admin is recorded as
// themselves, never as the person they are looking around as. Bearer
// requests do not record, as MCP calls did not.
//
// The request never waits on it. This process writes at most once per user
// per day; a failure is logged and the mark forgotten so a later request
// tries again.
func (s *Service) recordActiveDay(userID int64) {
	day := s.now().UTC().Format("2006-01-02")

	s.activeMu.Lock()
	if s.activeDays[userID] == day {
		s.activeMu.Unlock()
		return
	}
	s.activeDays[userID] = day
	s.activeMu.Unlock()

	s.background.Add(1)
	go func() {
		defer s.background.Done()
		// A panic here must not take the process down from this goroutine.
		// It counts as a failed write: the mark is forgotten so a later
		// request tries again.
		defer func() {
			if rec := recover(); rec != nil {
				s.forgetActiveDay(userID, day)
				slog.Error("Recording an active day panicked", "userId", userID, "day", day,
					"panic", fmt.Sprint(rec), "stack", string(debug.Stack()))
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), activeDayTimeout)
		defer cancel()
		if err := s.users.RecordActiveDay(ctx, userID, day); err != nil {
			s.forgetActiveDay(userID, day)
			slog.Warn("Failed to record an active day", "userId", userID, "day", day, "error", err)
		}
	}()
}

// forgetActiveDay drops the mark for userID, if it is still day's.
func (s *Service) forgetActiveDay(userID int64, day string) {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	if s.activeDays[userID] == day {
		delete(s.activeDays, userID)
	}
}
