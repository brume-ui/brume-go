package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/brume-ui/brume-go/auth"
	"golang.org/x/crypto/bcrypt"
)

const schema = `CREATE TABLE IF NOT EXISTS users (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	username      TEXT NOT NULL UNIQUE,
	name          TEXT NOT NULL,
	password_hash TEXT NOT NULL,
	is_disabled   INTEGER NOT NULL DEFAULT 0
)`

// seedUsers are the demo accounts: admin can sign in, blocked is disabled.
var seedUsers = []struct {
	username, name, password string
	disabled                 bool
}{
	{"admin", "Administrator", "admin-password", false},
	{"blocked", "Blocked User", "blocked-password", true},
}

// migrate creates the users table and seeds the demo accounts once.
func migrate(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("create users: %w", err)
	}
	for _, u := range seedUsers {
		hash, err := bcrypt.GenerateFromPassword([]byte(u.password), bcrypt.DefaultCost)
		if err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx,
			`INSERT INTO users (username, name, password_hash, is_disabled) VALUES (?, ?, ?, ?)
			 ON CONFLICT (username) DO NOTHING`,
			u.username, u.name, string(hash), u.disabled); err != nil {
			return fmt.Errorf("seed %s: %w", u.username, err)
		}
	}
	return nil
}

// user is one row of users, as auth.User.
type user struct {
	id             int64
	username, name string
}

func (u *user) ID() string        { return strconv.FormatInt(u.id, 10) }
func (u *user) Name() string      { return u.name }
func (u *user) Login() string     { return u.username }
func (u *user) AvatarURL() string { return "" }

// errDisabled refuses a disabled account. It wraps auth.ErrInvalidCredentials,
// so Brume counts it as a refusal (shown as the wrong-password text, counted by
// the throttle) and logs the detail at Info.
var errDisabled = fmt.Errorf("%w: account disabled", auth.ErrInvalidCredentials)

// dummyHash is compared against for unknown logins, so a missing account
// takes about as long as a wrong password.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("brume-demo-dummy-password"), bcrypt.DefaultCost)

// users is the demo's auth.Authenticator backed by SQLite.
type users struct{ db *sql.DB }

func (s users) Attempt(ctx context.Context, login, password string) (auth.User, error) {
	var (
		u        user
		hash     string
		disabled bool
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT id, username, name, password_hash, is_disabled FROM users WHERE username = ?`, login).
		Scan(&u.id, &u.username, &u.name, &hash, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(password))
		return nil, auth.ErrInvalidCredentials
	}
	if err != nil {
		return nil, err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return nil, auth.ErrInvalidCredentials
	}
	if disabled {
		return nil, errDisabled
	}
	return &u, nil
}

func (s users) Find(ctx context.Context, id string) (auth.User, error) {
	var u user
	err := s.db.QueryRowContext(ctx,
		`SELECT id, username, name FROM users WHERE id = ? AND is_disabled = 0`, id).
		Scan(&u.id, &u.username, &u.name)
	if errors.Is(err, sql.ErrNoRows) {
		// Deleted or disabled since sign-in: the request is a guest.
		return nil, auth.ErrUserNotFound
	}
	if err != nil {
		// Any other error is a failure: Brume logs it and answers the 500 page.
		return nil, err
	}
	return &u, nil
}

// authorizer allows everything except demo.secret, which only admin may use.
type authorizer struct{}

func (authorizer) Can(_ context.Context, u auth.User, key, _ string) bool {
	if key == "demo.secret" {
		return u.Login() == "admin"
	}
	return true
}
