package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"gomeet/internal/calendar"
)

const DefaultCalendarSyncInterval = 15 * time.Minute

type CalendarSyncRepository interface {
	ListEnabledCalendarSources() ([]calendar.Source, error)
	ReplaceCalendarBusyWindows(calendar.Source, []calendar.BusyWindow) error
	SaveCalendarSyncResult(calendar.Source) error
}

func StartCalendarSync(ctx context.Context, repo CalendarSyncRepository, client calendar.Client, interval time.Duration, recordRun func(time.Time)) <-chan struct{} {
	done := make(chan struct{})
	if repo == nil || client == nil || interval <= 0 {
		close(done)
		return done
	}

	go func() {
		defer close(done)
		run := func(now time.Time) {
			now = now.UTC()
			if recordRun != nil {
				recordRun(now)
			}
			if _, err := SyncEnabledCalendars(ctx, repo, client, now); err != nil {
				log.Printf("sync enabled calendars: %v", err)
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

func SyncEnabledCalendars(ctx context.Context, repo CalendarSyncRepository, client calendar.Client, now time.Time) (int, error) {
	sources, err := repo.ListEnabledCalendarSources()
	if err != nil {
		return 0, fmt.Errorf("list enabled calendar sources: %w", err)
	}

	service := calendar.NewSyncService(client)
	errs := make([]error, 0)
	for _, source := range sources {
		unlock := calendar.LockSourceSync(source.UID)
		result, syncErr := service.Sync(ctx, calendar.SyncRequest{
			Sources: []calendar.Source{source},
			From:    now.AddDate(0, 0, -1),
			Until:   now.AddDate(1, 0, 0),
		})
		if syncErr == nil {
			syncErr = repo.ReplaceCalendarBusyWindows(source, result.Busy)
		}
		if syncErr == nil {
			unlock()
			continue
		}

		source.LastSyncAt = now
		source.LastSyncResult = syncErr.Error()
		if saveErr := repo.SaveCalendarSyncResult(source); saveErr != nil {
			syncErr = errors.Join(syncErr, saveErr)
		}
		unlock()
		errs = append(errs, fmt.Errorf("sync calendar %q: %w", source.UID, syncErr))
	}

	return len(sources), errors.Join(errs...)
}
