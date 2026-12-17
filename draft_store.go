package brume

import (
	"context"
	"database/sql"
	"errors"
	"github.com/brume-ui/brume-go/source/sqlsource"
	"time"
)

// DraftStore stores private, untrusted form values. Keys are scoped SHA-256 digests.
// Read returns nil, nil for a missing entry. Put must replace the entry atomically.
type DraftStore interface {
	Read(context.Context, string) ([]byte, error)
	Put(context.Context, string, []byte, time.Time) error
	Delete(context.Context, string) error
	Prune(context.Context, time.Time) error
}

// SQLDraftStore supports a shared database across multiple instances of one application.
// Run Migrate once before serving requests. Use shared upload storage on all instances.
type SQLDraftStore struct {
	DB      *sql.DB
	Dialect sqlsource.Dialect
}

func (s SQLDraftStore) Migrate(ctx context.Context) error {
	column := "TEXT"
	if s.Dialect == sqlsource.MySQL {
		column = "MEDIUMTEXT"
	}
	_, err := s.DB.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS brume_form_drafts (draft_key VARCHAR(64) PRIMARY KEY, body "+column+" NOT NULL, expires_at BIGINT NOT NULL)")
	return err
}
func (s SQLDraftStore) arg() string {
	if s.Dialect == sqlsource.Postgres {
		return "$1"
	}
	return "?"
}
func (s SQLDraftStore) Read(ctx context.Context, key string) ([]byte, error) {
	var data []byte
	err := s.DB.QueryRowContext(ctx, "SELECT body FROM brume_form_drafts WHERE draft_key="+s.arg(), key).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return data, err
}
func (s SQLDraftStore) Put(ctx context.Context, key string, data []byte, expires time.Time) error {
	args := "(?,?,?)"
	if s.Dialect == sqlsource.Postgres {
		args = "($1,$2,$3)"
	}
	clause := " ON CONFLICT (draft_key) DO UPDATE SET body=excluded.body, expires_at=excluded.expires_at"
	if s.Dialect == sqlsource.MySQL {
		clause = " ON DUPLICATE KEY UPDATE body=VALUES(body), expires_at=VALUES(expires_at)"
	}
	_, err := s.DB.ExecContext(ctx, "INSERT INTO brume_form_drafts (draft_key,body,expires_at) VALUES "+args+clause, key, string(data), expires.Unix())
	return err
}
func (s SQLDraftStore) Delete(ctx context.Context, key string) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM brume_form_drafts WHERE draft_key="+s.arg(), key)
	return err
}
func (s SQLDraftStore) Prune(ctx context.Context, now time.Time) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM brume_form_drafts WHERE expires_at<="+s.arg(), now.Unix())
	return err
}
