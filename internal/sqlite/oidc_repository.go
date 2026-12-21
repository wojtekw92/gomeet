package sqlite

import (
	"fmt"
	"time"

	"gomeet/internal/auth"
)

func (r BookingRepository) SaveOIDCFlow(f auth.OIDCFlow) error {
	if _, err := r.db.Exec(`DELETE FROM oidc_flows WHERE expires_at <= ?`, time.Now().Unix()); err != nil {
		return fmt.Errorf("expire OIDC flows: %w", err)
	}
	_, err := r.db.Exec(`INSERT INTO oidc_flows (state_hash,browser_hash,verifier,nonce,next,link_user_id,expires_at) VALUES (?,?,?,?,?,?,?)`, f.StateHash, f.BrowserHash, f.Verifier, f.Nonce, f.Next, f.LinkUserID, f.ExpiresAt.Unix())
	if err != nil {
		return fmt.Errorf("save OIDC flow: %w", err)
	}
	return nil
}

func (r BookingRepository) TakeOIDCFlow(stateHash, browserHash string, now time.Time) (auth.OIDCFlow, error) {
	var f auth.OIDCFlow
	err := r.db.QueryRow(`DELETE FROM oidc_flows WHERE state_hash=? AND browser_hash=? AND expires_at>? RETURNING verifier,nonce,next,link_user_id`, stateHash, browserHash, now.Unix()).Scan(&f.Verifier, &f.Nonce, &f.Next, &f.LinkUserID)
	if err != nil {
		return f, fmt.Errorf("consume OIDC flow: %w", err)
	}
	return f, nil
}

func (r BookingRepository) LinkOIDC(issuer, subject string, userID int64) error {
	// Repeating the same link is safe; neither side may replace an existing link.
	_, err := r.db.Exec(`INSERT INTO oidc_identities(issuer,subject,user_id)
 SELECT ?,?,id FROM users WHERE id=? AND is_active=1 AND password_hash<>''
 ON CONFLICT(issuer,subject) DO NOTHING`, issuer, subject, userID)
	if err != nil {
		return fmt.Errorf("link OIDC identity: %w", err)
	}
	return nil
}

func (r BookingRepository) LoadOIDCUser(issuer, subject string) (auth.CurrentUser, error) {
	var u auth.CurrentUser
	err := r.db.QueryRow(`SELECT u.id,u.uid,u.email,u.name,u.is_admin FROM oidc_identities i JOIN users u ON u.id=i.user_id
 WHERE i.issuer=? AND i.subject=? AND u.is_active=1 AND u.password_hash<>''`, issuer, subject).Scan(&u.ID, &u.UID, &u.Email, &u.Name, &u.IsAdmin)
	if err != nil {
		return u, fmt.Errorf("load OIDC user: %w", err)
	}
	return u, nil
}
