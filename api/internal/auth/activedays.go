package auth

import (
	"context"
	"log/slog"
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
		ctx, cancel := context.WithTimeout(context.Background(), activeDayTimeout)
		defer cancel()
		if err := s.users.RecordActiveDay(ctx, userID, day); err != nil {
			s.activeMu.Lock()
			if s.activeDays[userID] == day {
				delete(s.activeDays, userID)
			}
			s.activeMu.Unlock()
			slog.Warn("Failed to record an active day", "userId", userID, "day", day, "error", err)
		}
	}()
}
