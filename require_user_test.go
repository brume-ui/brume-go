package brume

import (
	"github.com/brume-ui/brume-go/auth"
	"net/http"
	"testing"
)

func TestRequireUser(t *testing.T) {
	for _, tc := range []struct {
		user   auth.User
		method string
		status int
	}{{admin, "GET", 204}, {nil, "GET", 401}, {admin, "POST", 405}} {
		a := newTestAdmin(t, testConfig(tc.user))
		h := a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := auth.UserFrom(r.Context()); !ok {
				t.Fatal("no user")
			}
			w.WriteHeader(204)
		}))
		if w := do(h, tc.method, "/api", nil); w.Code != tc.status {
			t.Fatal(w.Code)
		}
	}
}
