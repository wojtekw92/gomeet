package sqlite

import (
	"database/sql"
	"testing"
	"time"

	"gomeet/internal/calendar"
	"gomeet/internal/calendarwrite"
	"gomeet/internal/google"
)

func newGoogleTestRepo(t *testing.T) BookingRepository {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return NewBookingRepository(db)
}

func TestGoogleConnectionSaveLoadAndDelete(t *testing.T) {
	repo := newGoogleTestRepo(t)
	now := time.Date(2026, 10, 5, 10, 0, 0, 0, time.UTC)

	_, ok, err := repo.LoadGoogleConnection("system")
	if err != nil || ok {
		t.Fatalf("LoadGoogleConnection before save = ok %v err %v", ok, err)
	}

	err = repo.SaveGoogleConnection(google.Connection{
		HostUserUID:          "system",
		GoogleEmail:          "host@example.com",
		RefreshToken:         "refresh-1",
		AccessToken:          "access-1",
		AccessTokenExpiresAt: now.Add(time.Hour),
		ConnectedAt:          now,
	})
	if err != nil {
		t.Fatalf("SaveGoogleConnection: %v", err)
	}
	if err := repo.SaveGoogleConnectionResult("system", "boom", now); err != nil {
		t.Fatalf("SaveGoogleConnectionResult: %v", err)
	}

	loaded, ok, err := repo.LoadGoogleConnection("system")
	if err != nil || !ok {
		t.Fatalf("LoadGoogleConnection = ok %v err %v", ok, err)
	}
	if loaded.GoogleEmail != "host@example.com" || loaded.CalendarID != "primary" || loaded.RefreshToken != "refresh-1" || loaded.LastError != "boom" {
		t.Fatalf("loaded = %+v", loaded)
	}
	if !loaded.AccessTokenExpiresAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("access token expiry = %v", loaded.AccessTokenExpiresAt)
	}

	if err := repo.DeleteGoogleConnection("system"); err != nil {
		t.Fatalf("DeleteGoogleConnection: %v", err)
	}
	connections, err := repo.ListGoogleConnections()
	if err != nil || len(connections) != 0 {
		t.Fatalf("connections after delete = %v err %v", connections, err)
	}
}

func TestGoogleBookingWritesTrackSyncedStateAndBackoff(t *testing.T) {
	repo := newGoogleTestRepo(t)
	now := time.Date(2026, 10, 5, 10, 0, 0, 0, time.UTC)
	start := now.Add(24 * time.Hour)
	if err := repo.SaveBooking(validBooking("uid_google", start, start.Add(30*time.Minute))); err != nil {
		t.Fatalf("SaveBooking: %v", err)
	}
	if err := repo.SaveBooking(validBooking("uid_old", now.Add(-72*time.Hour), now.Add(-71*time.Hour))); err != nil {
		t.Fatalf("SaveBooking old: %v", err)
	}

	writes, err := repo.ListBookingWrites(calendarwrite.ProviderGoogle, "system", now.Add(-24*time.Hour), now)
	if err != nil {
		t.Fatalf("ListGoogleBookingWrites: %v", err)
	}
	if len(writes) != 1 || writes[0].BookingUID != "uid_google" || writes[0].Synced.Present || writes[0].CustomerName != "Ada Lovelace" {
		t.Fatalf("writes = %+v", writes)
	}
	if calendarwrite.PlanWrite(writes[0]) != calendarwrite.ActionPut {
		t.Fatalf("new confirmed booking should be written")
	}

	if err := repo.RecordWriteFailure(calendarwrite.ProviderGoogle, calendarwrite.WriteFailure{BookingUID: "uid_google", Error: "boom", NextAttemptAt: now.Add(time.Minute), At: now}); err != nil {
		t.Fatalf("RecordGoogleWriteFailure: %v", err)
	}
	writes, _ = repo.ListBookingWrites(calendarwrite.ProviderGoogle, "system", now.Add(-24*time.Hour), now)
	if len(writes) != 0 {
		t.Fatalf("booking in backoff should be skipped, got %+v", writes)
	}
	writes, _ = repo.ListBookingWrites(calendarwrite.ProviderGoogle, "system", now.Add(-24*time.Hour), now.Add(2*time.Minute))
	if len(writes) != 1 || writes[0].Synced.Attempts != 1 {
		t.Fatalf("writes after backoff = %+v", writes)
	}

	if err := repo.RecordWriteSuccess(calendarwrite.ProviderGoogle, calendarwrite.WriteSuccess{BookingUID: "uid_google", Present: true, Start: start, End: start.Add(30 * time.Minute), At: now}); err != nil {
		t.Fatalf("RecordGoogleWriteSuccess: %v", err)
	}
	writes, _ = repo.ListBookingWrites(calendarwrite.ProviderGoogle, "system", now.Add(-24*time.Hour), now)
	if len(writes) != 1 || !writes[0].Synced.Present || writes[0].Synced.Attempts != 0 || calendarwrite.PlanWrite(writes[0]) != calendarwrite.ActionNone {
		t.Fatalf("writes after success = %+v", writes)
	}

	if err := repo.CancelBooking("uid_google", "token_uid_google"); err != nil {
		t.Fatalf("CancelBooking: %v", err)
	}
	writes, _ = repo.ListBookingWrites(calendarwrite.ProviderGoogle, "system", now.Add(-24*time.Hour), now)
	if len(writes) != 1 || calendarwrite.PlanWrite(writes[0]) != calendarwrite.ActionDelete {
		t.Fatalf("cancelled booking should be deleted from google, got %+v", writes)
	}
}

func TestCalendarWritesAreTrackedPerProvider(t *testing.T) {
	repo := newGoogleTestRepo(t)
	now := time.Date(2026, 10, 5, 10, 0, 0, 0, time.UTC)
	start := now.Add(24 * time.Hour)
	if err := repo.SaveBooking(validBooking("uid_both", start, start.Add(30*time.Minute))); err != nil {
		t.Fatalf("SaveBooking: %v", err)
	}
	if err := repo.RecordWriteSuccess(calendarwrite.ProviderGoogle, calendarwrite.WriteSuccess{BookingUID: "uid_both", Present: true, Start: start, End: start.Add(30 * time.Minute), At: now}); err != nil {
		t.Fatalf("RecordWriteSuccess: %v", err)
	}

	caldavWrites, err := repo.ListBookingWrites(calendarwrite.ProviderCalDAV, "system", now.Add(-24*time.Hour), now)
	if err != nil {
		t.Fatalf("ListBookingWrites: %v", err)
	}
	if len(caldavWrites) != 1 || caldavWrites[0].Synced.Present {
		t.Fatalf("caldav must not see google state, got %+v", caldavWrites)
	}
}

func TestCalDAVConnectionSaveLoadAndDelete(t *testing.T) {
	repo := newGoogleTestRepo(t)
	now := time.Date(2026, 10, 5, 10, 0, 0, 0, time.UTC)

	err := repo.SaveCalDAVConnection(calendar.CalDAVConnection{
		HostUserUID:  "system",
		CalendarURL:  "https://caldav.example.com/cal/work/",
		CalendarName: "Work",
		Username:     "host@example.com",
		Password:     "app-password",
		ConnectedAt:  now,
	})
	if err != nil {
		t.Fatalf("SaveCalDAVConnection: %v", err)
	}
	if err := repo.SaveCalDAVConnectionResult("system", "boom", now); err != nil {
		t.Fatalf("SaveCalDAVConnectionResult: %v", err)
	}

	loaded, ok, err := repo.LoadCalDAVConnection("system")
	if err != nil || !ok {
		t.Fatalf("LoadCalDAVConnection = ok %v err %v", ok, err)
	}
	if loaded.CalendarURL != "https://caldav.example.com/cal/work/" || loaded.CalendarName != "Work" || loaded.Password != "app-password" || loaded.LastError != "boom" {
		t.Fatalf("loaded = %+v", loaded)
	}

	if err := repo.DeleteCalDAVConnection("system"); err != nil {
		t.Fatalf("DeleteCalDAVConnection: %v", err)
	}
	if _, ok, _ := repo.LoadCalDAVConnection("system"); ok {
		t.Fatalf("connection still present after delete")
	}
	if err := repo.SaveCalDAVConnection(calendar.CalDAVConnection{HostUserUID: "nobody", CalendarURL: "https://x.example/", ConnectedAt: now}); err == nil {
		t.Fatalf("saving for an unknown user must fail")
	}
}

func TestBookingInviteEmailsPreference(t *testing.T) {
	repo := newGoogleTestRepo(t)
	if _, err := repo.CreateLoginUser("host@example.com", "Host", "hash", false); err != nil {
		t.Fatalf("CreateLoginUser: %v", err)
	}
	users, err := repo.ListUsers()
	if err != nil {
		t.Fatalf("ListUsers: %v", err)
	}
	uid := ""
	for _, user := range users {
		if user.Email == "host@example.com" {
			uid = user.UID
		}
	}

	if enabled, _ := repo.BookingInviteEmails(uid); enabled {
		t.Fatalf("invites must be off by default")
	}
	if err := repo.SetBookingInviteEmails(uid, true); err != nil {
		t.Fatalf("SetBookingInviteEmails: %v", err)
	}
	if enabled, err := repo.BookingInviteEmailsForEmail("HOST@example.com"); err != nil || !enabled {
		t.Fatalf("BookingInviteEmailsForEmail = %v err %v", enabled, err)
	}
}
