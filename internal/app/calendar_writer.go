package app

import (
	"context"
	"log"
	"time"
)

// CalendarWriter copies booking changes into hosts' external calendars.
type CalendarWriter interface {
	Run(ctx context.Context, now time.Time) error
}

// StartCalendarWriter runs writer now and then every interval. Failures are
// recorded per booking by the writer and retried with backoff, so an outage
// at the calendar provider never affects booking itself.
func StartCalendarWriter(ctx context.Context, name string, writer CalendarWriter, interval time.Duration) <-chan struct{} {
	done := make(chan struct{})
	if writer == nil || interval <= 0 {
		close(done)
		return done
	}

	go func() {
		defer close(done)
		run := func(now time.Time) {
			if err := writer.Run(ctx, now.UTC()); err != nil && ctx.Err() == nil {
				log.Printf("write %s calendars: %v", name, err)
			}
		}

		run(time.Now())
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				run(now)
			}
		}
	}()

	return done
}
