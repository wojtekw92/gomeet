package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type CurrentUser struct {
	ID           int64
	UID          string
	Email        string
	Name         string
	IsAdmin      bool
	PasswordHash string
}

// OIDCFlow is a short-lived sign-in attempt. A nonzero LinkUserID means
// the user proved their local password before redirecting to the provider.
type OIDCFlow struct {
	StateHash, BrowserHash string
	Verifier, Nonce, Next  string
	LinkUserID             int64
	ExpiresAt              time.Time
}

type ManagedUser struct {
	UID         string
	Email       string
	Name        string
	IsAdmin     bool
	HasPassword bool
}

type ManagedPage struct {
	Slug    string
	Name    string
	Members []PageMember
}

type PageMember struct {
	UserUID string
	Email   string
	Name    string
	Role    string
}

type contextKey struct{}

func HashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return string(hash), nil
}

func CheckPassword(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

func NewSessionToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate session token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func HashSessionToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func WithCurrentUser(ctx context.Context, user CurrentUser) context.Context {
	return context.WithValue(ctx, contextKey{}, user)
}

func CurrentUserFromContext(ctx context.Context) (CurrentUser, bool) {
	user, ok := ctx.Value(contextKey{}).(CurrentUser)
	return user, ok
}
