package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gomeet/internal/auth"
	"gomeet/internal/booking"
	"gomeet/internal/calendar"
	"gomeet/internal/email"

	"github.com/mattn/go-sqlite3"
)

func TestBookingRepositorySavesAndListsBusyWindows(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	loc := time.UTC
	saved := validBooking(
		"uid_1",
		time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
		time.Date(2026, time.January, 12, 9, 30, 0, 0, loc),
	)
	if err := repo.SaveBooking(saved); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}

	busy, err := repo.BusyWindows(
		time.Date(2026, time.January, 12, 8, 0, 0, 0, loc),
		time.Date(2026, time.January, 12, 10, 0, 0, 0, loc),
	)
	if err != nil {
		t.Fatalf("BusyWindows returned error: %v", err)
	}

	want := []booking.TimeRange{{Start: saved.Start, End: saved.End}}
	assertTimeRangesEqual(t, busy, want)
}

func TestBookingRepositorySnapshotsOrganizerWhenBookingOmitsIt(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	saved := validBooking("uid_organizer_fallback", time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC), time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC))
	saved.OrganizerEmail = ""
	if err := repo.SaveBooking(saved); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}

	loaded, err := repo.LoadBookingByUID(saved.UID)
	if err != nil {
		t.Fatalf("LoadBookingByUID returned error: %v", err)
	}
	if loaded.OrganizerEmail != "system@gomeet.local" {
		t.Fatalf("organizer email = %q, want system@gomeet.local", loaded.OrganizerEmail)
	}
}

func TestBookingRepositoryLoadSessionHonorsExpiry(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	admin, err := repo.BootstrapAdmin("admin@example.com", "Admin", "password-hash")
	if err != nil {
		t.Fatalf("BootstrapAdmin returned error: %v", err)
	}

	expiresAt := time.Now().UTC().Add(time.Hour)
	tokenHash := auth.HashSessionToken("session-token")
	if err := repo.CreateSession(tokenHash, admin.ID, expiresAt); err != nil {
		t.Fatalf("CreateSession returned error: %v", err)
	}

	user, err := repo.LoadSession(tokenHash, expiresAt.Add(-time.Second))
	if err != nil {
		t.Fatalf("LoadSession before expiry returned error: %v", err)
	}
	if user.ID != admin.ID || user.Email != admin.Email || !user.IsAdmin {
		t.Fatalf("user = %#v, want admin session user", user)
	}

	_, err = repo.LoadSession(tokenHash, expiresAt)
	assertErrorContains(t, err, "load session")
}

func TestBookingRepositoryConcurrentBootstrapAdminAllowsOnlyOne(t *testing.T) {
	driverName := fmt.Sprintf("sqlite3_bootstrap_%d", time.Now().UnixNano())
	sql.Register(driverName, &sqlite3.SQLiteDriver{ConnectHook: func(conn *sqlite3.SQLiteConn) error {
		return conn.RegisterFunc("pause_bootstrap_insert", func() int {
			time.Sleep(250 * time.Millisecond)
			return 0
		}, false)
	}})
	db, err := sql.Open(driverName, filepath.Join(t.TempDir(), "bootstrap.db")+"?_busy_timeout=5000")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(2)

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := db.Exec(`
		CREATE TRIGGER pause_bootstrap_admin_insert
		BEFORE INSERT ON users
		WHEN NEW.email IN ('admin0@example.com', 'admin1@example.com')
		BEGIN
			SELECT pause_bootstrap_insert();
		END;
	`); err != nil {
		t.Fatalf("create bootstrap pause trigger: %v", err)
	}

	repo := NewBookingRepository(db)
	startLine := make(chan struct{})
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		i := i
		go func() {
			<-startLine
			_, err := repo.BootstrapAdmin(fmt.Sprintf("admin%d@example.com", i), fmt.Sprintf("Admin %d", i), fmt.Sprintf("hash-%d", i))
			errs <- err
		}()
	}

	close(startLine)
	successes := 0
	alreadyExists := 0
	for i := 0; i < 2; i++ {
		err := <-errs
		if err == nil {
			successes++
			continue
		}
		if strings.Contains(err.Error(), "admin already exists") {
			alreadyExists++
			continue
		}
		t.Fatalf("BootstrapAdmin returned unexpected error: %v", err)
	}
	if successes != 1 || alreadyExists != 1 {
		t.Fatalf("successes = %d, alreadyExists = %d, want 1 each", successes, alreadyExists)
	}

	count, err := repo.AdminCount()
	if err != nil {
		t.Fatalf("AdminCount returned error: %v", err)
	}
	if count != 1 {
		t.Fatalf("active credentialed global admin count = %d, want 1", count)
	}

	if _, err := repo.CreateLoginUser("later@example.com", "Later Admin", "later-hash", true); err != nil {
		t.Fatalf("CreateLoginUser later admin returned error: %v", err)
	}
	count, err = repo.AdminCount()
	if err != nil {
		t.Fatalf("AdminCount after normal admin creation returned error: %v", err)
	}
	if count != 2 {
		t.Fatalf("active credentialed global admin count = %d, want 2 after normal admin creation", count)
	}
}

func TestBookingRepositoryCreateLoginUserPersistsAdminAndRejectsDuplicateEmail(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	if _, err := repo.CreateLoginUser("owner@example.com", "Owner", "password-hash", true); err != nil {
		t.Fatalf("CreateLoginUser returned error: %v", err)
	}
	user, err := repo.LoadLoginUserByEmail("owner@example.com")
	if err != nil {
		t.Fatalf("LoadLoginUserByEmail returned error: %v", err)
	}
	if !user.IsAdmin {
		t.Fatalf("user.IsAdmin = false, want true")
	}

	_, err = repo.CreateLoginUser("OWNER@example.com", "Owner Two", "password-hash", false)
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("duplicate CreateLoginUser error = %v, want friendly duplicate error", err)
	}
}

func TestBookingRepositoryListsWorkspaceIdentityAndEnablesLogin(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO users (uid, email, name) VALUES ('alice', 'alice@gomeet.local', 'Alice')`); err != nil {
		t.Fatalf("insert workspace identity: %v", err)
	}

	repo := NewBookingRepository(db)
	users, err := repo.ListUsers()
	if err != nil {
		t.Fatalf("ListUsers returned error: %v", err)
	}
	var alice auth.ManagedUser
	for _, user := range users {
		if user.UID == "alice" {
			alice = user
		}
	}
	if alice.UID == "" || alice.HasPassword {
		t.Fatalf("Alice = %#v, want visible identity without login", alice)
	}
	if err := repo.EnableLoginUser("alice", "alice-password-hash"); err != nil {
		t.Fatalf("EnableLoginUser returned error: %v", err)
	}
	loaded, err := repo.LoadLoginUserByEmail("alice@gomeet.local")
	if err != nil {
		t.Fatalf("LoadLoginUserByEmail returned error: %v", err)
	}
	if loaded.PasswordHash != "alice-password-hash" {
		t.Fatalf("PasswordHash = %q, want enabled login hash", loaded.PasswordHash)
	}
}

func TestBookingRepositoryUpdatesGlobalAccessAndDeactivatesLoginUser(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	if _, err := repo.CreateLoginUser("admin@example.com", "Admin", "admin-hash", true); err != nil {
		t.Fatalf("CreateLoginUser admin returned error: %v", err)
	}
	member, err := repo.CreateLoginUser("member@example.com", "Member", "member-hash", false)
	if err != nil {
		t.Fatalf("CreateLoginUser member returned error: %v", err)
	}
	if err := repo.SetUserAdmin(member.UID, true); err != nil {
		t.Fatalf("SetUserAdmin promote returned error: %v", err)
	}
	loaded, err := repo.LoadLoginUserByEmail(member.Email)
	if err != nil || !loaded.IsAdmin {
		t.Fatalf("promoted user = %#v, error %v", loaded, err)
	}
	if err := repo.SetUserAdmin(member.UID, false); err != nil {
		t.Fatalf("SetUserAdmin demote returned error: %v", err)
	}
	loaded, err = repo.LoadLoginUserByEmail(member.Email)
	if err != nil || loaded.IsAdmin {
		t.Fatalf("demoted user = %#v, error %v", loaded, err)
	}
	if err := repo.AddPageMember("default", member.UID, "member"); err != nil {
		t.Fatalf("AddPageMember returned error: %v", err)
	}
	if err := repo.CreateSession("member-session", loaded.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("CreateSession returned error: %v", err)
	}
	if err := repo.DeactivateLoginUser(member.UID); err != nil {
		t.Fatalf("DeactivateLoginUser returned error: %v", err)
	}
	if _, err := repo.LoadLoginUserByEmail(member.Email); err == nil {
		t.Fatalf("LoadLoginUserByEmail returned nil error for removed user")
	}
	if _, err := repo.LoadSession("member-session", time.Now()); err == nil {
		t.Fatalf("LoadSession returned nil error for removed user")
	}
	users, err := repo.ListUsers()
	if err != nil {
		t.Fatalf("ListUsers returned error: %v", err)
	}
	for _, user := range users {
		if user.UID == member.UID {
			t.Fatalf("ListUsers includes removed user: %#v", user)
		}
	}
	var memberships int
	if err := db.QueryRow(`SELECT COUNT(*) FROM page_members JOIN users ON users.id = page_members.user_id WHERE users.uid = ?`, member.UID).Scan(&memberships); err != nil {
		t.Fatalf("count memberships: %v", err)
	}
	if memberships != 0 {
		t.Fatalf("member memberships = %d, want 0", memberships)
	}
}

func TestBookingRepositoryProtectsLastGlobalAdministrator(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	admin, err := repo.CreateLoginUser("admin@example.com", "Admin", "admin-hash", true)
	if err != nil {
		t.Fatalf("CreateLoginUser returned error: %v", err)
	}
	assertErrorContains(t, repo.SetUserAdmin(admin.UID, false), "last global administrator")
	assertErrorContains(t, repo.DeactivateLoginUser(admin.UID), "last global administrator")
}

func TestBookingRepositoryReactivatesRemovedLoginUser(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	user, err := repo.CreateLoginUser("member@example.com", "Member", "old-hash", false)
	if err != nil {
		t.Fatalf("CreateLoginUser returned error: %v", err)
	}
	if err := repo.DeactivateLoginUser(user.UID); err != nil {
		t.Fatalf("DeactivateLoginUser returned error: %v", err)
	}
	reactivated, err := repo.CreateLoginUser("member@example.com", "Member Again", "new-hash", true)
	if err != nil {
		t.Fatalf("CreateLoginUser reactivation returned error: %v", err)
	}
	if reactivated.UID != user.UID || !reactivated.IsAdmin {
		t.Fatalf("reactivated user = %#v, want original UID and admin", reactivated)
	}
	loaded, err := repo.LoadLoginUserByEmail("member@example.com")
	if err != nil || loaded.PasswordHash != "new-hash" || !loaded.IsAdmin {
		t.Fatalf("loaded reactivated user = %#v, error %v", loaded, err)
	}
}

func TestBookingRepositoryRejectsRemovingUserWithCalendarSource(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	user, err := repo.CreateLoginUser("member@example.com", "Member", "hash", false)
	if err != nil {
		t.Fatalf("CreateLoginUser returned error: %v", err)
	}
	if _, err := repo.SaveCalendarSource(calendar.Source{HostUserUID: user.UID, Name: "work", URL: "https://example.com/work.ics", Enabled: true}); err != nil {
		t.Fatalf("SaveCalendarSource returned error: %v", err)
	}
	assertErrorContains(t, repo.DeactivateLoginUser(user.UID), "owns events, bookings, or calendar sources")
}

func TestBookingRepositoryResetPasswordDeletesOnlyUsersSessions(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	user, err := repo.CreateLoginUser("user@example.com", "User", "old-hash", false)
	if err != nil {
		t.Fatalf("CreateLoginUser returned error: %v", err)
	}
	other, err := repo.CreateLoginUser("other@example.com", "Other", "other-hash", false)
	if err != nil {
		t.Fatalf("CreateLoginUser returned error: %v", err)
	}
	loadedUser, err := repo.LoadLoginUserByEmail(user.Email)
	if err != nil {
		t.Fatalf("LoadLoginUserByEmail returned error: %v", err)
	}
	loadedOther, err := repo.LoadLoginUserByEmail(other.Email)
	if err != nil {
		t.Fatalf("LoadLoginUserByEmail returned error: %v", err)
	}
	expiresAt := time.Now().Add(time.Hour)
	for _, tokenHash := range []string{"user-session-1", "user-session-2"} {
		if err := repo.CreateSession(tokenHash, loadedUser.ID, expiresAt); err != nil {
			t.Fatalf("CreateSession returned error: %v", err)
		}
	}
	if err := repo.CreateSession("other-session", loadedOther.ID, expiresAt); err != nil {
		t.Fatalf("CreateSession returned error: %v", err)
	}

	if err := repo.ResetPassword(" USER@example.com ", "new-hash"); err != nil {
		t.Fatalf("ResetPassword returned error: %v", err)
	}

	loadedUser, err = repo.LoadLoginUserByEmail(user.Email)
	if err != nil {
		t.Fatalf("LoadLoginUserByEmail returned error: %v", err)
	}
	if loadedUser.PasswordHash != "new-hash" {
		t.Fatalf("PasswordHash = %q, want new-hash", loadedUser.PasswordHash)
	}
	for _, tokenHash := range []string{"user-session-1", "user-session-2"} {
		if _, err := repo.LoadSession(tokenHash, time.Now()); err == nil {
			t.Fatalf("LoadSession(%q) returned nil error, want deleted session", tokenHash)
		}
	}
	if _, err := repo.LoadSession("other-session", time.Now()); err != nil {
		t.Fatalf("LoadSession for other user returned error: %v", err)
	}
}

func TestBookingRepositoryResetPasswordRejectsUnknownUser(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	err = NewBookingRepository(db).ResetPassword("missing@example.com", "new-hash")
	assertErrorContains(t, err, "user not found")
}

func TestBookingRepositoryPageMemberValidationRemovalAndAccess(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	if _, err := repo.CreateLoginUser("member@example.com", "Member", "password-hash", false); err != nil {
		t.Fatalf("CreateLoginUser returned error: %v", err)
	}
	if err := repo.SavePage("support", "Support"); err != nil {
		t.Fatalf("SavePage returned error: %v", err)
	}
	if err := repo.AddPageMember("support", "member@example.com", "viewer"); err == nil || !strings.Contains(err.Error(), "role must be") {
		t.Fatalf("invalid AddPageMember error = %v, want friendly role error", err)
	}
	if err := repo.AddPageMember("support", "member@example.com", "member"); err != nil {
		t.Fatalf("AddPageMember returned error: %v", err)
	}

	user, err := repo.LoadLoginUserByEmail("member@example.com")
	if err != nil {
		t.Fatalf("LoadLoginUserByEmail returned error: %v", err)
	}
	allowed, err := repo.UserCanAccessPage(user.ID, "support")
	if err != nil {
		t.Fatalf("UserCanAccessPage returned error: %v", err)
	}
	if !allowed {
		t.Fatalf("member role cannot access page")
	}
	if err := repo.RemovePageMember("support", "member@example.com"); err != nil {
		t.Fatalf("RemovePageMember returned error: %v", err)
	}
	allowed, err = repo.UserCanAccessPage(user.ID, "support")
	if err != nil {
		t.Fatalf("UserCanAccessPage after removal returned error: %v", err)
	}
	if allowed {
		t.Fatalf("removed member can still access page")
	}
}

func TestBookingRepositoryFirstAccessiblePageSlug(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	if _, err := repo.CreateLoginUser("member@example.com", "Member", "password-hash", false); err != nil {
		t.Fatalf("CreateLoginUser returned error: %v", err)
	}
	user, err := repo.LoadLoginUserByEmail("member@example.com")
	if err != nil {
		t.Fatalf("LoadLoginUserByEmail returned error: %v", err)
	}
	if slug, err := repo.FirstAccessiblePageSlug(user.ID); err != nil || slug != "" {
		t.Fatalf("unassigned FirstAccessiblePageSlug = %q, %v, want empty without error", slug, err)
	}
	for _, slug := range []string{"support", "sales"} {
		if err := repo.SavePage(slug, slug); err != nil {
			t.Fatalf("SavePage(%q) returned error: %v", slug, err)
		}
		if err := repo.AddPageMember(slug, "member@example.com", "member"); err != nil {
			t.Fatalf("AddPageMember(%q) returned error: %v", slug, err)
		}
	}
	slug, err := repo.FirstAccessiblePageSlug(user.ID)
	if err != nil {
		t.Fatalf("FirstAccessiblePageSlug returned error: %v", err)
	}
	if slug != "sales" {
		t.Fatalf("slug = %q, want sales", slug)
	}
}

func TestBookingRepositoryBusyWindowsHonorsSubSecondBoundaries(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	loc := time.UTC
	if err := repo.SaveBooking(validBooking(
		"uid_1",
		time.Date(2026, time.January, 12, 9, 0, 0, 500_000_000, loc),
		time.Date(2026, time.January, 12, 9, 30, 0, 0, loc),
	)); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}

	busy, err := repo.BusyWindows(
		time.Date(2026, time.January, 12, 8, 0, 0, 0, loc),
		time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
	)
	if err != nil {
		t.Fatalf("BusyWindows returned error: %v", err)
	}

	assertTimeRangesEqual(t, busy, nil)
}

func TestBookingRepositorySavesAndListsCalendarSources(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	saved, err := repo.SaveCalendarSource(calendar.Source{HostUserUID: "host_a", Name: "work", URL: "https://example.com/work.ics", Enabled: true})
	if err != nil {
		t.Fatalf("SaveCalendarSource returned error: %v", err)
	}
	if saved.UID == "" || saved.HostUserUID != "host_a" || saved.Name != "work" || !saved.Enabled {
		t.Fatalf("saved source = %#v", saved)
	}

	sources, err := repo.ListCalendarSourcesForHost("host_a")
	if err != nil {
		t.Fatalf("ListCalendarSourcesForHost returned error: %v", err)
	}
	if len(sources) != 1 || sources[0].Name != "work" || sources[0].URL != "https://example.com/work.ics" || !sources[0].Enabled {
		t.Fatalf("sources = %#v, want work source", sources)
	}
	if _, err := repo.SaveCalendarSource(calendar.Source{HostUserUID: "host_a", Name: "disabled", URL: "https://example.com/disabled.ics", Enabled: false}); err != nil {
		t.Fatalf("SaveCalendarSource disabled returned error: %v", err)
	}
	enabled, err := repo.ListEnabledCalendarSources()
	if err != nil {
		t.Fatalf("ListEnabledCalendarSources returned error: %v", err)
	}
	if len(enabled) != 1 || enabled[0].UID != saved.UID || !enabled[0].Enabled {
		t.Fatalf("enabled sources = %#v, want only work", enabled)
	}
}

func TestBookingRepositoryCalendarBusyWindowsBlockHost(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	source, err := repo.SaveCalendarSource(calendar.Source{HostUserUID: "host_a", Name: "work", Enabled: true})
	if err != nil {
		t.Fatalf("SaveCalendarSource returned error: %v", err)
	}
	busyStart := time.Date(2026, time.July, 13, 7, 30, 0, 0, time.UTC)
	busyEnd := time.Date(2026, time.July, 13, 8, 0, 0, 0, time.UTC)
	if err := repo.ReplaceCalendarBusyWindows(source, []calendar.BusyWindow{{SourceUID: source.UID, EventUID: "event_1", Start: busyStart, End: busyEnd}}); err != nil {
		t.Fatalf("ReplaceCalendarBusyWindows returned error: %v", err)
	}

	busy, err := repo.BusyWindowsForHost("host_a", busyStart.Add(-time.Hour), busyEnd.Add(time.Hour))
	if err != nil {
		t.Fatalf("BusyWindowsForHost returned error: %v", err)
	}
	assertTimeRangesEqual(t, busy, []booking.TimeRange{{Start: busyStart, End: busyEnd}})

	sources, err := repo.ListCalendarSourcesForHost("host_a")
	if err != nil {
		t.Fatalf("ListCalendarSourcesForHost returned error: %v", err)
	}
	if len(sources) != 1 || sources[0].LastSyncAt.IsZero() || sources[0].LastSyncResult != "Imported 1 busy windows." || sources[0].ImportedBusy != 1 {
		t.Fatalf("calendar source sync status = %#v", sources)
	}
}

func TestBookingRepositoryRejectsInvalidBookingRange(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	loc := time.UTC
	err = repo.SaveBooking(validBooking(
		"uid_1",
		time.Date(2026, time.January, 12, 9, 30, 0, 0, loc),
		time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
	))
	assertErrorContains(t, err, "booking end must be after start")
}

func TestMigrationRejectsInvalidRawBookingRange(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	loc := time.UTC
	var pageID, userID int64
	if err := db.QueryRow(`SELECT id FROM pages WHERE slug = 'default'`).Scan(&pageID); err != nil {
		t.Fatalf("load default page: %v", err)
	}
	if err := db.QueryRow(`SELECT id FROM users WHERE uid = 'system'`).Scan(&userID); err != nil {
		t.Fatalf("load system user: %v", err)
	}
	_, err = db.Exec(
		`INSERT INTO bookings (
			uid, manage_token, page_id, host_user_id, status, customer_name, customer_email, customer_phone,
			created_at, start_at, end_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"uid_1",
		"token_1",
		pageID,
		userID,
		booking.BookingStatusConfirmed,
		"Ada Lovelace",
		"ada@example.com",
		"",
		formatTime(time.Date(2026, time.January, 1, 12, 0, 0, 0, loc)),
		formatTime(time.Date(2026, time.January, 12, 9, 30, 0, 0, loc)),
		formatTime(time.Date(2026, time.January, 12, 9, 0, 0, 0, loc)),
	)
	assertErrorContains(t, err, "CHECK constraint failed")
}

func TestMigrateRecordsSchemaVersion(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	rows, err := db.Query(`SELECT version FROM schema_migrations ORDER BY version`)
	if err != nil {
		t.Fatalf("query schema versions: %v", err)
	}
	defer rows.Close()

	var versions []int
	for rows.Next() {
		var version int
		if err := rows.Scan(&version); err != nil {
			t.Fatalf("scan schema version: %v", err)
		}
		versions = append(versions, version)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate schema versions: %v", err)
	}
	want := make([]int, latestMigrationVersion)
	for i := range want {
		want[i] = i + 1
	}
	if len(versions) != len(want) {
		t.Fatalf("versions = %#v, want %#v", versions, want)
	}
	for i := range want {
		if versions[i] != want[i] {
			t.Fatalf("versions = %#v, want %#v", versions, want)
		}
	}
}

func TestMigrateRejectsNewerSchemaBeforeApplyingMigrations(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	newerVersion := latestMigrationVersion + 1
	if _, err := db.Exec(`
		CREATE TABLE schema_migrations (
			version INTEGER PRIMARY KEY,
			applied_at TEXT NOT NULL
		);
		INSERT INTO schema_migrations (version, applied_at) VALUES (?, '2026-01-01T00:00:00.000000000Z');
	`, newerVersion); err != nil {
		t.Fatalf("create newer schema state: %v", err)
	}

	err = Migrate(db)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("schema version %d is newer than supported version %d", newerVersion, latestMigrationVersion)) {
		t.Fatalf("Migrate error = %v, want contextual newer schema error", err)
	}

	var bookingsTable int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'bookings'`).Scan(&bookingsTable); err != nil {
		t.Fatalf("check bookings table: %v", err)
	}
	if bookingsTable != 0 {
		t.Fatalf("bookings table count = %d, want 0", bookingsTable)
	}
}

func TestMigrateVersion22AddsEventLocation(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var location string
	if err := db.QueryRow(`SELECT location FROM event_types LIMIT 1`).Scan(&location); err != sql.ErrNoRows {
		t.Fatalf("query event location error = %v, want sql.ErrNoRows", err)
	}
}

func TestMigrateVersion23BackfillsOrganizerEmailAndInitialSequence(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	if _, err := db.Exec(`UPDATE users SET email = 'host@example.com' WHERE uid = 'system'`); err != nil {
		t.Fatalf("update host email: %v", err)
	}
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	if _, err := db.Exec(`
		INSERT INTO bookings (uid, manage_token, page_id, host_user_id, status, customer_name, customer_email, created_at, start_at, end_at)
		SELECT 'legacy_uid', 'legacy_token', pages.id, users.id, ?, 'Ada', 'ada@example.com', ?, ?, ?
		FROM pages, users WHERE pages.slug = 'default' AND users.uid = 'system'`,
		booking.BookingStatusConfirmed, formatTime(start.Add(-time.Hour)), formatTime(start), formatTime(start.Add(30*time.Minute))); err != nil {
		t.Fatalf("insert legacy booking: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM schema_migrations WHERE version = 23`); err != nil {
		t.Fatalf("delete migration 23: %v", err)
	}
	if err := Migrate(db); err != nil {
		t.Fatalf("rerun migration 23: %v", err)
	}

	var organizer string
	var sequence int
	if err := db.QueryRow(`SELECT organizer_email, ical_sequence FROM bookings WHERE uid = 'legacy_uid'`).Scan(&organizer, &sequence); err != nil {
		t.Fatalf("load migrated booking: %v", err)
	}
	if organizer != "host@example.com" || sequence != 0 {
		t.Fatalf("organizer/sequence = %q/%d, want host@example.com/0", organizer, sequence)
	}
}

func TestMigrateVersion24AddsActiveLoginUsers(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var active int
	if err := db.QueryRow(`SELECT is_active FROM users WHERE uid = 'system'`).Scan(&active); err != nil {
		t.Fatalf("query active user: %v", err)
	}
	if active != 1 {
		t.Fatalf("system is_active = %d, want 1", active)
	}
}

func TestMigrateVersion25CapsLegacyBookingHorizons(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	for _, slug := range []string{"zero", "over", "within"} {
		config := validEventConfig()
		config.Slug = slug
		if err := NewBookingRepository(db).SaveEventConfig(config); err != nil {
			t.Fatalf("save %s event: %v", slug, err)
		}
	}
	if _, err := db.Exec(`
		UPDATE event_types SET max_future_minutes = 0 WHERE slug = 'zero';
		UPDATE event_types SET max_future_minutes = 525601 WHERE slug = 'over';
		UPDATE event_types SET max_future_minutes = 10080 WHERE slug = 'within';
		DELETE FROM schema_migrations WHERE version = 25;
	`); err != nil {
		t.Fatalf("prepare version 24 data: %v", err)
	}

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate version 25: %v", err)
	}

	rows, err := db.Query(`SELECT slug, max_future_minutes FROM event_types ORDER BY slug`)
	if err != nil {
		t.Fatalf("query migrated event horizons: %v", err)
	}
	defer rows.Close()
	want := map[string]int{"over": 525600, "within": 10080, "zero": 525600}
	for rows.Next() {
		var slug string
		var minutes int
		if err := rows.Scan(&slug, &minutes); err != nil {
			t.Fatalf("scan migrated event horizon: %v", err)
		}
		if minutes != want[slug] {
			t.Fatalf("%s max_future_minutes = %d, want %d", slug, minutes, want[slug])
		}
		delete(want, slug)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate migrated event horizons: %v", err)
	}
	if len(want) != 0 {
		t.Fatalf("missing migrated events: %#v", want)
	}

	var recorded int
	if err := db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = 25`).Scan(&recorded); err != nil {
		t.Fatalf("query migration 25: %v", err)
	}
	if recorded != 1 {
		t.Fatalf("migration 25 records = %d, want 1", recorded)
	}
}

func TestMigrateVersion12CreatesHotPathIndexes(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	for _, index := range []string{
		"idx_bookings_host_start_end_status_expires",
		"idx_sessions_token_expires",
		"idx_calendar_sources_host_enabled",
		"idx_calendar_busy_windows_source_start_end",
		"idx_booking_guests_booking_id_id",
		"idx_booking_guests_decline_lookup",
	} {
		var name string
		if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'index' AND name = ?`, index).Scan(&name); err != nil {
			t.Fatalf("load %s index: %v", index, err)
		}
		if name != index {
			t.Fatalf("index = %q, want %s", name, index)
		}
	}
}

func TestMigrateVersion8CreatesCalendarTables(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	for _, table := range []string{"calendar_sources", "calendar_busy_windows"} {
		var name string
		if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name); err != nil {
			t.Fatalf("load %s table: %v", table, err)
		}
		if name != table {
			t.Fatalf("table = %q, want %s", name, table)
		}
	}
}

func TestMigrateVersion7CreatesEmailDeliveries(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var name string
	if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'email_deliveries'`).Scan(&name); err != nil {
		t.Fatalf("load email_deliveries table: %v", err)
	}
	if name != "email_deliveries" {
		t.Fatalf("table = %q, want email_deliveries", name)
	}
}

func TestBookingRepositoryRecordsEmailDeliveries(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewBookingRepository(db)
	sentAt := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	failedAt := sentAt.Add(time.Minute)

	if err := repo.RecordEmailDeliverySent("booking_1", "booking_confirmation", "ada@example.com", sentAt); err != nil {
		t.Fatalf("RecordEmailDeliverySent returned error: %v", err)
	}
	if err := repo.RecordEmailDeliveryFailed("booking_1", "booking_cancellation", "ada@example.com", "smtp unavailable", failedAt); err != nil {
		t.Fatalf("RecordEmailDeliveryFailed returned error: %v", err)
	}

	rows, err := db.Query(`SELECT booking_uid, kind, recipient, status, error, sent_at FROM email_deliveries ORDER BY id`)
	if err != nil {
		t.Fatalf("query email deliveries: %v", err)
	}
	defer rows.Close()

	var deliveries []struct {
		bookingUID string
		kind       string
		recipient  string
		status     string
		errorText  string
		sentAt     sql.NullString
	}
	for rows.Next() {
		var delivery struct {
			bookingUID string
			kind       string
			recipient  string
			status     string
			errorText  string
			sentAt     sql.NullString
		}
		if err := rows.Scan(&delivery.bookingUID, &delivery.kind, &delivery.recipient, &delivery.status, &delivery.errorText, &delivery.sentAt); err != nil {
			t.Fatalf("scan email delivery: %v", err)
		}
		deliveries = append(deliveries, delivery)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate email deliveries: %v", err)
	}
	if len(deliveries) != 2 {
		t.Fatalf("deliveries = %#v, want 2 rows", deliveries)
	}
	if deliveries[0].status != "sent" || !deliveries[0].sentAt.Valid || deliveries[1].status != "failed" || deliveries[1].errorText != "smtp unavailable" || deliveries[1].sentAt.Valid {
		t.Fatalf("deliveries = %#v, want sent and failed records", deliveries)
	}
}

func TestBookingRepositoryAcceptsCurrentEmailDeliveryKinds(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewBookingRepository(db)
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	msg := email.Message{To: []string{"ada@example.com"}, Subject: "Email"}

	for _, kind := range email.DeliveryKinds() {
		if err := repo.RecordEmailDeliverySent("booking_1", kind, "sent@example.com", now); err != nil {
			t.Fatalf("RecordEmailDeliverySent(%q) returned error: %v", kind, err)
		}
		id, err := repo.EnqueueEmailDelivery("booking_1", kind, "queued@example.com", msg, now)
		if err != nil {
			t.Fatalf("EnqueueEmailDelivery(%q) returned error: %v", kind, err)
		}
		if err := repo.MarkEmailDeliveryRetryable(id, "smtp unavailable", now.Add(time.Minute), now); err != nil {
			t.Fatalf("MarkEmailDeliveryRetryable(%q) returned error: %v", kind, err)
		}
	}
}

func TestNotifierQueuesHostAndPaymentEmails(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewBookingRepository(db)
	notifier := email.NewNotifierWithPublicURL(nil, repo, "https://meet.example.com")
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	b := booking.Booking{
		UID:              "booking_1",
		ManageToken:      "manage_token",
		CustomerName:     "Ada Lovelace",
		CustomerEmail:    "ada@example.com",
		Start:            start,
		End:              start.Add(30 * time.Minute),
		ExpiresAt:        start.Add(time.Hour),
		PaymentReference: "INV-123",
	}
	config := booking.EventConfig{Name: "Paid Intro", PaymentInstructions: "Use bank transfer."}

	notifier.SendBookingPendingPayment(context.Background(), config, b, "https://meet.example.com/manage")
	notifier.SendHostBookingConfirmed(context.Background(), config, b, "host@example.com", "https://meet.example.com/workspace")
	notifier.SendHostPaidHold(context.Background(), config, b, "host@example.com", "https://meet.example.com/workspace")
	notifier.SendHostPaymentReference(context.Background(), config, b, "host@example.com", "https://meet.example.com/workspace")
	notifier.SendHostBookingCancellation(context.Background(), config, b, "host@example.com", "https://meet.example.com/workspace")
	notifier.SendHostBookingRescheduled(context.Background(), config, b, "host@example.com", "https://meet.example.com/workspace")

	wantKinds := []string{
		email.DeliveryBookingPendingPaid,
		email.DeliveryHostBookingConfirmed,
		email.DeliveryHostPaidHold,
		email.DeliveryHostPaymentReference,
		email.DeliveryHostBookingCancelled,
		email.DeliveryHostBookingRescheduled,
	}
	for _, kind := range wantKinds {
		var count int
		err := db.QueryRow(`SELECT COUNT(*) FROM email_deliveries WHERE kind = ? AND status = ?`, kind, email.DeliveryStatusPending).Scan(&count)
		if err != nil {
			t.Fatalf("count queued %s deliveries: %v", kind, err)
		}
		if count != 1 {
			t.Fatalf("queued pending %s deliveries = %d, want 1", kind, count)
		}
	}
}

func TestBookingRepositoryQueuesAndClaimsEmailDeliveries(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewBookingRepository(db)
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	msg := email.Message{
		To:       []string{"ada@example.com"},
		Subject:  "Booking confirmed",
		TextBody: "Hello Ada",
		Attachments: []email.Attachment{{
			Filename:    "booking.ics",
			ContentType: "text/calendar",
			Data:        []byte("BEGIN:VCALENDAR"),
		}},
	}

	id, err := repo.EnqueueEmailDelivery("booking_1", email.DeliveryBookingConfirmation, "ada@example.com", msg, now)
	if err != nil {
		t.Fatalf("EnqueueEmailDelivery returned error: %v", err)
	}
	queued, err := repo.ClaimPendingEmailDeliveries(now, 10)
	if err != nil {
		t.Fatalf("ClaimPendingEmailDeliveries returned error: %v", err)
	}

	if len(queued) != 1 || queued[0].ID != id || queued[0].Status != email.DeliveryStatusInProgress || queued[0].Message.Subject != msg.Subject || len(queued[0].Message.Attachments) != 1 {
		t.Fatalf("queued = %#v, want claimed message", queued)
	}
	claimedAgain, err := repo.ClaimPendingEmailDeliveries(now, 10)
	if err != nil {
		t.Fatalf("second ClaimPendingEmailDeliveries returned error: %v", err)
	}
	if len(claimedAgain) != 0 {
		t.Fatalf("claimedAgain = %#v, want no duplicate claim", claimedAgain)
	}
	if err := repo.MarkEmailDeliveryRetryable(id, "smtp unavailable", now.Add(time.Minute), now); err != nil {
		t.Fatalf("MarkEmailDeliveryRetryable returned error: %v", err)
	}

	var status string
	var attempts int
	if err := db.QueryRow(`SELECT status, attempts FROM email_deliveries WHERE id = ?`, id).Scan(&status, &attempts); err != nil {
		t.Fatalf("load queued delivery: %v", err)
	}
	if status != email.DeliveryStatusRetryable || attempts != 1 {
		t.Fatalf("status=%q attempts=%d, want retryable attempt", status, attempts)
	}
}

func TestBookingRepositoryReleasesEmailDeliveryWithoutConsumingAttempt(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewBookingRepository(db)
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	id, err := repo.EnqueueEmailDelivery("booking_1", email.DeliveryBookingConfirmation, "ada@example.com", email.Message{
		To:      []string{"ada@example.com"},
		Subject: "Booking confirmed",
	}, now)
	if err != nil {
		t.Fatalf("EnqueueEmailDelivery returned error: %v", err)
	}
	if claimed, err := repo.ClaimPendingEmailDeliveries(now, 10); err != nil || len(claimed) != 1 {
		t.Fatalf("ClaimPendingEmailDeliveries = %#v, %v; want one claim", claimed, err)
	}

	if err := repo.ReleaseEmailDelivery(id); err != nil {
		t.Fatalf("ReleaseEmailDelivery returned error: %v", err)
	}

	var status, errorText string
	var attempts int
	var lastAttemptAt sql.NullString
	if err := db.QueryRow(`SELECT status, error, attempts, last_attempt_at FROM email_deliveries WHERE id = ?`, id).Scan(&status, &errorText, &attempts, &lastAttemptAt); err != nil {
		t.Fatalf("load released delivery: %v", err)
	}
	if status != email.DeliveryStatusPending || errorText != "" || attempts != 0 || lastAttemptAt.Valid {
		t.Fatalf("status=%q error=%q attempts=%d lastAttemptAt=%v, want clean pending delivery", status, errorText, attempts, lastAttemptAt)
	}
	reclaimed, err := repo.ClaimPendingEmailDeliveries(now, 10)
	if err != nil {
		t.Fatalf("reclaim released delivery: %v", err)
	}
	if len(reclaimed) != 1 || reclaimed[0].ID != id || reclaimed[0].Attempts != 0 {
		t.Fatalf("reclaimed = %#v, want immediately processable delivery without attempts", reclaimed)
	}
}

func TestBookingRepositoryReclaimsStaleInProgressEmailDeliveries(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewBookingRepository(db)
	repo.EmailDeliveryStaleTimeout = time.Minute
	createdAt := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	msg := email.Message{To: []string{"ada@example.com"}, Subject: "Booking confirmed"}
	id, err := repo.EnqueueEmailDelivery("booking_1", email.DeliveryBookingConfirmation, "ada@example.com", msg, createdAt)
	if err != nil {
		t.Fatalf("EnqueueEmailDelivery returned error: %v", err)
	}
	if claimed, err := repo.ClaimPendingEmailDeliveries(createdAt, 10); err != nil || len(claimed) != 1 {
		t.Fatalf("first ClaimPendingEmailDeliveries = %#v, %v; want one claim", claimed, err)
	}

	claimed, err := repo.ClaimPendingEmailDeliveries(createdAt.Add(time.Minute+time.Nanosecond), 10)
	if err != nil {
		t.Fatalf("stale ClaimPendingEmailDeliveries returned error: %v", err)
	}
	if len(claimed) != 1 || claimed[0].ID != id || !claimed[0].LastAttemptAt.Equal(createdAt.Add(time.Minute+time.Nanosecond)) {
		t.Fatalf("claimed = %#v, want stale in-progress delivery reclaimed", claimed)
	}
}

func TestBookingRepositoryDoesNotReclaimFreshInProgressEmailDeliveries(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewBookingRepository(db)
	repo.EmailDeliveryStaleTimeout = time.Minute
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	msg := email.Message{To: []string{"ada@example.com"}, Subject: "Booking confirmed"}
	if _, err := repo.EnqueueEmailDelivery("booking_1", email.DeliveryBookingConfirmation, "ada@example.com", msg, now); err != nil {
		t.Fatalf("EnqueueEmailDelivery returned error: %v", err)
	}
	if claimed, err := repo.ClaimPendingEmailDeliveries(now, 10); err != nil || len(claimed) != 1 {
		t.Fatalf("first ClaimPendingEmailDeliveries = %#v, %v; want one claim", claimed, err)
	}

	claimed, err := repo.ClaimPendingEmailDeliveries(now.Add(time.Minute-time.Nanosecond), 10)
	if err != nil {
		t.Fatalf("fresh ClaimPendingEmailDeliveries returned error: %v", err)
	}
	if len(claimed) != 0 {
		t.Fatalf("claimed = %#v, want no fresh in-progress reclaim", claimed)
	}
}

func TestBookingRepositoryReportsStatusCounts(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewBookingRepository(db)
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	msg := email.Message{To: []string{"ada@example.com"}, Subject: "Booking confirmed"}
	pendingID, err := repo.EnqueueEmailDelivery("booking_pending", email.DeliveryBookingConfirmation, "ada@example.com", msg, now)
	if err != nil {
		t.Fatalf("EnqueueEmailDelivery pending returned error: %v", err)
	}
	retryID, err := repo.EnqueueEmailDelivery("booking_retry", email.DeliveryBookingConfirmation, "grace@example.com", msg, now)
	if err != nil {
		t.Fatalf("EnqueueEmailDelivery retry returned error: %v", err)
	}
	if err := repo.MarkEmailDeliveryRetryable(retryID, "smtp unavailable", now.Add(time.Minute), now); err != nil {
		t.Fatalf("MarkEmailDeliveryRetryable returned error: %v", err)
	}
	inProgressID, err := repo.EnqueueEmailDelivery("booking_in_progress", email.DeliveryBookingConfirmation, "alan@example.com", msg, now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("EnqueueEmailDelivery in-progress returned error: %v", err)
	}
	if _, err := db.Exec(`UPDATE email_deliveries SET status = ?, last_attempt_at = ? WHERE id = ?`, email.DeliveryStatusInProgress, formatTime(now.Add(2*time.Minute)), inProgressID); err != nil {
		t.Fatalf("mark in-progress delivery: %v", err)
	}
	if err := repo.MarkEmailDeliveryFailed(pendingID, "smtp rejected", now); err != nil {
		t.Fatalf("MarkEmailDeliveryFailed returned error: %v", err)
	}
	if err := repo.RecordEmailDeliverySent("booking_sent", email.DeliveryTest, "test@example.com", now.Add(3*time.Minute)); err != nil {
		t.Fatalf("RecordEmailDeliverySent returned error: %v", err)
	}
	if _, err := repo.EnqueueEmailDelivery("booking_pending_2", email.DeliveryBookingConfirmation, "linus@example.com", msg, now); err != nil {
		t.Fatalf("EnqueueEmailDelivery second pending returned error: %v", err)
	}

	counts, err := repo.CountEmailDeliveriesByStatus()
	if err != nil {
		t.Fatalf("CountEmailDeliveriesByStatus returned error: %v", err)
	}
	if counts[email.DeliveryStatusPending] != 1 || counts[email.DeliveryStatusRetryable] != 1 || counts[email.DeliveryStatusInProgress] != 1 || counts[email.DeliveryStatusFailed] != 1 {
		t.Fatalf("counts = %#v, want one pending/retryable/in-progress/failed", counts)
	}

	oldest, err := repo.OldestEmailDeliveriesByStatus()
	if err != nil {
		t.Fatalf("OldestEmailDeliveriesByStatus returned error: %v", err)
	}
	if !oldest[email.DeliveryStatusPending].Equal(now) || !oldest[email.DeliveryStatusRetryable].Equal(now) || !oldest[email.DeliveryStatusInProgress].Equal(now.Add(2*time.Minute)) {
		t.Fatalf("oldest = %#v, want pending/retryable/in-progress times", oldest)
	}
	stale, err := repo.CountStaleInProgressEmailDeliveries(now.Add(3 * time.Minute))
	if err != nil {
		t.Fatalf("CountStaleInProgressEmailDeliveries returned error: %v", err)
	}
	if stale != 1 {
		t.Fatalf("stale in-progress count = %d, want 1", stale)
	}

	recent, err := repo.ListLastEmailDeliveryResults()
	if err != nil {
		t.Fatalf("ListLastEmailDeliveryResults returned error: %v", err)
	}
	if len(recent) < 2 || recent[0].Kind != email.DeliveryTest || recent[0].Recipient != "test@example.com" || recent[0].Status != email.DeliveryStatusSent || recent[1].Status != email.DeliveryStatusFailed || recent[1].Error != "smtp rejected" {
		t.Fatalf("recent results = %#v, want sent test then failed delivery", recent)
	}

	version, err := repo.MigrationVersion()
	if err != nil {
		t.Fatalf("MigrationVersion returned error: %v", err)
	}
	if version != latestMigrationVersion {
		t.Fatalf("version = %d, want %d", version, latestMigrationVersion)
	}
}

func TestBookingRepositoryMigrationStateRequiresEveryExpectedVersion(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM schema_migrations WHERE version = 7`); err != nil {
		t.Fatalf("delete schema version: %v", err)
	}

	current, expected, err := NewBookingRepository(db).MigrationState()
	if err == nil {
		t.Fatalf("MigrationState error = nil, want missing version error")
	}
	if current != latestMigrationVersion || expected != latestMigrationVersion {
		t.Fatalf("MigrationState = (%d, %d), want (%d, %d)", current, expected, latestMigrationVersion, latestMigrationVersion)
	}
	if !strings.Contains(err.Error(), "version 7 missing") {
		t.Fatalf("MigrationState error = %v, want version 7 missing", err)
	}
}

func TestBookingRepositoryMigrationStateRejectsNewerVersion(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	newerVersion := latestMigrationVersion + 1
	if _, err := db.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, newerVersion, formatTime(time.Now().UTC())); err != nil {
		t.Fatalf("insert newer schema version: %v", err)
	}

	current, expected, err := NewBookingRepository(db).MigrationState()
	if current != newerVersion || expected != latestMigrationVersion {
		t.Fatalf("MigrationState = (%d, %d), want (%d, %d)", current, expected, newerVersion, latestMigrationVersion)
	}
	if err == nil || !strings.Contains(err.Error(), "newer than supported") {
		t.Fatalf("MigrationState error = %v, want newer schema error", err)
	}
}

func TestMigrateVersion20EmailDeliveryConstraints(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewBookingRepository(db)
	id, err := repo.EnqueueEmailDelivery("booking_1", email.DeliveryBookingConfirmation, "ada@example.com", email.Message{Subject: "Booking confirmed"}, time.Now().UTC())
	if err != nil {
		t.Fatalf("EnqueueEmailDelivery returned error: %v", err)
	}
	if _, err := db.Exec(`UPDATE email_deliveries SET status = ? WHERE id = ?`, email.DeliveryStatusInProgress, id); err != nil {
		t.Fatalf("set in-progress status: %v", err)
	}
	if _, err := db.Exec(`UPDATE email_deliveries SET status = 'unknown' WHERE id = ?`, id); err == nil {
		t.Fatalf("set unknown status error = nil, want constraint failure")
	}
	if _, err := db.Exec(`INSERT INTO email_deliveries (booking_uid, kind, recipient, status, created_at) VALUES (?, ?, ?, ?, ?)`, "booking_2", "unknown_kind", "ada@example.com", email.DeliveryStatusPending, formatTime(time.Now().UTC())); err == nil {
		t.Fatalf("insert unknown kind error = nil, want constraint failure")
	}
}

func TestBookingRepositoryReportsPendingHoldsAndCalendarFailures(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewBookingRepository(db)
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	if err := repo.SaveBooking(booking.Booking{
		UID:               "hold_1",
		ManageToken:       "manage_hold_1",
		PageSlug:          "default",
		HostUserUID:       "system",
		Status:            booking.BookingStatusPending,
		PaymentStatus:     booking.PaymentStatusPending,
		PaymentProviderID: "manual_hold_1",
		EventSlug:         "intro",
		CustomerName:      "Ada",
		CustomerEmail:     "ada@example.com",
		CreatedAt:         now,
		Start:             now.Add(time.Hour),
		End:               now.Add(2 * time.Hour),
		ExpiresAt:         now.Add(30 * time.Minute),
	}); err != nil {
		t.Fatalf("SaveBooking pending hold returned error: %v", err)
	}
	count, err := repo.CountPendingPaidHolds(now)
	if err != nil {
		t.Fatalf("CountPendingPaidHolds returned error: %v", err)
	}
	if count != 1 {
		t.Fatalf("pending hold count = %d, want 1", count)
	}

	if _, err := repo.SaveCalendarSource(calendar.Source{HostUserUID: "system", Name: "work", URL: "https://example.com/work.ics", Enabled: true}); err != nil {
		t.Fatalf("SaveCalendarSource failure source returned error: %v", err)
	}
	if _, err := repo.SaveCalendarSource(calendar.Source{HostUserUID: "system", Name: "ok", URL: "https://example.com/ok.ics", Enabled: true}); err != nil {
		t.Fatalf("SaveCalendarSource success source returned error: %v", err)
	}
	if _, err := repo.SaveCalendarSource(calendar.Source{HostUserUID: "system", Name: "never", URL: "https://example.com/never.ics", Enabled: true}); err != nil {
		t.Fatalf("SaveCalendarSource never-synced source returned error: %v", err)
	}
	if err := repo.SaveCalendarSyncResult(calendar.Source{HostUserUID: "system", Name: "work", LastSyncAt: now, LastSyncResult: "fetch calendar: timeout"}); err != nil {
		t.Fatalf("SaveCalendarSyncResult failure returned error: %v", err)
	}
	if err := repo.SaveCalendarSyncResult(calendar.Source{HostUserUID: "system", Name: "ok", LastSyncAt: now, LastSyncResult: "Imported 2 busy windows."}); err != nil {
		t.Fatalf("SaveCalendarSyncResult success returned error: %v", err)
	}
	failures, err := repo.ListRecentCalendarSyncFailures(5)
	if err != nil {
		t.Fatalf("ListRecentCalendarSyncFailures returned error: %v", err)
	}
	if len(failures) != 1 || failures[0].Name != "work" || failures[0].LastFailedSyncResult != "fetch calendar: timeout" {
		t.Fatalf("failures = %#v, want work timeout", failures)
	}
	warnings, err := repo.ListCalendarSyncWarnings(5, now.Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("ListCalendarSyncWarnings returned error: %v", err)
	}
	if len(warnings) != 2 {
		t.Fatalf("warnings = %#v, want failed and never-synced sources", warnings)
	}
	warningNames := map[string]bool{warnings[0].Name: true, warnings[1].Name: true}
	if !warningNames["work"] || !warningNames["never"] {
		t.Fatalf("warning names = %#v, want work and never", warningNames)
	}
}

func TestMigrateRecordsSchemaVersionOnce(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("first migrate: %v", err)
	}
	if err := Migrate(db); err != nil {
		t.Fatalf("second migrate: %v", err)
	}

	var count int
	if err := db.QueryRow(`SELECT count(*) FROM schema_migrations WHERE version IN (1, 2)`).Scan(&count); err != nil {
		t.Fatalf("query schema version count: %v", err)
	}
	if count != 2 {
		t.Fatalf("version row count = %d, want 2", count)
	}
}

func TestMigrateVersion2AddsEventSlugToLegacyBookings(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if _, err := db.Exec(`
		CREATE TABLE schema_migrations (
			version INTEGER PRIMARY KEY,
			applied_at TEXT NOT NULL
		);
		CREATE TABLE bookings (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			uid TEXT NOT NULL UNIQUE,
			manage_token TEXT NOT NULL UNIQUE,
			status TEXT NOT NULL,
			customer_name TEXT NOT NULL,
			customer_email TEXT NOT NULL,
			customer_phone TEXT,
			created_at TEXT NOT NULL,
			start_at TEXT NOT NULL,
			end_at TEXT NOT NULL,
			CHECK (status IN ('confirmed', 'cancelled')),
			CHECK (end_at > start_at)
		);
		INSERT INTO schema_migrations (version, applied_at) VALUES (1, '2026-01-01T00:00:00.000000000Z');
	`); err != nil {
		t.Fatalf("create legacy schema: %v", err)
	}

	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	end := time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC)
	if _, err := db.Exec(
		`INSERT INTO bookings (
			uid, manage_token, status, customer_name, customer_email, customer_phone,
			created_at, start_at, end_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"uid_1",
		"token_1",
		booking.BookingStatusConfirmed,
		"Ada Lovelace",
		"ada@example.com",
		"",
		formatTime(time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)),
		formatTime(start),
		formatTime(end),
	); err != nil {
		t.Fatalf("insert legacy booking: %v", err)
	}

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	bookings, err := NewBookingRepository(db).ListBookings(start.Add(-time.Hour), end.Add(time.Hour))
	if err != nil {
		t.Fatalf("ListBookings returned error: %v", err)
	}
	if len(bookings) != 1 || bookings[0].UID != "uid_1" || bookings[0].EventSlug != "" {
		t.Fatalf("bookings = %#v, want legacy booking with empty EventSlug", bookings)
	}

	var count int
	if err := db.QueryRow(`SELECT count(*) FROM schema_migrations WHERE version = 2`).Scan(&count); err != nil {
		t.Fatalf("query schema version 2: %v", err)
	}
	if count != 1 {
		t.Fatalf("version 2 count = %d, want 1", count)
	}
}

func TestMigratePreservesExistingBookings(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("first migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	end := time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC)
	if err := repo.SaveBooking(validBooking("uid_1", start, end)); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}

	if err := Migrate(db); err != nil {
		t.Fatalf("second migrate: %v", err)
	}

	busy, err := repo.BusyWindows(start.Add(-time.Hour), end.Add(time.Hour))
	if err != nil {
		t.Fatalf("BusyWindows returned error: %v", err)
	}
	assertTimeRangesEqual(t, busy, []booking.TimeRange{{Start: start, End: end}})
}

func TestBookingRepositoryRejectsOverlappingBooking(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	loc := time.UTC
	if err := repo.SaveBooking(validBooking(
		"uid_1",
		time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
		time.Date(2026, time.January, 12, 9, 30, 0, 0, loc),
	)); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}

	err = repo.SaveBooking(validBooking(
		"uid_2",
		time.Date(2026, time.January, 12, 9, 15, 0, 0, loc),
		time.Date(2026, time.January, 12, 9, 45, 0, 0, loc),
	))
	assertErrorContains(t, err, "booking overlaps existing booking")
}

func TestBookingRepositoryConcurrentSameSlotAllowsOnlyOneBooking(t *testing.T) {
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "bookings.db")+"?_busy_timeout=5000")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(2)

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	end := time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC)
	bookings := []booking.Booking{
		validBooking("uid_1", start, end),
		validBooking("uid_2", start, end),
	}

	startLine := make(chan struct{})
	errs := make(chan error, len(bookings))
	var wg sync.WaitGroup
	for _, b := range bookings {
		b := b
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startLine
			errs <- repo.SaveBooking(b)
		}()
	}

	close(startLine)
	wg.Wait()
	close(errs)

	successes := 0
	overlaps := 0
	for err := range errs {
		if err == nil {
			successes++
			continue
		}
		if strings.Contains(err.Error(), "booking overlaps existing booking") {
			overlaps++
			continue
		}
		t.Fatalf("SaveBooking returned unexpected error: %v", err)
	}
	if successes != 1 || overlaps != 1 {
		t.Fatalf("successes = %d, overlaps = %d, want 1 success and 1 overlap", successes, overlaps)
	}

	var count int
	if err := db.QueryRow(`SELECT count(*) FROM bookings WHERE start_at = ? AND end_at = ?`, formatTime(start), formatTime(end)).Scan(&count); err != nil {
		t.Fatalf("count bookings: %v", err)
	}
	if count != 1 {
		t.Fatalf("booking count = %d, want 1", count)
	}
}

func TestBookingRepositoryConcurrentPartiallyOverlappingSlotAllowsOnlyOneBooking(t *testing.T) {
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "bookings.db")+"?_busy_timeout=5000")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(2)

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	firstStart := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	firstEnd := time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC)
	secondStart := time.Date(2026, time.January, 12, 9, 15, 0, 0, time.UTC)
	secondEnd := time.Date(2026, time.January, 12, 9, 45, 0, 0, time.UTC)
	bookings := []booking.Booking{
		validBooking("uid_1", firstStart, firstEnd),
		validBooking("uid_2", secondStart, secondEnd),
	}

	startLine := make(chan struct{})
	errs := make(chan error, len(bookings))
	var wg sync.WaitGroup
	for _, b := range bookings {
		b := b
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startLine
			errs <- repo.SaveBooking(b)
		}()
	}

	close(startLine)
	wg.Wait()
	close(errs)

	successes := 0
	overlaps := 0
	for err := range errs {
		if err == nil {
			successes++
			continue
		}
		if strings.Contains(err.Error(), "booking overlaps existing booking") {
			overlaps++
			continue
		}
		t.Fatalf("SaveBooking returned unexpected error: %v", err)
	}
	if successes != 1 || overlaps != 1 {
		t.Fatalf("successes = %d, overlaps = %d, want 1 success and 1 overlap", successes, overlaps)
	}

	var count int
	if err := db.QueryRow(`SELECT count(*) FROM bookings WHERE start_at < ? AND end_at > ?`, formatTime(secondEnd), formatTime(firstStart)).Scan(&count); err != nil {
		t.Fatalf("count bookings: %v", err)
	}
	if count != 1 {
		t.Fatalf("booking count = %d, want 1", count)
	}
}

func TestBookingRepositoryPendingBookingBlocksSlot(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	start := time.Now().UTC().Add(24 * time.Hour)
	end := start.Add(30 * time.Minute)
	pending := validBooking("uid_1", start, end)
	pending.Status = booking.BookingStatusPending
	pending.PaymentStatus = booking.PaymentStatusPending
	pending.ExpiresAt = time.Now().UTC().Add(time.Hour)
	if err := repo.SaveBooking(pending); err != nil {
		t.Fatalf("SaveBooking pending returned error: %v", err)
	}

	err = repo.SaveBooking(validBooking("uid_2", start, end))
	assertErrorContains(t, err, "booking overlaps existing booking")

	busy, err := repo.BusyWindows(start.Add(-time.Hour), end.Add(time.Hour))
	if err != nil {
		t.Fatalf("BusyWindows returned error: %v", err)
	}
	assertTimeRangesEqual(t, busy, []booking.TimeRange{{Start: start, End: end}})
}

func TestBookingRepositoryRescheduleReleasesOldSlotAndBlocksNewSlot(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewBookingRepository(db)

	oldStart := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	oldEnd := oldStart.Add(30 * time.Minute)
	newStart := time.Date(2026, time.January, 12, 10, 0, 0, 0, time.UTC)
	newEnd := newStart.Add(30 * time.Minute)
	if err := repo.SaveBooking(validBooking("uid_1", oldStart, oldEnd)); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}

	rescheduled, err := repo.RescheduleBooking("uid_1", "token_uid_1", newStart, newEnd)
	if err != nil {
		t.Fatalf("RescheduleBooking returned error: %v", err)
	}
	if !rescheduled.Start.Equal(newStart) || !rescheduled.End.Equal(newEnd) {
		t.Fatalf("rescheduled time = %v-%v, want %v-%v", rescheduled.Start, rescheduled.End, newStart, newEnd)
	}
	if rescheduled.Sequence != 1 {
		t.Fatalf("sequence = %d, want 1", rescheduled.Sequence)
	}
	if err := repo.SaveBooking(validBooking("uid_2", oldStart, oldEnd)); err != nil {
		t.Fatalf("SaveBooking old slot returned error: %v", err)
	}
	err = repo.SaveBooking(validBooking("uid_3", newStart, newEnd))
	assertErrorContains(t, err, "booking overlaps existing booking")
}

func TestBookingRepositoryReschedulePreservesGuestsNotesAndPayment(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewBookingRepository(db)

	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	saved := validBooking("uid_1", start, start.Add(30*time.Minute))
	saved.CustomerNotes = "Keep these notes"
	saved.PaymentStatus = booking.PaymentStatusPaid
	saved.PaymentProviderID = "manual_123"
	saved.PaidAt = time.Date(2026, time.January, 1, 12, 5, 0, 0, time.UTC)
	saved.Guests = []booking.BookingGuest{{UID: "guest_1", Email: "grace@example.com", Status: booking.BookingGuestStatusInvited, DeclineToken: "decline_1", CreatedAt: saved.CreatedAt}}
	if err := repo.SaveBooking(saved); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}

	newStart := start.Add(time.Hour)
	rescheduled, err := repo.RescheduleBooking("uid_1", "token_uid_1", newStart, newStart.Add(30*time.Minute))
	if err != nil {
		t.Fatalf("RescheduleBooking returned error: %v", err)
	}
	if rescheduled.CustomerNotes != saved.CustomerNotes || rescheduled.PaymentStatus != booking.PaymentStatusPaid || rescheduled.PaymentProviderID != "manual_123" || !rescheduled.PaidAt.Equal(saved.PaidAt) {
		t.Fatalf("rescheduled = %#v, want preserved notes and payment", rescheduled)
	}
	if len(rescheduled.Guests) != 1 || rescheduled.Guests[0].Email != "grace@example.com" || rescheduled.Guests[0].DeclineToken != "decline_1" {
		t.Fatalf("guests = %#v, want preserved guest", rescheduled.Guests)
	}
}

func TestBookingRepositoryRescheduleRejectsTakenSlot(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewBookingRepository(db)

	firstStart := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	secondStart := time.Date(2026, time.January, 12, 10, 0, 0, 0, time.UTC)
	if err := repo.SaveBooking(validBooking("uid_1", firstStart, firstStart.Add(30*time.Minute))); err != nil {
		t.Fatalf("SaveBooking first returned error: %v", err)
	}
	if err := repo.SaveBooking(validBooking("uid_2", secondStart, secondStart.Add(30*time.Minute))); err != nil {
		t.Fatalf("SaveBooking second returned error: %v", err)
	}

	_, err = repo.RescheduleBooking("uid_1", "token_uid_1", secondStart, secondStart.Add(30*time.Minute))
	assertErrorContains(t, err, "booking overlaps existing booking")
	loaded, err := repo.LoadBookingByUID("uid_1")
	if err != nil {
		t.Fatalf("LoadBookingByUID returned error: %v", err)
	}
	if !loaded.Start.Equal(firstStart) {
		t.Fatalf("booking moved to %v after rejected reschedule", loaded.Start)
	}
}

func TestBookingRepositoryRescheduleRejectsCancelledAndExpired(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewBookingRepository(db)

	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	cancelled := validBooking("uid_1", start, start.Add(30*time.Minute))
	cancelled.Status = booking.BookingStatusCancelled
	if err := repo.SaveBooking(cancelled); err != nil {
		t.Fatalf("SaveBooking cancelled returned error: %v", err)
	}
	expired := validBooking("uid_2", start.Add(time.Hour), start.Add(time.Hour+30*time.Minute))
	expired.Status = booking.BookingStatusExpired
	expired.PaymentStatus = booking.PaymentStatusPending
	expired.ExpiresAt = time.Now().UTC().Add(-time.Hour)
	if err := repo.SaveBooking(expired); err != nil {
		t.Fatalf("SaveBooking expired returned error: %v", err)
	}

	_, err = repo.RescheduleBooking("uid_1", "token_uid_1", start.Add(2*time.Hour), start.Add(2*time.Hour+30*time.Minute))
	assertErrorContains(t, err, "booking cannot be rescheduled")
	_, err = repo.RescheduleBooking("uid_2", "token_uid_2", start.Add(2*time.Hour), start.Add(2*time.Hour+30*time.Minute))
	assertErrorContains(t, err, "booking cannot be rescheduled")
}

func TestBookingRepositoryExpiredPendingBookingDoesNotBlockSlot(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	start := time.Now().UTC().Add(24 * time.Hour)
	end := start.Add(30 * time.Minute)
	pending := validBooking("uid_1", start, end)
	pending.Status = booking.BookingStatusPending
	pending.PaymentStatus = booking.PaymentStatusPending
	pending.ExpiresAt = time.Now().UTC().Add(-time.Hour)
	if err := repo.SaveBooking(pending); err != nil {
		t.Fatalf("SaveBooking pending returned error: %v", err)
	}

	busy, err := repo.BusyWindows(start.Add(-time.Hour), end.Add(time.Hour))
	if err != nil {
		t.Fatalf("BusyWindows returned error: %v", err)
	}
	assertTimeRangesEqual(t, busy, nil)

	if err := repo.SaveBooking(validBooking("uid_2", start, end)); err != nil {
		t.Fatalf("SaveBooking after expired pending returned error: %v", err)
	}
}

func TestBookingRepositoryExpirePendingPaidBookings(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	now := time.Now().UTC()
	start := now.Add(24 * time.Hour)
	expired := validBooking("uid_expired", start, start.Add(30*time.Minute))
	expired.Status = booking.BookingStatusPending
	expired.PaymentStatus = booking.PaymentStatusPending
	expired.PaymentProviderID = "manual_expired"
	expired.ExpiresAt = now.Add(-time.Minute)
	active := validBooking("uid_active", start.Add(time.Hour), start.Add(90*time.Minute))
	active.Status = booking.BookingStatusPending
	active.PaymentStatus = booking.PaymentStatusPending
	active.PaymentProviderID = "manual_active"
	active.ExpiresAt = now.Add(time.Hour)
	confirmed := validBooking("uid_confirmed", start.Add(2*time.Hour), start.Add(150*time.Minute))
	confirmed.PaymentStatus = booking.PaymentStatusPending
	confirmed.PaymentProviderID = "manual_confirmed"
	confirmed.ExpiresAt = now.Add(-time.Minute)
	for _, b := range []booking.Booking{expired, active, confirmed} {
		if err := repo.SaveBooking(b); err != nil {
			t.Fatalf("SaveBooking returned error: %v", err)
		}
	}

	count, err := repo.ExpirePendingPaidBookings(now)
	if err != nil {
		t.Fatalf("ExpirePendingPaidBookings returned error: %v", err)
	}
	if count != 1 {
		t.Fatalf("expired count = %d, want 1", count)
	}

	loadedExpired, err := repo.LoadBookingByUID("uid_expired")
	if err != nil {
		t.Fatalf("LoadBookingByUID expired returned error: %v", err)
	}
	loadedActive, err := repo.LoadBookingByUID("uid_active")
	if err != nil {
		t.Fatalf("LoadBookingByUID active returned error: %v", err)
	}
	if loadedExpired.Status != booking.BookingStatusExpired || loadedExpired.PaymentStatus != booking.PaymentStatusPending {
		t.Fatalf("expired booking = %#v", loadedExpired)
	}
	if loadedActive.Status != booking.BookingStatusPending {
		t.Fatalf("active booking status = %q, want pending", loadedActive.Status)
	}
	loadedConfirmed, err := repo.LoadBookingByUID("uid_confirmed")
	if err != nil {
		t.Fatalf("LoadBookingByUID confirmed returned error: %v", err)
	}
	if loadedConfirmed.Status != booking.BookingStatusConfirmed {
		t.Fatalf("confirmed booking status = %q, want confirmed", loadedConfirmed.Status)
	}
	events, err := repo.LoadPaymentEventsForBooking("uid_expired")
	if err != nil {
		t.Fatalf("LoadPaymentEventsForBooking expired returned error: %v", err)
	}
	assertPaymentEventTypes(t, events, []string{booking.PaymentEventExpired})

	busy, err := repo.BusyWindows(start.Add(-time.Hour), start.Add(3*time.Hour))
	if err != nil {
		t.Fatalf("BusyWindows returned error: %v", err)
	}
	assertTimeRangesEqual(t, busy, []booking.TimeRange{{Start: active.Start, End: active.End}, {Start: confirmed.Start, End: confirmed.End}})

	_, err = repo.ConfirmPaidBooking("manual_expired", now.Add(time.Minute), "", "")
	assertErrorContains(t, err, "booking payment hold expired")
}

func TestBookingRepositoryRejectsInvalidStatuses(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	end := start.Add(30 * time.Minute)
	invalidBookingStatus := validBooking("uid_1", start, end)
	invalidBookingStatus.Status = "held"
	assertErrorContains(t, repo.SaveBooking(invalidBookingStatus), "invalid booking status")

	invalidPaymentStatus := validBooking("uid_2", start, end)
	invalidPaymentStatus.PaymentStatus = "captured"
	assertErrorContains(t, repo.SaveBooking(invalidPaymentStatus), "invalid payment status")

	pending := validBooking("uid_3", start, end)
	pending.Status = booking.BookingStatusPending
	assertErrorContains(t, repo.SaveBooking(pending), "pending booking expires_at is required")

	paid := validBooking("uid_4", start, end)
	paid.PaymentStatus = booking.PaymentStatusPaid
	assertErrorContains(t, repo.SaveBooking(paid), "paid booking paid_at is required")

	paid.PaidAt = time.Date(2026, time.January, 1, 12, 5, 0, 0, time.UTC)
	assertErrorContains(t, repo.SaveBooking(paid), "paid booking payment_provider_id is required")
}

func TestBookingRepositoryPaymentFieldsRoundTrip(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	end := start.Add(30 * time.Minute)
	saved := validBooking("uid_1", start, end)
	saved.PaymentStatus = booking.PaymentStatusPaid
	saved.PaymentProviderID = "provider_123"
	saved.PaidAt = time.Date(2026, time.January, 1, 12, 5, 0, 0, time.UTC)
	saved.ExpiresAt = time.Date(2026, time.January, 1, 12, 10, 0, 0, time.UTC)
	if err := repo.SaveBooking(saved); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}

	bookings, err := repo.ListBookings(start.Add(-time.Hour), end.Add(time.Hour))
	if err != nil {
		t.Fatalf("ListBookings returned error: %v", err)
	}
	if len(bookings) != 1 {
		t.Fatalf("got %d bookings, want 1: %#v", len(bookings), bookings)
	}
	loaded := bookings[0]
	if loaded.PaymentStatus != saved.PaymentStatus || loaded.PaymentProviderID != saved.PaymentProviderID || !loaded.PaidAt.Equal(saved.PaidAt) || !loaded.ExpiresAt.Equal(saved.ExpiresAt) {
		t.Fatalf("payment fields = %#v, want %#v", loaded, saved)
	}
}

func TestBookingRepositoryUpdatePaymentReference(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	pending := validBooking("uid_1", start, start.Add(30*time.Minute))
	pending.Status = booking.BookingStatusPending
	pending.PaymentStatus = booking.PaymentStatusPending
	pending.PaymentProviderID = "manual_123"
	pending.ExpiresAt = now.Add(time.Hour)
	if err := repo.SaveBooking(pending); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}

	updated, err := repo.UpdatePaymentReference("uid_1", pending.ManageToken, "  transfer ABC-123  ", now)
	if err != nil {
		t.Fatalf("UpdatePaymentReference returned error: %v", err)
	}
	if updated.PaymentReference != "transfer ABC-123" {
		t.Fatalf("payment reference = %q", updated.PaymentReference)
	}

	loaded, err := repo.LoadBookingByUID("uid_1")
	if err != nil {
		t.Fatalf("LoadBookingByUID returned error: %v", err)
	}
	if loaded.PaymentReference != "transfer ABC-123" {
		t.Fatalf("loaded payment reference = %q", loaded.PaymentReference)
	}
}

func TestBookingRepositoryUpdatePaymentReferenceBlocksInactiveBookings(t *testing.T) {
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		status string
		expiry time.Time
	}{
		{name: "cancelled", status: booking.BookingStatusCancelled, expiry: now.Add(time.Hour)},
		{name: "expired status", status: booking.BookingStatusExpired, expiry: now.Add(time.Hour)},
		{name: "past expiry", status: booking.BookingStatusPending, expiry: now.Add(-time.Minute)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := sql.Open("sqlite3", ":memory:")
			if err != nil {
				t.Fatalf("open sqlite: %v", err)
			}
			defer db.Close()
			if err := Migrate(db); err != nil {
				t.Fatalf("migrate: %v", err)
			}

			repo := NewBookingRepository(db)
			start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
			saved := validBooking("uid_1", start, start.Add(30*time.Minute))
			saved.Status = tc.status
			saved.PaymentStatus = booking.PaymentStatusPending
			saved.PaymentProviderID = "manual_123"
			saved.ExpiresAt = tc.expiry
			if err := repo.SaveBooking(saved); err != nil {
				t.Fatalf("SaveBooking returned error: %v", err)
			}

			_, err = repo.UpdatePaymentReference("uid_1", saved.ManageToken, "late ref", now)
			assertErrorContains(t, err, "booking cannot accept payment reference")
		})
	}
}

func TestBookingRepositoryRecordsPaymentReferenceEvent(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	pending := validBooking("uid_ref_event", start, start.Add(30*time.Minute))
	pending.Status = booking.BookingStatusPending
	pending.PaymentStatus = booking.PaymentStatusPending
	pending.PaymentProviderID = "manual_ref"
	pending.ExpiresAt = now.Add(time.Hour)
	if err := repo.SaveBooking(pending); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}

	if _, err := repo.UpdatePaymentReference(pending.UID, pending.ManageToken, "transfer ABC-123", now); err != nil {
		t.Fatalf("UpdatePaymentReference returned error: %v", err)
	}

	events, err := repo.LoadPaymentEventsForBooking(pending.UID)
	if err != nil {
		t.Fatalf("LoadPaymentEventsForBooking returned error: %v", err)
	}
	assertPaymentEventTypes(t, events, []string{booking.PaymentEventReferenceSubmitted})
	if events[0].PaymentProviderID != "manual_ref" || !events[0].CreatedAt.Equal(now) {
		t.Fatalf("event = %#v, want provider and timestamp", events[0])
	}
}

func TestBookingRepositoryConfirmPaidBooking(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	end := start.Add(30 * time.Minute)
	pending := validBooking("uid_1", start, end)
	pending.Status = booking.BookingStatusPending
	pending.PaymentStatus = booking.PaymentStatusPending
	pending.PaymentProviderID = "manual_123"
	pending.OrganizerEmail = "host@example.com"
	pending.Sequence = 2
	pending.ExpiresAt = time.Date(2026, time.January, 1, 12, 15, 0, 0, time.UTC)
	if err := repo.SaveBooking(pending); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}

	paidAt := time.Date(2026, time.January, 1, 12, 5, 0, 0, time.UTC)
	confirmed, err := repo.ConfirmPaidBooking("manual_123", paidAt, "admin_uid", "admin@example.com")
	if err != nil {
		t.Fatalf("ConfirmPaidBooking returned error: %v", err)
	}

	if confirmed.Status != booking.BookingStatusConfirmed || confirmed.PaymentStatus != booking.PaymentStatusPaid {
		t.Fatalf("status/payment_status = %q/%q, want confirmed/paid", confirmed.Status, confirmed.PaymentStatus)
	}
	if confirmed.PaymentProviderID != "manual_123" || !confirmed.PaidAt.Equal(paidAt) || !confirmed.ConfirmedAt.Equal(paidAt) || confirmed.ConfirmedBy != "admin_uid" {
		t.Fatalf("payment fields = %#v, want manual_123/%v", confirmed, paidAt)
	}
	if confirmed.OrganizerEmail != "host@example.com" || confirmed.Sequence != 2 {
		t.Fatalf("organizer/sequence = %q/%d, want host@example.com/2", confirmed.OrganizerEmail, confirmed.Sequence)
	}
	events, err := repo.LoadPaymentEventsForBooking("uid_1")
	if err != nil {
		t.Fatalf("LoadPaymentEventsForBooking returned error: %v", err)
	}
	assertPaymentEventTypes(t, events, []string{booking.PaymentEventConfirmAttempt, booking.PaymentEventConfirmSuccess})
	if events[0].ActorUID != "admin_uid" || events[0].ActorEmail != "admin@example.com" || events[1].ActorUID != "admin_uid" || events[1].ActorEmail != "admin@example.com" {
		t.Fatalf("events = %#v, want authenticated actor", events)
	}
}

func TestBookingRepositoryConfirmPaidBookingTwiceOnlyConfirmsOnce(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	pending := validBooking("uid_1", start, start.Add(30*time.Minute))
	pending.Status = booking.BookingStatusPending
	pending.PaymentStatus = booking.PaymentStatusPending
	pending.PaymentProviderID = "manual_123"
	pending.ExpiresAt = time.Date(2026, time.January, 1, 12, 15, 0, 0, time.UTC)
	if err := repo.SaveBooking(pending); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}

	paidAt := time.Date(2026, time.January, 1, 12, 5, 0, 0, time.UTC)
	if _, err := repo.ConfirmPaidBooking("manual_123", paidAt, "", ""); err != nil {
		t.Fatalf("first ConfirmPaidBooking returned error: %v", err)
	}
	_, err = repo.ConfirmPaidBooking("manual_123", paidAt.Add(time.Minute), "", "")
	assertErrorContains(t, err, "booking not found")

	loaded, err := repo.LoadBookingByUID("uid_1")
	if err != nil {
		t.Fatalf("LoadBookingByUID returned error: %v", err)
	}
	if loaded.Status != booking.BookingStatusConfirmed || loaded.PaymentStatus != booking.PaymentStatusPaid || !loaded.PaidAt.Equal(paidAt) {
		t.Fatalf("booking after double confirm = %#v, want first paid confirmation only", loaded)
	}
}

func TestBookingRepositoryConcurrentConfirmPaidBookingOnlyOneSucceeds(t *testing.T) {
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "bookings.db")+"?_busy_timeout=5000")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(2)
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	pending := validBooking("uid_1", start, start.Add(30*time.Minute))
	pending.Status = booking.BookingStatusPending
	pending.PaymentStatus = booking.PaymentStatusPending
	pending.PaymentProviderID = "manual_123"
	pending.ExpiresAt = time.Date(2026, time.January, 1, 12, 15, 0, 0, time.UTC)
	if err := repo.SaveBooking(pending); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}

	startLine := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startLine
			_, err := repo.ConfirmPaidBooking("manual_123", time.Date(2026, time.January, 1, 12, 5+i, 0, 0, time.UTC), "", "")
			errs <- err
		}()
	}

	close(startLine)
	wg.Wait()
	close(errs)

	successes := 0
	notFound := 0
	for err := range errs {
		if err == nil {
			successes++
			continue
		}
		if strings.Contains(err.Error(), "booking not found") {
			notFound++
			continue
		}
		t.Fatalf("ConfirmPaidBooking returned unexpected error: %v", err)
	}
	if successes != 1 || notFound != 1 {
		t.Fatalf("successes = %d, notFound = %d, want 1 success and 1 not found", successes, notFound)
	}

	loaded, err := repo.LoadBookingByUID("uid_1")
	if err != nil {
		t.Fatalf("LoadBookingByUID returned error: %v", err)
	}
	if loaded.Status != booking.BookingStatusConfirmed || loaded.PaymentStatus != booking.PaymentStatusPaid {
		t.Fatalf("booking after concurrent confirm = %#v, want confirmed/paid", loaded)
	}
}

func TestBookingRepositoryConfirmPaidBookingAfterExpiryFailsClearly(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	expiresAt := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	pending := validBooking("uid_1", start, start.Add(30*time.Minute))
	pending.Status = booking.BookingStatusPending
	pending.PaymentStatus = booking.PaymentStatusPending
	pending.PaymentProviderID = "manual_123"
	pending.ExpiresAt = expiresAt
	if err := repo.SaveBooking(pending); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}
	_, err = repo.ConfirmPaidBooking("manual_123", expiresAt.Add(time.Minute), "", "")
	assertErrorContains(t, err, "booking payment hold expired")
}

func TestBookingRepositoryLoadBookingByUIDAndManageToken(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	saved := validBooking("uid_load", start, start.Add(30*time.Minute))
	saved.ManageToken = "token_load"
	if err := repo.SaveBooking(saved); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}

	loaded, err := repo.LoadBookingByUIDAndManageToken("uid_load", "token_load")
	if err != nil {
		t.Fatalf("LoadBookingByUIDAndManageToken returned error: %v", err)
	}
	if loaded.UID != saved.UID || loaded.ManageToken != saved.ManageToken || loaded.CustomerEmail != saved.CustomerEmail {
		t.Fatalf("loaded booking = %#v, want %#v", loaded, saved)
	}

	_, err = repo.LoadBookingByUIDAndManageToken("uid_load", "wrong")
	assertErrorContains(t, err, "booking not found")
}

func TestBookingRepositoryPersistsBookingNotesAndGuests(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	saved := validBooking("uid_guests", start, start.Add(30*time.Minute))
	saved.CustomerNotes = "We should talk about onboarding."
	saved.Guests = []booking.BookingGuest{{
		UID:          "guest_1",
		Email:        "grace@example.com",
		Status:       booking.BookingGuestStatusInvited,
		DeclineToken: "guest_token_1",
		CreatedAt:    saved.CreatedAt,
	}}
	if err := repo.SaveBooking(saved); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}

	loaded, err := repo.LoadBookingByUID("uid_guests")
	if err != nil {
		t.Fatalf("LoadBookingByUID returned error: %v", err)
	}
	if loaded.CustomerNotes != saved.CustomerNotes {
		t.Fatalf("customer notes = %q, want %q", loaded.CustomerNotes, saved.CustomerNotes)
	}
	if len(loaded.Guests) != 1 || loaded.Guests[0].UID != "guest_1" || loaded.Guests[0].Email != "grace@example.com" || loaded.Guests[0].Status != booking.BookingGuestStatusInvited || loaded.Guests[0].DeclineToken != "guest_token_1" {
		t.Fatalf("guests = %#v, want saved guest", loaded.Guests)
	}

	listed, err := repo.ListBookings(start.Add(-time.Hour), start.Add(time.Hour))
	if err != nil {
		t.Fatalf("ListBookings returned error: %v", err)
	}
	if len(listed) != 1 || listed[0].CustomerNotes != saved.CustomerNotes || len(listed[0].Guests) != 1 {
		t.Fatalf("listed bookings = %#v, want booking with notes and guest", listed)
	}
}

func TestBookingRepositoryDeclinesBookingGuest(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	saved := validBooking("uid_decline", start, start.Add(30*time.Minute))
	saved.Guests = []booking.BookingGuest{{
		UID:          "guest_decline",
		Email:        "grace@example.com",
		Status:       booking.BookingGuestStatusInvited,
		DeclineToken: "decline_token",
		CreatedAt:    saved.CreatedAt,
	}}
	if err := repo.SaveBooking(saved); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}

	respondedAt := time.Date(2026, time.January, 2, 12, 0, 0, 0, time.UTC)
	if err := repo.DeclineBookingGuest("uid_decline", "guest_decline", "decline_token", respondedAt); err != nil {
		t.Fatalf("DeclineBookingGuest returned error: %v", err)
	}
	loaded, err := repo.LoadBookingByUID("uid_decline")
	if err != nil {
		t.Fatalf("LoadBookingByUID returned error: %v", err)
	}
	if loaded.Status != booking.BookingStatusConfirmed {
		t.Fatalf("booking status = %q, want confirmed", loaded.Status)
	}
	if len(loaded.Guests) != 1 || loaded.Guests[0].Status != booking.BookingGuestStatusDeclined || !loaded.Guests[0].RespondedAt.Equal(respondedAt) {
		t.Fatalf("guests = %#v, want declined guest", loaded.Guests)
	}

	err = repo.DeclineBookingGuest("uid_decline", "guest_decline", "wrong", respondedAt)
	assertErrorContains(t, err, "booking guest not found")
}

func TestBookingRepositoryConfirmPaidBookingMissingProvider(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	_, err = NewBookingRepository(db).ConfirmPaidBooking("manual_missing", time.Now().UTC(), "", "")
	assertErrorContains(t, err, "booking not found")
}

func TestBookingRepositoryRejectsConfirmingExpiredPaidBooking(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	end := start.Add(30 * time.Minute)
	pending := validBooking("uid_1", start, end)
	pending.Status = booking.BookingStatusPending
	pending.PaymentStatus = booking.PaymentStatusPending
	pending.PaymentProviderID = "manual_123"
	pending.ExpiresAt = time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	if err := repo.SaveBooking(pending); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}

	_, err = repo.ConfirmPaidBooking("manual_123", time.Date(2026, time.January, 1, 12, 5, 0, 0, time.UTC), "", "")
	assertErrorContains(t, err, "booking payment hold expired")
	events, loadErr := repo.LoadPaymentEventsForBooking("uid_1")
	if loadErr != nil {
		t.Fatalf("LoadPaymentEventsForBooking returned error: %v", loadErr)
	}
	assertPaymentEventTypes(t, events, []string{booking.PaymentEventConfirmAttempt, booking.PaymentEventConfirmFailure})
}

func TestBookingRepositoryForceCancelPendingPaidBookingPreventsConfirm(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	end := start.Add(30 * time.Minute)
	pending := validBooking("uid_1", start, end)
	pending.Status = booking.BookingStatusPending
	pending.PaymentStatus = booking.PaymentStatusPending
	pending.PaymentProviderID = "manual_123"
	pending.ExpiresAt = time.Date(2026, time.January, 1, 12, 15, 0, 0, time.UTC)
	if err := repo.SaveBooking(pending); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}
	if err := repo.ForceCancelBooking("uid_1", "", ""); err != nil {
		t.Fatalf("ForceCancelBooking returned error: %v", err)
	}

	_, err = repo.ConfirmPaidBooking("manual_123", time.Date(2026, time.January, 1, 12, 5, 0, 0, time.UTC), "", "")
	assertErrorContains(t, err, "booking not found")

	busy, err := repo.BusyWindows(start.Add(-time.Hour), end.Add(time.Hour))
	if err != nil {
		t.Fatalf("BusyWindows returned error: %v", err)
	}
	assertTimeRangesEqual(t, busy, nil)
}

func TestBookingRepositoryCancelPendingFreesSlot(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	start := time.Now().UTC().Add(24 * time.Hour)
	end := start.Add(30 * time.Minute)
	pending := validBooking("uid_1", start, end)
	pending.Status = booking.BookingStatusPending
	pending.PaymentStatus = booking.PaymentStatusPending
	pending.ExpiresAt = time.Now().UTC().Add(time.Hour)
	if err := repo.SaveBooking(pending); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}
	if err := repo.CancelBooking("uid_1", "token_uid_1"); err != nil {
		t.Fatalf("CancelBooking returned error: %v", err)
	}
	events, err := repo.LoadPaymentEventsForBooking("uid_1")
	if err != nil {
		t.Fatalf("LoadPaymentEventsForBooking returned error: %v", err)
	}
	assertPaymentEventTypes(t, events, []string{booking.PaymentEventCancelPending})

	busy, err := repo.BusyWindows(start.Add(-time.Hour), end.Add(time.Hour))
	if err != nil {
		t.Fatalf("BusyWindows returned error: %v", err)
	}
	assertTimeRangesEqual(t, busy, nil)
	if err := repo.SaveBooking(validBooking("uid_2", start, end)); err != nil {
		t.Fatalf("SaveBooking after cancellation returned error: %v", err)
	}
}

func TestBookingRepositoryCancelFreesSlotAndAllowsRebooking(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	loc := time.UTC
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, loc)
	end := time.Date(2026, time.January, 12, 9, 30, 0, 0, loc)
	if err := repo.SaveBooking(validBooking("uid_1", start, end)); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}

	if err := repo.CancelBooking("uid_1", "token_uid_1"); err != nil {
		t.Fatalf("CancelBooking returned error: %v", err)
	}

	busy, err := repo.BusyWindows(start.Add(-time.Hour), end.Add(time.Hour))
	if err != nil {
		t.Fatalf("BusyWindows returned error: %v", err)
	}
	assertTimeRangesEqual(t, busy, nil)

	if err := repo.SaveBooking(validBooking("uid_2", start, end)); err != nil {
		t.Fatalf("SaveBooking after cancellation returned error: %v", err)
	}
}

func TestBookingRepositoryCancellationIncrementsSequenceOnlyOnTransition(t *testing.T) {
	for _, force := range []bool{false, true} {
		t.Run(map[bool]string{false: "customer", true: "force"}[force], func(t *testing.T) {
			db, err := sql.Open("sqlite3", ":memory:")
			if err != nil {
				t.Fatalf("open sqlite: %v", err)
			}
			defer db.Close()
			if err := Migrate(db); err != nil {
				t.Fatalf("migrate: %v", err)
			}
			repo := NewBookingRepository(db)
			start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
			saved := validBooking("uid_1", start, start.Add(30*time.Minute))
			saved.Sequence = 4
			if err := repo.SaveBooking(saved); err != nil {
				t.Fatalf("SaveBooking: %v", err)
			}

			if force {
				err = repo.ForceCancelBooking(saved.UID, "admin", "admin@example.com")
			} else {
				err = repo.CancelBooking(saved.UID, saved.ManageToken)
			}
			if err != nil {
				t.Fatalf("cancel: %v", err)
			}
			loaded, err := repo.LoadBookingByUID(saved.UID)
			if err != nil {
				t.Fatalf("LoadBookingByUID: %v", err)
			}
			if loaded.Sequence != 5 || loaded.Status != booking.BookingStatusCancelled {
				t.Fatalf("booking = %#v, want cancelled sequence 5", loaded)
			}

			if force {
				err = repo.ForceCancelBooking(saved.UID, "admin", "admin@example.com")
			} else {
				err = repo.CancelBooking(saved.UID, saved.ManageToken)
			}
			assertErrorContains(t, err, "booking not found")
			loaded, err = repo.LoadBookingByUID(saved.UID)
			if err != nil {
				t.Fatalf("LoadBookingByUID after repeat: %v", err)
			}
			if loaded.Sequence != 5 {
				t.Fatalf("sequence after repeated cancel = %d, want 5", loaded.Sequence)
			}
		})
	}
}

func TestBookingRepositoryCancelMissingBooking(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	err = repo.CancelBooking("missing", "bad_token")
	assertErrorContains(t, err, "booking not found")
}

func TestBookingRepositoryListsOverlappingConfirmedAndCancelledBookings(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	loc := time.UTC
	first := validBooking(
		"uid_b",
		time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
		time.Date(2026, time.January, 12, 9, 30, 0, 0, loc),
	)
	first.EventSlug = "intro-call"
	second := validBooking(
		"uid_a",
		time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
		time.Date(2026, time.January, 12, 9, 30, 0, 0, loc),
	)
	second.Status = booking.BookingStatusCancelled
	outside := validBooking(
		"uid_c",
		time.Date(2026, time.January, 12, 10, 0, 0, 0, loc),
		time.Date(2026, time.January, 12, 10, 30, 0, 0, loc),
	)

	for _, b := range []booking.Booking{second, first, outside} {
		if err := repo.SaveBooking(b); err != nil {
			t.Fatalf("SaveBooking(%s) returned error: %v", b.UID, err)
		}
	}

	bookings, err := repo.ListBookings(
		time.Date(2026, time.January, 12, 8, 30, 0, 0, loc),
		time.Date(2026, time.January, 12, 9, 15, 0, 0, loc),
	)
	if err != nil {
		t.Fatalf("ListBookings returned error: %v", err)
	}
	if len(bookings) != 2 {
		t.Fatalf("got %d bookings, want 2: %#v", len(bookings), bookings)
	}
	if bookings[0].UID != "uid_a" || bookings[1].UID != "uid_b" {
		t.Fatalf("booking order = %q, %q; want uid_a, uid_b", bookings[0].UID, bookings[1].UID)
	}
	if bookings[0].Status != booking.BookingStatusCancelled || bookings[1].Status != booking.BookingStatusConfirmed {
		t.Fatalf("statuses = %q, %q; want cancelled, confirmed", bookings[0].Status, bookings[1].Status)
	}
	if bookings[0].ManageToken != "token_uid_a" || bookings[0].CustomerName != second.CustomerName || !bookings[0].CreatedAt.Equal(second.CreatedAt) {
		t.Fatalf("loaded booking = %#v, want all fields from %#v", bookings[0], second)
	}
	if bookings[1].EventSlug != "intro-call" {
		t.Fatalf("event slug = %q, want intro-call", bookings[1].EventSlug)
	}
}

func TestBookingRepositoryRejectsInvalidBookingListRange(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	loc := time.UTC
	_, err = repo.ListBookings(
		time.Date(2026, time.January, 12, 10, 0, 0, 0, loc),
		time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
	)
	assertErrorContains(t, err, "booking list end must be after start")
}

func TestBookingRepositoryForceCancelByUID(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	loc := time.UTC
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, loc)
	end := time.Date(2026, time.January, 12, 9, 30, 0, 0, loc)
	if err := repo.SaveBooking(validBooking("uid_1", start, end)); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}

	if err := repo.ForceCancelBooking("uid_1", "admin_uid", "admin@example.com"); err != nil {
		t.Fatalf("ForceCancelBooking returned error: %v", err)
	}

	bookings, err := repo.ListBookings(start.Add(-time.Hour), end.Add(time.Hour))
	if err != nil {
		t.Fatalf("ListBookings returned error: %v", err)
	}
	if len(bookings) != 1 || bookings[0].Status != booking.BookingStatusCancelled {
		t.Fatalf("bookings = %#v, want one cancelled booking", bookings)
	}
	if err := repo.SaveBooking(validBooking("uid_2", start, end)); err != nil {
		t.Fatalf("SaveBooking after force cancellation returned error: %v", err)
	}
}

func TestBookingRepositoryForceCancelMissingBooking(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	err = repo.ForceCancelBooking("missing", "", "")
	assertErrorContains(t, err, "booking not found")
}

func TestBookingRepositoryRejectsInvalidBusyWindowQueryRange(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	loc := time.UTC
	_, err = repo.BusyWindows(
		time.Date(2026, time.January, 12, 10, 0, 0, 0, loc),
		time.Date(2026, time.January, 12, 9, 0, 0, 0, loc),
	)
	assertErrorContains(t, err, "busy window end must be after start")
}

func TestBookingRepositorySavesAndLoadsEventConfig(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	config := validEventConfig()
	config.Description = "A short discovery call."
	config.Location = "Room 4 or https://meet.example.com/intro"
	config.InviteeQuestion = "What should we cover?"
	config.InviteeQuestionDefault = "Please include your company, project stage, and goal."
	if err := repo.SaveEventConfig(config); err != nil {
		t.Fatalf("SaveEventConfig returned error: %v", err)
	}

	loaded, err := repo.LoadEventConfigBySlug("intro-call")
	if err != nil {
		t.Fatalf("LoadEventConfigBySlug returned error: %v", err)
	}

	if loaded.Slug != config.Slug || loaded.Name != config.Name || loaded.Description != config.Description || loaded.Location != config.Location || loaded.InviteeQuestion != config.InviteeQuestion || loaded.InviteeQuestionDefault != config.InviteeQuestionDefault || loaded.Timezone != config.Timezone {
		t.Fatalf("loaded config = %#v, want %#v", loaded, config)
	}
	if loaded.OrganizerEmail != "system@gomeet.local" {
		t.Fatalf("organizer email = %q, want system@gomeet.local", loaded.OrganizerEmail)
	}
	if loaded.Duration != config.Duration || loaded.SlotInterval != config.SlotInterval || loaded.MinNotice != config.MinNotice || loaded.MaxFuture != config.MaxFuture {
		t.Fatalf("loaded durations = %#v, want %#v", loaded, config)
	}
	if len(loaded.Availability) != 1 || loaded.Availability[0] != config.Availability[0] {
		t.Fatalf("loaded availability = %#v, want %#v", loaded.Availability, config.Availability)
	}
	if loaded.Paid || loaded.PriceCents != 0 || loaded.Currency != "" || loaded.PaymentTTL != 0 {
		t.Fatalf("paid fields = %#v, want zero-value free event", loaded)
	}
}

func TestBookingRepositoryCreateEventConfigRejectsExistingSlugWithoutOverwrite(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	first := validEventConfig()
	first.PageSlug = "sales"
	first.HostUserUID = "host_a"
	if err := repo.CreateEventConfig(first); err != nil {
		t.Fatalf("CreateEventConfig first returned error: %v", err)
	}
	duplicate := first
	duplicate.HostUserUID = "host_b"
	duplicate.Name = "Replacement"
	err = repo.CreateEventConfig(duplicate)
	assertErrorContains(t, err, "event slug already exists")

	loaded, err := repo.LoadEventConfigByPageSlug("sales", first.Slug)
	if err != nil {
		t.Fatalf("LoadEventConfigByPageSlug returned error: %v", err)
	}
	if loaded.HostUserUID != "host_a" || loaded.Name != first.Name {
		t.Fatalf("loaded config = %#v, existing event was overwritten", loaded)
	}
}

func TestBookingRepositoryPaidEventConfigRoundTripsThroughLoadAndList(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	config := validEventConfig()
	config.Description = "Paid consultation."
	config.Paid = true
	config.PriceCents = 5000
	config.Currency = "PLN"
	config.PaymentTTL = 15 * time.Minute
	config.PaymentInstructions = "Send a bank transfer before the hold expires."
	if err := repo.SaveEventConfig(config); err != nil {
		t.Fatalf("SaveEventConfig returned error: %v", err)
	}

	loaded, err := repo.LoadEventConfigBySlug("intro-call")
	if err != nil {
		t.Fatalf("LoadEventConfigBySlug returned error: %v", err)
	}
	assertPaidEventFields(t, loaded, config)

	configs, err := repo.ListEventConfigsByPageSlug("default")
	if err != nil {
		t.Fatalf("ListEventConfigsByPageSlug returned error: %v", err)
	}
	if len(configs) != 1 {
		t.Fatalf("got %d configs, want 1: %#v", len(configs), configs)
	}
	assertPaidEventFields(t, configs[0], config)
}

func TestBookingRepositoryLoadEventConfigMissingSlug(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	_, err = repo.LoadEventConfigBySlug("missing")
	assertErrorContains(t, err, "event config not found")
}

func TestBookingRepositoryEventConfigFullDayExceptionRoundTripsEmptyStartEnd(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	config := validEventConfig()
	config.Exceptions = []booking.AvailabilityException{{
		Date: time.Date(2026, time.July, 13, 0, 0, 0, 0, time.UTC),
		Type: booking.ExceptionUnavailable,
	}}
	if err := repo.SaveEventConfig(config); err != nil {
		t.Fatalf("SaveEventConfig returned error: %v", err)
	}

	loaded, err := repo.LoadEventConfigBySlug("intro-call")
	if err != nil {
		t.Fatalf("LoadEventConfigBySlug returned error: %v", err)
	}

	if len(loaded.Exceptions) != 1 {
		t.Fatalf("loaded %d exceptions, want 1", len(loaded.Exceptions))
	}
	if loaded.Exceptions[0].Start != "" || loaded.Exceptions[0].End != "" {
		t.Fatalf("exception start/end = %q/%q, want empty", loaded.Exceptions[0].Start, loaded.Exceptions[0].End)
	}
}

func TestBookingRepositoryLoadsEventExceptionDateInEventTimezone(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("load location: %v", err)
	}
	repo := NewBookingRepository(db)
	config := validEventConfig()
	config.Timezone = "America/New_York"
	config.Exceptions = []booking.AvailabilityException{{
		Date:  time.Date(2026, time.July, 13, 0, 0, 0, 0, loc),
		Start: "09:00",
		End:   "10:00",
		Type:  booking.ExceptionUnavailable,
	}}
	if err := repo.SaveEventConfig(config); err != nil {
		t.Fatalf("SaveEventConfig returned error: %v", err)
	}

	loaded, err := repo.LoadEventConfigBySlug("intro-call")
	if err != nil {
		t.Fatalf("LoadEventConfigBySlug returned error: %v", err)
	}

	got := loaded.Exceptions[0].Date.In(loc)
	if got.Year() != 2026 || got.Month() != time.July || got.Day() != 13 {
		t.Fatalf("exception date in event timezone = %s, want 2026-07-13", got)
	}
}

func TestMigrateCreatesDefaultPageAndSystemUser(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var count int
	if err := db.QueryRow(`
		SELECT count(*)
		FROM page_members
		JOIN pages ON pages.id = page_members.page_id
		JOIN users ON users.id = page_members.user_id
		WHERE pages.slug = 'default' AND pages.name = 'Default'
			AND users.uid = 'system' AND users.email = 'system@gomeet.local' AND users.name = 'System'
			AND page_members.role = 'owner'
	`).Scan(&count); err != nil {
		t.Fatalf("query default records: %v", err)
	}
	if count != 1 {
		t.Fatalf("default record count = %d, want 1", count)
	}
}

func TestBookingRepositoryAllowsSameEventSlugOnDifferentPages(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	first := validEventConfig()
	first.PageSlug = "sales"
	first.HostUserUID = "host_a"
	second := validEventConfig()
	second.PageSlug = "support"
	second.HostUserUID = "host_b"
	second.Name = "Support Intro"

	if err := repo.SaveEventConfig(first); err != nil {
		t.Fatalf("SaveEventConfig first returned error: %v", err)
	}
	if err := repo.SaveEventConfig(second); err != nil {
		t.Fatalf("SaveEventConfig second returned error: %v", err)
	}

	loaded, err := repo.LoadEventConfigByPageSlug("support", "intro-call")
	if err != nil {
		t.Fatalf("LoadEventConfigByPageSlug returned error: %v", err)
	}
	if loaded.PageSlug != "support" || loaded.HostUserUID != "host_b" || loaded.Name != "Support Intro" {
		t.Fatalf("loaded config = %#v, want support/host_b", loaded)
	}
}

func TestBookingRepositoryListEventConfigsByPageSlug(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	sales := validEventConfig()
	sales.PageSlug = "sales"
	sales.HostUserUID = "host_a"
	sales.Slug = "sales-intro"
	sales.Name = "Sales Intro"
	support := validEventConfig()
	support.PageSlug = "support"
	support.HostUserUID = "host_b"
	support.Slug = "support-intro"
	support.Name = "Support Intro"
	support.Description = "Support onboarding."
	for _, config := range []booking.EventConfig{sales, support} {
		if err := repo.SaveEventConfig(config); err != nil {
			t.Fatalf("SaveEventConfig(%s) returned error: %v", config.Slug, err)
		}
	}

	configs, err := repo.ListEventConfigsByPageSlug("support")
	if err != nil {
		t.Fatalf("ListEventConfigsByPageSlug returned error: %v", err)
	}
	if len(configs) != 1 {
		t.Fatalf("got %d configs, want 1: %#v", len(configs), configs)
	}
	if configs[0].PageSlug != "support" || configs[0].HostUserUID != "host_b" || configs[0].Slug != "support-intro" || configs[0].Description != support.Description {
		t.Fatalf("config = %#v, want support event", configs[0])
	}
	if len(configs[0].Availability) != 1 || configs[0].Availability[0] != support.Availability[0] {
		t.Fatalf("availability = %#v, want %#v", configs[0].Availability, support.Availability)
	}
}

func TestBookingRepositoryOverlapIsScopedByHost(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	end := time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC)
	first := validBooking("uid_1", start, end)
	first.PageSlug = "sales"
	first.HostUserUID = "host_a"
	if err := repo.SaveBooking(first); err != nil {
		t.Fatalf("SaveBooking first returned error: %v", err)
	}

	sameHost := validBooking("uid_2", start, end)
	sameHost.PageSlug = "support"
	sameHost.HostUserUID = "host_a"
	err = repo.SaveBooking(sameHost)
	assertErrorContains(t, err, "booking overlaps existing booking")

	differentHost := validBooking("uid_3", start, end)
	differentHost.PageSlug = "support"
	differentHost.HostUserUID = "host_b"
	if err := repo.SaveBooking(differentHost); err != nil {
		t.Fatalf("SaveBooking different host returned error: %v", err)
	}
}

func TestBookingRepositoryListBookingsForPageFilters(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBookingRepository(db)
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	end := time.Date(2026, time.January, 12, 9, 30, 0, 0, time.UTC)
	sales := validBooking("uid_1", start, end)
	sales.PageSlug = "sales"
	sales.HostUserUID = "host_a"
	support := validBooking("uid_2", start, end)
	support.PageSlug = "support"
	support.HostUserUID = "host_b"
	for _, b := range []booking.Booking{sales, support} {
		if err := repo.SaveBooking(b); err != nil {
			t.Fatalf("SaveBooking(%s) returned error: %v", b.UID, err)
		}
	}

	bookings, err := repo.ListBookingsForPage("support", start.Add(-time.Hour), end.Add(time.Hour))
	if err != nil {
		t.Fatalf("ListBookingsForPage returned error: %v", err)
	}
	if len(bookings) != 1 || bookings[0].UID != "uid_2" || bookings[0].PageSlug != "support" || bookings[0].HostUserUID != "host_b" {
		t.Fatalf("bookings = %#v, want support booking", bookings)
	}
}

func assertTimeRangesEqual(t *testing.T, got, want []booking.TimeRange) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("got %d ranges, want %d: %#v", len(got), len(want), got)
	}

	for i := range want {
		if !got[i].Start.Equal(want[i].Start) || !got[i].End.Equal(want[i].End) {
			t.Fatalf("range %d = %#v, want %#v", i, got[i], want[i])
		}
	}
}

func assertPaidEventFields(t *testing.T, got, want booking.EventConfig) {
	t.Helper()

	if got.Paid != want.Paid || got.PriceCents != want.PriceCents || got.Currency != want.Currency || got.PaymentTTL != want.PaymentTTL || got.PaymentInstructions != want.PaymentInstructions {
		t.Fatalf("paid fields = paid:%t price:%d currency:%q ttl:%s instructions:%q, want paid:%t price:%d currency:%q ttl:%s instructions:%q", got.Paid, got.PriceCents, got.Currency, got.PaymentTTL, got.PaymentInstructions, want.Paid, want.PriceCents, want.Currency, want.PaymentTTL, want.PaymentInstructions)
	}
}

func assertPaymentEventTypes(t *testing.T, events []booking.PaymentEvent, want []string) {
	t.Helper()
	if len(events) != len(want) {
		t.Fatalf("got %d payment events, want %d: %#v", len(events), len(want), events)
	}
	for i := range want {
		if events[i].Type != want[i] {
			t.Fatalf("event %d type = %q, want %q: %#v", i, events[i].Type, want[i], events)
		}
	}
}

func validBooking(uid string, start, end time.Time) booking.Booking {
	return booking.Booking{
		UID:            uid,
		ManageToken:    "token_" + uid,
		OrganizerEmail: "host@example.com",
		Status:         booking.BookingStatusConfirmed,
		PaymentStatus:  booking.PaymentStatusNone,
		CustomerName:   "Ada Lovelace",
		CustomerEmail:  "ada@example.com",
		Start:          start,
		End:            end,
		CreatedAt:      time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC),
	}
}

func validEventConfig() booking.EventConfig {
	return booking.EventConfig{
		Slug:         "intro-call",
		Name:         "Intro Call",
		Timezone:     "Europe/Warsaw",
		Duration:     30 * time.Minute,
		SlotInterval: 30 * time.Minute,
		MinNotice:    24 * time.Hour,
		MaxFuture:    30 * 24 * time.Hour,
		Availability: []booking.AvailabilityRule{{Weekday: time.Monday, Start: "09:00", End: "10:00"}},
	}
}

func assertErrorContains(t *testing.T, err error, want string) {
	t.Helper()

	if err == nil {
		t.Fatalf("got nil error, want error containing %q", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q, want it to contain %q", err.Error(), want)
	}
}
