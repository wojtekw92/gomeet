package calendar

import (
	"context"
	"fmt"
	"sort"

	"gomeet/internal/calendarwrite"
)

type Client interface {
	FetchCalendar(ctx context.Context, source Source) ([]byte, error)
}

type SyncService struct {
	client Client
}

func NewSyncService(client Client) SyncService {
	return SyncService{client: client}
}

func (s SyncService) Sync(ctx context.Context, req SyncRequest) (SyncResult, error) {
	if s.client == nil {
		return SyncResult{}, fmt.Errorf("calendar client is required")
	}
	if !req.Until.After(req.From) {
		return SyncResult{}, fmt.Errorf("sync range end must be after start")
	}

	busy := make([]BusyWindow, 0)
	for _, source := range req.Sources {
		data, err := s.client.FetchCalendar(ctx, source)
		if err != nil {
			return SyncResult{}, fmt.Errorf("fetch calendar %q: %w", source.UID, err)
		}

		parsed, err := ParseICal(ParseRequest{
			Source: source,
			From:   req.From,
			Until:  req.Until,
			Data:   data,
		})
		if err != nil {
			return SyncResult{}, fmt.Errorf("parse calendar %q: %w", source.UID, err)
		}
		for _, window := range parsed.Busy {
			// GoMeet's own bookings already block their slots, and must stop
			// blocking as soon as they are cancelled, not at the next import.
			if calendarwrite.IsGoMeetEventUID(window.EventUID) {
				continue
			}
			busy = append(busy, window)
		}
	}

	sort.Slice(busy, func(i, j int) bool {
		if busy[i].Start.Equal(busy[j].Start) {
			return busy[i].End.Before(busy[j].End)
		}

		return busy[i].Start.Before(busy[j].Start)
	})

	return SyncResult{Busy: busy}, nil
}
