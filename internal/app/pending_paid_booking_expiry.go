package app

import (
	"context"
	"log"
	"time"
)

const DefaultPendingPaidBookingExpiryInterval = time.Minute

type PendingPaidBookingExpirer interface {
	ExpirePendingPaidBookings(now time.Time) (int64, error)
}

func StartPendingPaidBookingExpiry(ctx context.Context, repo PendingPaidBookingExpirer, interval time.Duration) <-chan struct{} {
	return StartPendingPaidBookingExpiryWithStatus(ctx, repo, interval, nil)
}

func StartPendingPaidBookingExpiryWithStatus(ctx context.Context, repo PendingPaidBookingExpirer, interval time.Duration, recordRun func(time.Time)) <-chan struct{} {
	done := make(chan struct{})
	if repo == nil || interval <= 0 {
		close(done)
		return done
	}

	go func() {
		defer close(done)

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				now = now.UTC()
				if recordRun != nil {
					recordRun(now)
				}
				if _, err := repo.ExpirePendingPaidBookings(now); err != nil {
					log.Printf("expire pending paid bookings: %v", err)
				}
			}
		}
	}()

	return done
}
