package brume

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/internal/optrace"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// OperationEvent contains only identifiers, status and timing. Resource is a
// registered route. Action is a declared key, never an arbitrary URL segment.
type OperationEvent struct {
	ID, Profile, Actor, Resource, Operation, Action, Target string
	Outcome, Transaction                                    string
	Status                                                  int
	Created                                                 time.Time
}

// OperationSink observes completed requests independently of the business transaction.
type OperationSink interface {
	RecordOperation(context.Context, OperationEvent) error
}

func (a *Admin) operationTrace(r *http.Request) *optrace.Trace {
	esc, _ := a.within(r.URL.EscapedPath())
	trace := func(rt *route, op string, scope ...string) *optrace.Trace {
		return &optrace.Trace{Operation: op, Resource: rt.uri, Transaction: "none", Scope: scope}
	}
	if rt := a.routeAt(esc); rt != nil {
		if rt.grid == nil {
			return nil
		}
		if r.Method == "POST" && rt.res != nil {
			return trace(rt, "create")
		}
		if r.Method == "GET" || r.Method == "HEAD" {
			return trace(rt, "read")
		}
		return nil
	}
	if rt, sub, id := a.gridRouteOf(esc); rt != nil && id == "" {
		e, ok := parseEndpoint(sub)
		if !ok {
			return nil
		}
		switch e.ep {
		case grid.EndpointQuickCreate:
			return trace(rt, "create")
		case grid.EndpointExport:
			q := r.URL.Query()
			keys := q["ids[]"]
			slices.Sort(keys)
			q["ids[]"] = slices.Compact(keys)
			return trace(rt, "export", q.Encode())
		case grid.EndpointCell:
			return trace(rt, "update", e.param)
		case grid.EndpointAction:
			return trace(rt, "action")
		case grid.EndpointReorder:
			if r.Method == "POST" {
				return trace(rt, "reorder")
			}
		}
		return nil
	}
	for _, m := range a.matchResource(esc) {
		if !slices.Contains(resourceMethods[m.action], r.Method) {
			continue
		}
		if m.action == resUpdate {
			return trace(m.rt, "update", m.id)
		}
		return trace(m.rt, "read", m.action, m.id)
	}
	rest, _ := a.within(r.URL.Path)
	a.mu.RLock()
	rt := a.pageAt(normalizeURI(rest))
	a.mu.RUnlock()
	if rt != nil && rt.param != "" && rt.uri != "" {
		return trace(rt, "read", "detail", rest)
	}
	return nil
}

func (a *Admin) reportOperation(r *http.Request, w *sessionWriter, t *optrace.Trace) {
	defer func() {
		if recover() != nil {
			a.logger.Error("brume: operation observer panicked")
		}
	}()
	e := OperationEvent{Profile: a.prefix, Resource: t.Resource, Operation: t.Operation, Action: t.Action, Target: t.Target, Outcome: "success", Transaction: t.Transaction, Status: w.status, Created: time.Now().UTC()}
	if a.profile != nil {
		e.Profile = a.profile.name
	}
	e.Actor = t.Actor
	if t.Failed || w.status < 200 || w.status >= 400 || w.status >= 300 && e.Actor == "" {
		e.Outcome = "failure"
	}
	if t.Cancelled {
		e.Outcome = "cancelled"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var id string
	if a.cfg.OperationID != nil {
		id = a.cfg.OperationID(r.Context())
	}
	if id == "" {
		id = rand.Text()
	}
	// Hash structured fields so the request identifier itself is never stored.
	key, _ := json.Marshal([]any{id, e.Profile, e.Actor, e.Resource, e.Operation, e.Action, e.Target, e.Outcome, e.Transaction, e.Status, t.Scope})
	digest := hmac.New(sha256.New, a.cfg.Secret)
	digest.Write(key)
	e.ID = fmt.Sprintf("%x", digest.Sum(nil))
	if err := a.cfg.Operations.RecordOperation(ctx, e); err != nil {
		a.logger.Error("brume: operation observer failed", "event", e.ID)
	}
}

// SQLOperations uses a shared table. Keep a single retention policy per database.
type SQLOperations struct {
	db        *sql.DB
	dialect   sqlsource.Dialect
	retention time.Duration
}

func NewSQLOperations(ctx context.Context, db *sql.DB, d sqlsource.Dialect, retention time.Duration) (*SQLOperations, error) {
	if db == nil || retention <= 0 || (d != sqlsource.SQLite && d != sqlsource.Postgres && d != sqlsource.MySQL) {
		return nil, errors.New("brume: operations require a database, supported dialect and positive retention")
	}
	_, err := db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS brume_operations (event_id CHAR(64) PRIMARY KEY, created_ns BIGINT NOT NULL, payload TEXT NOT NULL)")
	if err != nil {
		return nil, err
	}
	return &SQLOperations{db, d, retention}, nil
}

func (s *SQLOperations) RecordOperation(ctx context.Context, e OperationEvent) error {
	if len(e.ID) != 64 || e.Created.IsZero() {
		return errors.New("brume: operation needs a valid event ID and time")
	}
	if !e.Created.After(time.Now().Add(-s.retention)) {
		return nil
	}
	payload, err := json.Marshal(e)
	if err != nil {
		return err
	}
	q := "INSERT INTO brume_operations(event_id,created_ns,payload) VALUES(?,?,?)"
	if s.dialect == sqlsource.MySQL {
		q += " ON DUPLICATE KEY UPDATE event_id=event_id"
	} else {
		q += " ON CONFLICT(event_id) DO NOTHING"
	}
	_, err = s.db.ExecContext(ctx, s.dialect.Bind(q), e.ID, e.Created.UnixNano(), string(payload))
	return err
}

// Purge deletes expired events. Schedule this regularly in a maintenance job.
func (s *SQLOperations) Purge(ctx context.Context) (int64, error) {
	result, err := s.db.ExecContext(ctx, s.dialect.Bind("DELETE FROM brume_operations WHERE created_ns<=?"), time.Now().Add(-s.retention).UnixNano())
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// operationLogger keeps the subsystem, call site and error class, never
// callback text, raw request paths, stack traces or arbitrary attributes.
type operationLogger struct{ slog.Handler }

func (h operationLogger) Handle(ctx context.Context, r slog.Record) error {
	msg := r.Message
	if strings.HasPrefix(msg, "brume: grid action ") {
		msg = "brume: grid action"
	}
	clean := slog.NewRecord(r.Time, r.Level, msg, r.PC)
	r.Attrs(func(a slog.Attr) bool {
		switch a.Key {
		case "err":
			clean.AddAttrs(slog.String("error_type", fmt.Sprintf("%T", a.Value.Any())))
		case "event":
			clean.AddAttrs(a)
		}
		return true
	})
	return h.Handler.Handle(ctx, clean)
}
func (h operationLogger) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h operationLogger) WithGroup(string) slog.Handler      { return h }
