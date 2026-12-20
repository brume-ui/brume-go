package dbtest

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	"github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

type operationResource struct{ src source.DataSource }

func (o operationResource) Source(*http.Request) source.DataSource { return o.src }
func (o operationResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Column("name", "Name")
	g.Exportable("catalog").Deletable()
	for _, key := range []string{"publish", "undo"} {
		g.BatchAction(key, key).Handle(func(ctx context.Context, c *grid.ActionCall) (*grid.Feedback, error) {
			for _, id := range c.Keys {
				if err := o.src.Update(ctx, id, source.Record{"name": key}); err != nil {
					return nil, err
				}
			}
			if key == "undo" {
				return nil, &grid.Rollback{}
			}
			return nil, nil
		})
	}
	return nil
}
func (o operationResource) Form(_ *http.Request, f *form.Form) error {
	f.Text("name", "Name").Required()
	f.Saved(func(ctx context.Context, rec source.Record) (*page.Feedback, error) {
		if rec["name"] == "sensitive-reject" {
			return nil, errors.New("sensitive-refusal")
		}
		return nil, nil
	})
	return nil
}

type operationUser struct {
	parityUser
	id string
}

func (u operationUser) ID() string { return u.id }

type testSink struct {
	sink   *brume.SQLOperations
	events []brume.OperationEvent
	err    error
}

func (s *testSink) RecordOperation(ctx context.Context, e brume.OperationEvent) error {
	s.events = append(s.events, e)
	if err := s.sink.RecordOperation(ctx, e); err != nil {
		s.err = err
	}
	return s.err
}

func TestOperationDrivers(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		ctx := context.Background()
		src := sqlsource.New(db, d, "items")
		run := rand.Text()
		prefix := "/ops" + run
		actor := "1"
		requestID := "sensitive-request-" + run
		var sinks []*testSink
		var logs bytes.Buffer
		defer func() {
			for _, s := range sinks {
				for _, e := range s.events {
					if _, err := db.Exec(d.Bind("DELETE FROM brume_operations WHERE event_id=?"), e.ID); err != nil {
						t.Error(err)
					}
				}
			}
		}()
		app := func(path string, records source.DataSource) profileBrowser {
			sqlSink, err := brume.NewSQLOperations(ctx, db, d, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			sink := &testSink{sink: sqlSink}
			sinks = append(sinks, sink)
			a, err := brume.New(brume.Config{
				Prefix: path, Logger: slog.New(slog.NewJSONHandler(&logs, nil)),
				Secret: []byte(strings.Repeat("k", 32)), LoginURL: "/signin",
				CurrentUser: func(*http.Request) (auth.User, bool) { return operationUser{id: actor}, true },
				Operations:  sink, OperationID: func(context.Context) string { return requestID },
			})
			if err != nil {
				t.Fatal(err)
			}
			a.Resource("/items", "Items", operationResource{records})
			jar, _ := cookiejar.New(nil)
			return profileBrowser{a, jar}
		}
		a, b := app(prefix, src), app(prefix, src)
		path := prefix + "/items"
		a.json(t, "GET", path, "", 200)
		b.json(t, "GET", path, "", 200)
		actor = "2"
		b.json(t, "GET", path, "", 200)
		actor = "1"
		app(prefix+"b", src).json(t, "GET", prefix+"b/items", "", 200)
		a.json(t, "POST", path, `{"values":{"name":"sensitive-a","password":"sensitive-password"}}`, 200)
		requestID += "2"
		a.json(t, "POST", path, `{"values":{"name":"sensitive-b"}}`, 200)
		a.json(t, "PUT", path+"/1", `{"values":{"name":"sensitive-reject"}}`, 500)
		assertName := func(id, name string) {
			t.Helper()
			r, err := src.Find(ctx, id)
			if err != nil || r["name"] != name {
				t.Fatalf("row %s: %v %v", id, r, err)
			}
		}
		assertName("1", "sensitive-a")
		a.json(t, "PUT", path+"/1", `{"values":{"name":"sensitive-updated"}}`, 200)
		assertName("1", "sensitive-updated")
		a.json(t, "GET", path+"/_brume/export?token=sensitive-query", "", 200)
		a.json(t, "POST", path+"/_brume/actions/undo", `{"target":"batch","ids":["1","2"]}`, 200)
		assertName("1", "sensitive-updated")
		assertName("2", "sensitive-b")
		a.json(t, "POST", path+"/_brume/actions/publish", `{"target":"batch","ids":["1","2"]}`, 200)
		assertName("1", "publish")
		assertName("2", "publish")
		a.json(t, "POST", path+"/_brume/actions/publish", `{"target":"batch","ids":["2","1"]}`, 200)
		a.json(t, "POST", path+"/_brume/actions/publish", `{"target":"batch","ids":["1"]}`, 200)
		a.json(t, "PUT", path+"/2", `{"values":{"name":"sensitive-2"}}`, 200)
		for _, sel := range []string{"1&ids[]=2", "2&ids[]=1", "1"} {
			a.json(t, "GET", path+"/_brume/export?export_scope=selected&ids[]="+sel, "", 200)
		}
		a.json(t, "POST", path+"/_brume/actions/delete", `{"target":"row","ids":["1"]}`, 200)
		if _, err := src.Find(ctx, "1"); !errors.Is(err, source.ErrNotFound) {
			t.Fatal("delete failed", err)
		}
		a.json(t, "PUT", path+"/2", `{"values":{}}`, 422)
		a.json(t, "POST", path+"/_brume/actions/sensitive-user-input", `{}`, 404)
		// Omit the Transactor interface to verify a rollback-shaped error doesn't
		// pretend to undo writes made by an arbitrary custom handler.
		plain := app(prefix, struct{ source.DataSource }{src})
		plain.json(t, "GET", path, "", 200)
		plain.json(t, "POST", path+"/_brume/actions/undo", `{"target":"batch","ids":["2"]}`, 200)
		assertName("2", "undo")
		if len(sinks[3].events) != 2 || sinks[3].events[1].Transaction != "none" || sinks[3].events[1].Outcome != "cancelled" {
			t.Fatal(sinks[3].events)
		}
		want := []string{"read success none", "create success committed", "create success committed", "update failure rolled_back", "update success committed", "export success none", "batch cancelled rolled_back", "batch success committed", "batch success committed", "batch success committed", "update success committed",
			"export success none", "export success none", "export success none",
			"delete success committed", "update failure rolled_back", "action failure none"}
		events := sinks[0].events
		if len(events) != len(want) {
			t.Fatalf("events %+v", events)
		}
		for i, e := range events {
			if e.Operation+" "+e.Outcome+" "+e.Transaction != want[i] || e.Actor != "1" || e.Resource != "/items" {
				t.Errorf("want %s got %+v", want[i], e)
			}
		}
		if events[7].ID != events[8].ID || events[7].ID == events[9].ID || events[4].ID == events[10].ID || events[11].ID != events[12].ID || events[11].ID == events[13].ID {
			t.Fatal("record or selection scope lost")
		}
		if events[6].Target != "batch" || events[6].Action != "undo" || events[6].Status != 200 || events[3].Status != 500 {
			t.Fatal("incorrect cancellation/failure metadata")
		}
		if len(sinks[1].events) != 2 || len(sinks[2].events) != 1 || events[0].ID != sinks[1].events[0].ID {
			t.Fatal("replica event not deduplicated")
		}
		if got := logs.String(); strings.Contains(got, "sensitive") || !strings.Contains(got, "save resource") || !strings.Contains(got, "error_type") || strings.Contains(got, "/items/1") {
			t.Errorf("diagnostics unsafe or missing: %s", got)
		}
		ids := map[string]bool{}
		for _, s := range sinks {
			if s.err != nil {
				t.Fatal(s.err)
			}
			for _, e := range s.events {
				ids[e.ID] = true
				var payload string
				if err := db.QueryRow(d.Bind("SELECT payload FROM brume_operations WHERE event_id=?"), e.ID).Scan(&payload); err != nil {
					t.Fatal(err)
				}
				var stored brume.OperationEvent
				if err := json.Unmarshal([]byte(payload), &stored); err != nil || stored.ID != e.ID || strings.Contains(payload, "sensitive") {
					t.Fatalf("unsafe event %s", payload)
				}
			}
		}
		if len(ids) != len(want)+2 {
			t.Fatalf("expected distinct actors, profiles, outcomes and operations: %d", len(ids))
		}
		// Concurrent delivery of a fresh event from two observers must be atomic.
		replay := events[0]
		replay.ID = fmt.Sprintf("%x", sha256.Sum256([]byte(rand.Text())))
		sinks[0].events = append(sinks[0].events, replay)
		delivered := make(chan error, 2)
		for _, s := range sinks[:2] {
			go func() { delivered <- s.sink.RecordOperation(ctx, replay) }()
		}
		for range 2 {
			if err := <-delivered; err != nil {
				t.Error(err)
			}
		}
		var count int
		if err := db.QueryRow(d.Bind("SELECT COUNT(*) FROM brume_operations WHERE event_id=?"), replay.ID).Scan(&count); err != nil || count != 1 {
			t.Fatal(count, err)
		}
		ids[replay.ID] = true
		if d == sqlsource.SQLite {
			if _, err := db.Exec("UPDATE brume_operations SET created_ns=0 WHERE event_id=?", events[0].ID); err != nil {
				t.Fatal(err)
			}
			if n, err := sinks[1].sink.Purge(ctx); err != nil || n != 1 {
				t.Fatal(n, err)
			}
			stale := events[0]
			stale.Created = time.Now().Add(-2 * time.Hour)
			if err := sinks[0].sink.RecordOperation(ctx, stale); err != nil {
				t.Fatal(err)
			}
			var n int
			if err := db.QueryRow("SELECT count(*) FROM brume_operations").Scan(&n); err != nil || n != len(ids)-1 {
				t.Fatal(n, err)
			}
		}
	})
}
