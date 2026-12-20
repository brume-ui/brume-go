package auth

import (
	"regexp"
	"strings"
)

// GuardedUser identifies a realm established by the host's authentication
// mechanism. Never derive BrumeGuard from unverified request parameters.
type GuardedUser interface {
	User
	BrumeGuard() string
}

const DefaultGuard = "default"

var validGuard = regexp.MustCompile("^[a-z][a-z0-9_-]{0,47}$")

func ValidGuard(name string) bool { return validGuard.MatchString(name) }

// Guard returns "" for a guest or a malformed identity.
func Guard(u User) string {
	if u == nil || u.ID() == "" {
		return ""
	}
	if g, ok := u.(GuardedUser); ok {
		name := g.BrumeGuard()
		if !ValidGuard(name) {
			return ""
		}
		return name
	}
	return DefaultGuard
}

// Subject scopes user-owned state while retaining ordinary legacy user IDs.
// Host authorization callbacks continue to receive the original User.
func Subject(u User) string {
	g := Guard(u)
	if g == "" {
		return ""
	}
	id := u.ID()
	if g == DefaultGuard && !strings.HasPrefix(id, "@brume:") {
		return id
	}
	return "@brume:" + g + ":" + id
}
