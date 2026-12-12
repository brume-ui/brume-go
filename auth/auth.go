// Package auth defines how Brume finds and checks the signed-in admin. It
// holds interfaces only; the host application (or the built-in login)
// supplies the implementations.
package auth

import (
	"context"
	"errors"
)

// User is the signed-in admin as the UI sees it.
type User interface {
	ID() string
	Name() string
	// Login is the identifier the admin signs in with (shared as "username").
	Login() string
	// AvatarURL is the avatar image URL, or "" for none.
	AvatarURL() string
}

// Authenticator backs Brume's built-in login.
type Authenticator interface {
	// Attempt returns the user for login and password.
	//
	// A refusal (unknown login, wrong password, or an account that may not
	// sign in) returns an error wrapping ErrInvalidCredentials, e.g.
	// fmt.Errorf("%w: account disabled", auth.ErrInvalidCredentials). Brume
	// shows every refusal as the same "wrong username or password" text and
	// counts it towards the login throttle. A nil user with a nil error is a
	// refusal too.
	//
	// Any other error (the database is down, say) is a failure, not a
	// refusal: Brume logs it, answers the 500 page and does not count it.
	//
	// To keep sign-in timing from revealing which logins exist, run a dummy
	// password hash (e.g. bcrypt against a fixed hash) when the login is
	// unknown, so both paths take about as long. Brume adds no padding.
	// Logins over 255 bytes or passwords over 1024 bytes never reach Attempt.
	Attempt(ctx context.Context, login, password string) (User, error)
	// Find returns the user with id, signed in by an earlier Attempt. An error
	// wrapping ErrUserNotFound, or a nil user with a nil error, makes the
	// request a guest (an account deleted or disabled since). Any other error
	// is logged and answered with the 500 page.
	Find(ctx context.Context, id string) (User, error)
}

// ErrInvalidCredentials is the error Attempt wraps to refuse a sign-in: a
// wrong login or password, or an account that may not sign in.
var ErrInvalidCredentials = errors.New("brume: invalid credentials")

// ErrUserNotFound is the error Find wraps when id names no user who may use
// the admin.
var ErrUserNotFound = errors.New("brume: user not found")

// Authorizer decides whether u may perform ability (e.g. "view") on the
// permission key (e.g. "users").
type Authorizer interface {
	Can(ctx context.Context, u User, key, ability string) bool
}

type allowAll struct{}

func (allowAll) Can(context.Context, User, string, string) bool { return true }

// AllowAll is an Authorizer that allows everything. Brume uses it when no
// Authorizer is configured.
var AllowAll Authorizer = allowAll{}

type userKey struct{}

// WithUser returns a copy of ctx carrying u.
func WithUser(ctx context.Context, u User) context.Context {
	return context.WithValue(ctx, userKey{}, u)
}

// UserFrom returns the signed-in user Brume put on the request context.
func UserFrom(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(userKey{}).(User)
	return u, ok && u != nil
}
