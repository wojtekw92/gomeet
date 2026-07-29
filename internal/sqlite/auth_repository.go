package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"gomeet/internal/auth"
)

func (r BookingRepository) BootstrapAdmin(email, name, passwordHash string) (auth.CurrentUser, error) {
	if strings.TrimSpace(email) == "" || strings.TrimSpace(name) == "" || strings.TrimSpace(passwordHash) == "" {
		return auth.CurrentUser{}, fmt.Errorf("email, name, and password hash are required")
	}

	ctx := context.Background()
	conn, err := r.db.Conn(ctx)
	if err != nil {
		return auth.CurrentUser{}, fmt.Errorf("open bootstrap admin connection: %w", err)
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return auth.CurrentUser{}, fmt.Errorf("begin bootstrap admin transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			conn.ExecContext(ctx, `ROLLBACK`)
		}
	}()

	var count int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE is_admin = 1 AND is_active = 1 AND password_hash <> ''`).Scan(&count); err != nil {
		return auth.CurrentUser{}, fmt.Errorf("count bootstrap admins: %w", err)
	}
	if count > 0 {
		return auth.CurrentUser{}, fmt.Errorf("admin already exists")
	}
	now := formatTime(time.Now().UTC())
	uid := strings.ToLower(strings.TrimSpace(email))
	result, err := conn.ExecContext(ctx, `INSERT INTO users (uid, email, name, password_hash, is_admin, created_at, updated_at) VALUES (?, ?, ?, ?, 1, ?, ?)`, uid, strings.TrimSpace(email), strings.TrimSpace(name), passwordHash, now, now)
	if err != nil {
		return auth.CurrentUser{}, fmt.Errorf("bootstrap admin: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return auth.CurrentUser{}, fmt.Errorf("load bootstrap admin id: %w", err)
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return auth.CurrentUser{}, fmt.Errorf("commit bootstrap admin transaction: %w", err)
	}
	committed = true
	return auth.CurrentUser{ID: id, UID: uid, Email: strings.TrimSpace(email), Name: strings.TrimSpace(name), IsAdmin: true, PasswordHash: passwordHash}, nil
}

func (r BookingRepository) AdminCount() (int, error) {
	var count int
	if err := r.db.QueryRow(`SELECT COUNT(*) FROM users WHERE is_admin = 1 AND is_active = 1 AND password_hash <> ''`).Scan(&count); err != nil {
		return 0, fmt.Errorf("count admins: %w", err)
	}
	return count, nil
}

func (r BookingRepository) LoadLoginUserByEmail(email string) (auth.CurrentUser, error) {
	var user auth.CurrentUser
	var isAdmin int
	err := r.db.QueryRow(`SELECT id, uid, email, name, password_hash, is_admin FROM users WHERE lower(email) = lower(?) AND is_active = 1 AND password_hash <> ''`, strings.TrimSpace(email)).Scan(&user.ID, &user.UID, &user.Email, &user.Name, &user.PasswordHash, &isAdmin)
	if err != nil {
		return auth.CurrentUser{}, fmt.Errorf("load login user: %w", err)
	}
	user.IsAdmin = isAdmin == 1
	return user, nil
}

func (r BookingRepository) ResetPassword(email, passwordHash string) error {
	email = strings.TrimSpace(email)
	passwordHash = strings.TrimSpace(passwordHash)
	if email == "" || passwordHash == "" {
		return fmt.Errorf("email and password hash are required")
	}

	tx, err := r.db.Begin()
	if err != nil {
		return fmt.Errorf("begin password reset: %w", err)
	}
	defer tx.Rollback()

	result, err := tx.Exec(`UPDATE users SET password_hash = ?, updated_at = ? WHERE lower(email) = lower(?) AND is_active = 1`, passwordHash, formatTime(time.Now().UTC()), email)
	if err != nil {
		return fmt.Errorf("update password: %w", err)
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("check password update: %w", err)
	}
	if updated == 0 {
		return fmt.Errorf("user not found")
	}
	if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id IN (SELECT id FROM users WHERE lower(email) = lower(?))`, email); err != nil {
		return fmt.Errorf("delete user sessions: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit password reset: %w", err)
	}
	return nil
}

func (r BookingRepository) LoadUserEmailByUID(uid string) (string, error) {
	var email string
	if err := r.db.QueryRow(`SELECT email FROM users WHERE uid = ?`, strings.TrimSpace(uid)).Scan(&email); err != nil {
		return "", fmt.Errorf("load user email: %w", err)
	}
	return strings.TrimSpace(email), nil
}

func (r BookingRepository) CreateLoginUser(email, name, passwordHash string, isAdmin bool) (auth.ManagedUser, error) {
	email = strings.TrimSpace(email)
	name = strings.TrimSpace(name)
	passwordHash = strings.TrimSpace(passwordHash)
	if email == "" || name == "" || passwordHash == "" {
		return auth.ManagedUser{}, fmt.Errorf("email, name, and password hash are required")
	}
	uid := strings.ToLower(email)
	now := formatTime(time.Now().UTC())
	var reactivatedUID string
	err := r.db.QueryRow(
		`UPDATE users SET name = ?, password_hash = ?, is_admin = ?, is_active = 1, updated_at = ?
		WHERE lower(email) = lower(?) AND is_active = 0
		RETURNING uid`,
		name,
		passwordHash,
		boolInt(isAdmin),
		now,
		email,
	).Scan(&reactivatedUID)
	if err == nil {
		return auth.ManagedUser{UID: reactivatedUID, Email: email, Name: name, IsAdmin: isAdmin, HasPassword: true}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return auth.ManagedUser{}, fmt.Errorf("reactivate user: %w", err)
	}
	_, err = r.db.Exec(
		`INSERT INTO users (uid, email, name, password_hash, is_admin, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		uid,
		email,
		name,
		passwordHash,
		boolInt(isAdmin),
		now,
		now,
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed: users.uid") || strings.Contains(err.Error(), "UNIQUE constraint failed: users.email") {
			return auth.ManagedUser{}, fmt.Errorf("a user with this email already exists")
		}
		return auth.ManagedUser{}, fmt.Errorf("create user: %w", err)
	}
	return auth.ManagedUser{UID: uid, Email: email, Name: name, IsAdmin: isAdmin, HasPassword: true}, nil
}

func (r BookingRepository) ListUsers() ([]auth.ManagedUser, error) {
	rows, err := r.db.Query(`SELECT uid, email, name, is_admin, password_hash <> '' FROM users WHERE is_active = 1 ORDER BY email`)
	if err != nil {
		return nil, fmt.Errorf("query users: %w", err)
	}
	defer rows.Close()

	users := make([]auth.ManagedUser, 0)
	for rows.Next() {
		var user auth.ManagedUser
		var isAdmin, hasPassword int
		if err := rows.Scan(&user.UID, &user.Email, &user.Name, &isAdmin, &hasPassword); err != nil {
			return nil, fmt.Errorf("scan user: %w", err)
		}
		user.IsAdmin = isAdmin != 0
		user.HasPassword = hasPassword != 0
		users = append(users, user)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate users: %w", err)
	}
	return users, nil
}

func (r BookingRepository) EnableLoginUser(userUID, passwordHash string) error {
	userUID = strings.TrimSpace(userUID)
	passwordHash = strings.TrimSpace(passwordHash)
	if userUID == "" || passwordHash == "" {
		return fmt.Errorf("user and password hash are required")
	}
	if strings.EqualFold(userUID, "system") {
		return fmt.Errorf("system user login cannot be enabled")
	}

	var active, hasPassword int
	if err := r.db.QueryRow(`SELECT is_active, password_hash <> '' FROM users WHERE uid = ?`, userUID).Scan(&active, &hasPassword); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("user not found")
		}
		return fmt.Errorf("load user login state: %w", err)
	}
	if active == 0 {
		return fmt.Errorf("user not found")
	}
	if hasPassword != 0 {
		return fmt.Errorf("login is already enabled")
	}
	if _, err := r.db.Exec(`UPDATE users SET password_hash = ?, updated_at = ? WHERE uid = ?`, passwordHash, formatTime(time.Now().UTC()), userUID); err != nil {
		return fmt.Errorf("enable user login: %w", err)
	}
	return nil
}

func (r BookingRepository) SetUserAdmin(userUID string, isAdmin bool) error {
	userUID = strings.TrimSpace(userUID)
	if userUID == "" {
		return fmt.Errorf("user is required")
	}

	tx, err := r.db.Begin()
	if err != nil {
		return fmt.Errorf("begin global access update: %w", err)
	}
	defer tx.Rollback()

	var currentAdmin, active, hasPassword int
	if err := tx.QueryRow(`SELECT is_admin, is_active, password_hash <> '' FROM users WHERE uid = ?`, userUID).Scan(&currentAdmin, &active, &hasPassword); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("user not found")
		}
		return fmt.Errorf("load user global access: %w", err)
	}
	if active == 0 || hasPassword == 0 {
		return fmt.Errorf("user not found")
	}
	if currentAdmin == boolInt(isAdmin) {
		return nil
	}
	if currentAdmin == 1 && !isAdmin {
		if err := protectLastGlobalAdministrator(tx); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE users SET is_admin = ?, updated_at = ? WHERE uid = ?`, boolInt(isAdmin), formatTime(time.Now().UTC()), userUID); err != nil {
		return fmt.Errorf("update global access: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit global access update: %w", err)
	}
	return nil
}

func (r BookingRepository) DeactivateLoginUser(userUID string) error {
	userUID = strings.TrimSpace(userUID)
	if userUID == "" {
		return fmt.Errorf("user is required")
	}

	tx, err := r.db.Begin()
	if err != nil {
		return fmt.Errorf("begin user removal: %w", err)
	}
	defer tx.Rollback()

	var userID int64
	var isAdmin, active, hasPassword int
	if err := tx.QueryRow(`SELECT id, is_admin, is_active, password_hash <> '' FROM users WHERE uid = ?`, userUID).Scan(&userID, &isAdmin, &active, &hasPassword); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("user not found")
		}
		return fmt.Errorf("load user for removal: %w", err)
	}
	if active == 0 {
		return fmt.Errorf("user not found")
	}
	if strings.EqualFold(userUID, "system") {
		return fmt.Errorf("system user cannot be removed")
	}
	var dependentRecords int
	if err := tx.QueryRow(`
		SELECT EXISTS(
			SELECT 1 FROM event_types WHERE host_user_id = ?
			UNION ALL SELECT 1 FROM bookings WHERE host_user_id = ?
			UNION ALL SELECT 1 FROM calendar_sources WHERE host_user_id = ?
		)`, userID, userID, userID).Scan(&dependentRecords); err != nil {
		return fmt.Errorf("check user-owned records: %w", err)
	}
	if dependentRecords != 0 {
		return fmt.Errorf("cannot remove a user who owns events, bookings, or calendar sources")
	}
	if isAdmin == 1 {
		if err := protectLastGlobalAdministrator(tx); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM page_members WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("remove user workspace access: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("remove user sessions: %w", err)
	}
	if _, err := tx.Exec(`UPDATE users SET is_active = 0, is_admin = 0, updated_at = ? WHERE id = ?`, formatTime(time.Now().UTC()), userID); err != nil {
		return fmt.Errorf("deactivate user: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit user removal: %w", err)
	}
	return nil
}

func protectLastGlobalAdministrator(tx *sql.Tx) error {
	var count int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM users WHERE is_admin = 1 AND is_active = 1 AND password_hash <> ''`).Scan(&count); err != nil {
		return fmt.Errorf("count global administrators: %w", err)
	}
	if count <= 1 {
		return fmt.Errorf("cannot remove the last global administrator")
	}
	return nil
}

func (r BookingRepository) SavePage(slug, name string) error {
	slug = strings.TrimSpace(slug)
	name = strings.TrimSpace(name)
	if slug == "" || name == "" {
		return fmt.Errorf("page slug and name are required")
	}
	_, err := r.db.Exec(`INSERT INTO pages (slug, name) VALUES (?, ?) ON CONFLICT(slug) DO UPDATE SET name = excluded.name`, slug, name)
	if err != nil {
		return fmt.Errorf("save page: %w", err)
	}
	return nil
}

func (r BookingRepository) AddPageMember(pageSlug, userUID, role string) error {
	pageSlug = strings.TrimSpace(pageSlug)
	userUID = strings.TrimSpace(userUID)
	role = strings.TrimSpace(role)
	if pageSlug == "" || userUID == "" {
		return fmt.Errorf("workspace and user are required")
	}
	if !validPageRole(role) {
		return fmt.Errorf("role must be owner, admin, or member")
	}
	pageID, err := pageIDBySlug(r.db, pageSlug)
	if err != nil {
		return err
	}
	userID, err := userIDByUID(r.db, userUID)
	if err != nil {
		return err
	}
	_, err = r.db.Exec(
		`INSERT INTO page_members (page_id, user_id, role) VALUES (?, ?, ?)
		ON CONFLICT(page_id, user_id) DO UPDATE SET role = excluded.role`,
		pageID,
		userID,
		role,
	)
	if err != nil {
		return fmt.Errorf("add page member: %w", err)
	}
	return nil
}

func (r BookingRepository) RemovePageMember(pageSlug, userUID string) error {
	pageID, err := pageIDBySlug(r.db, strings.TrimSpace(pageSlug))
	if err != nil {
		return err
	}
	userID, err := userIDByUID(r.db, strings.TrimSpace(userUID))
	if err != nil {
		return err
	}
	if _, err := r.db.Exec(`DELETE FROM page_members WHERE page_id = ? AND user_id = ?`, pageID, userID); err != nil {
		return fmt.Errorf("remove page member: %w", err)
	}
	return nil
}

func (r BookingRepository) ListPagesWithMembers() ([]auth.ManagedPage, error) {
	pageRows, err := r.db.Query(`SELECT slug, name FROM pages ORDER BY slug`)
	if err != nil {
		return nil, fmt.Errorf("query pages: %w", err)
	}
	defer pageRows.Close()

	pages := make([]auth.ManagedPage, 0)
	for pageRows.Next() {
		var page auth.ManagedPage
		if err := pageRows.Scan(&page.Slug, &page.Name); err != nil {
			return nil, fmt.Errorf("scan page: %w", err)
		}
		members, err := r.pageMembers(page.Slug)
		if err != nil {
			return nil, err
		}
		page.Members = members
		pages = append(pages, page)
	}
	if err := pageRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate pages: %w", err)
	}
	return pages, nil
}

func (r BookingRepository) pageMembers(pageSlug string) ([]auth.PageMember, error) {
	rows, err := r.db.Query(`
		SELECT users.uid, users.email, users.name, page_members.role
		FROM page_members
		JOIN pages ON pages.id = page_members.page_id
		JOIN users ON users.id = page_members.user_id
		WHERE pages.slug = ?
		ORDER BY users.email`, pageSlug)
	if err != nil {
		return nil, fmt.Errorf("query page members: %w", err)
	}
	defer rows.Close()

	members := make([]auth.PageMember, 0)
	for rows.Next() {
		var member auth.PageMember
		if err := rows.Scan(&member.UserUID, &member.Email, &member.Name, &member.Role); err != nil {
			return nil, fmt.Errorf("scan page member: %w", err)
		}
		members = append(members, member)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate page members: %w", err)
	}
	return members, nil
}

func (r BookingRepository) CreateSession(tokenHash string, userID int64, expiresAt time.Time) error {
	now := time.Now().UTC()
	_, err := r.db.Exec(`INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)`, tokenHash, userID, formatTime(now), formatTime(expiresAt.UTC()))
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

func (r BookingRepository) LoadSession(tokenHash string, now time.Time) (auth.CurrentUser, error) {
	var user auth.CurrentUser
	var isAdmin int
	err := r.db.QueryRow(`
		SELECT users.id, users.uid, users.email, users.name, users.is_admin
		FROM sessions
		JOIN users ON users.id = sessions.user_id
		WHERE sessions.token_hash = ? AND sessions.expires_at > ? AND users.is_active = 1
	`, tokenHash, formatTime(now.UTC())).Scan(&user.ID, &user.UID, &user.Email, &user.Name, &isAdmin)
	if err != nil {
		return auth.CurrentUser{}, fmt.Errorf("load session: %w", err)
	}
	user.IsAdmin = isAdmin == 1
	return user, nil
}

func (r BookingRepository) DeleteSession(tokenHash string) error {
	if _, err := r.db.Exec(`DELETE FROM sessions WHERE token_hash = ?`, tokenHash); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

func (r BookingRepository) UserCanAccessPage(userID int64, pageSlug string) (bool, error) {
	var allowed int
	err := r.db.QueryRow(`
		SELECT EXISTS(
			SELECT 1 FROM page_members
			JOIN pages ON pages.id = page_members.page_id
			WHERE page_members.user_id = ? AND pages.slug = ? AND page_members.role IN ('owner', 'admin', 'member')
		)
	`, userID, pageSlug).Scan(&allowed)
	if err != nil {
		return false, fmt.Errorf("check page access: %w", err)
	}
	return allowed == 1, nil
}

func (r BookingRepository) FirstAccessiblePageSlug(userID int64) (string, error) {
	var pageSlug string
	err := r.db.QueryRow(`
		SELECT pages.slug
		FROM page_members
		JOIN pages ON pages.id = page_members.page_id
		WHERE page_members.user_id = ? AND page_members.role IN ('owner', 'admin', 'member')
		ORDER BY pages.slug
		LIMIT 1
	`, userID).Scan(&pageSlug)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("load first accessible page: %w", err)
	}
	return pageSlug, nil
}

func validPageRole(role string) bool {
	switch role {
	case "owner", "admin", "member":
		return true
	default:
		return false
	}
}

func pageIDBySlug(db sqlRunner, slug string) (int64, error) {
	var id int64
	if err := db.QueryRow(`SELECT id FROM pages WHERE slug = ?`, slug).Scan(&id); err != nil {
		return 0, fmt.Errorf("load page: %w", err)
	}
	return id, nil
}

func userIDByUID(db sqlRunner, uid string) (int64, error) {
	var id int64
	if err := db.QueryRow(`SELECT id FROM users WHERE uid = ?`, uid).Scan(&id); err != nil {
		return 0, fmt.Errorf("load user: %w", err)
	}
	return id, nil
}
