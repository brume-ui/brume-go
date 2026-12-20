package brume

import (
	"context"
	"net/http"
	"testing"

	"github.com/brume-ui/brume-go/auth"
)

type sessionRealmUser struct {
	testUser
	realm string
}

func (u sessionRealmUser) BrumeGuard() string { return u.realm }

func TestGuardSessionPinsAuthenticatedIdentity(t *testing.T) {
	staff := sessionRealmUser{admin, "staff"}
	for name, other := range map[string]auth.User{
		"different realm":   sessionRealmUser{admin, "partner"},
		"missing realm":     admin,
		"invalid realm":     sessionRealmUser{admin, ""},
		"different subject": sessionRealmUser{testUser{id: "2"}, "staff"},
	} {
		t.Run(name, func(t *testing.T) {
			var current auth.User = staff
			cfg := builtInConfig()
			cfg.Auth = funcAuth{
				attempt: func(context.Context, string, string) (auth.User, error) { return staff, nil },
				find:    func(context.Context, string) (auth.User, error) { return current, nil },
			}
			c := newClient(t, newTestAdmin(t, cfg))
			c.get("/admin/login", inertiaHdr)
			wantRedirect(t, c.login("admin", "secret"), http.StatusSeeOther, "/admin")
			if w := c.get("/admin", inertiaHdr); w.Code != http.StatusOK {
				t.Fatal(w.Code)
			}
			current = other
			if w := c.get("/admin", map[string]string{"Accept": "application/json"}); w.Code != http.StatusUnauthorized {
				t.Fatal(w.Code)
			}
		})
	}
}

func TestGuardSubjectSeparatesLegacyIDs(t *testing.T) {
	scoped := auth.Subject(sessionRealmUser{admin, "staff"})
	if scoped == "" || scoped == admin.ID() || auth.Subject(admin) != admin.ID() {
		t.Fatal(scoped)
	}
	if auth.Subject(testUser{id: scoped}) == scoped {
		t.Fatal("legacy ID aliases guard-qualified ID")
	}
}
