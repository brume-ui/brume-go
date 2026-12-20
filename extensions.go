package brume

import (
	"context"
	"database/sql"
	"errors"
	"regexp"

	"github.com/brume-ui/brume-go/source/sqlsource"
)

// ExtensionState zero means uninstalled. Revisions are sequential migration numbers.
type ExtensionState struct {
	Revision int
	Enabled  bool
}
type Migration func(context.Context, *sql.Tx) error
type Extension struct {
	Name     string
	Up, Down []Migration
	Pages    []ExtensionPage
}

var extensionName = regexp.MustCompile("^[a-z][a-z0-9_]{0,62}$")

// ManagementExtensions is optional for stores supporting SQL migrations.
type ManagementExtensions interface {
	ExtensionState(context.Context, string) (ExtensionState, error)
	ChangeExtension(context.Context, Extension, ExtensionState) error
}

var errNoExtensions = errors.New("management store does not support extension migrations")

func (m *Management) ExtensionState(ctx context.Context, name string) (ExtensionState, error) {
	s, ok := m.store.(ManagementExtensions)
	if !ok {
		return ExtensionState{}, errNoExtensions
	}
	return s.ExtensionState(ctx, name)
}
func (m *Management) ChangeExtension(ctx context.Context, e Extension, want ExtensionState) error {
	s, ok := m.store.(ManagementExtensions)
	if !ok {
		return errNoExtensions
	}
	return s.ChangeExtension(ctx, e, want)
}

func (m *SQLManagementStore) ExtensionState(ctx context.Context, name string) (ExtensionState, error) {
	var s ExtensionState
	err := m.db.QueryRowContext(ctx, m.dialect.Bind("SELECT revision,enabled FROM brume_extensions WHERE name=?"), name).Scan(&s.Revision, &s.Enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	return s, err
}

// ChangeExtension runs trusted, transactional migrations. On MySQL use DML
// only: schema changes can implicitly commit. The host owns admin authorization.
func (m *SQLManagementStore) ChangeExtension(ctx context.Context, e Extension, want ExtensionState) error {
	if err := e.validate(); err != nil {
		return err
	}
	if want.Revision < 0 || want.Revision > len(e.Up) || want.Enabled && want.Revision == 0 {
		return errors.New("invalid extension target")
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	bind := m.dialect.Bind
	query := "SELECT revision FROM brume_extensions WHERE name=?"
	if m.dialect != sqlsource.SQLite {
		query += " FOR UPDATE"
	}
	var current int
	err = tx.QueryRowContext(ctx, bind(query), e.Name).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.ExecContext(ctx, bind("INSERT INTO brume_extensions(name,revision,enabled) VALUES(?,0,0)"), e.Name)
	}
	if err != nil {
		return err
	}
	if current < 0 || current > len(e.Up) {
		return errors.New("installed revision outside manifest")
	}
	previous := current
	for current != want.Revision {
		var step Migration
		if current < want.Revision {
			step = e.Up[current]
			current++
		} else {
			current--
			step = e.Down[current]
		}
		if err = step(ctx, tx); err != nil {
			return err
		}
	}
	if err := m.syncExtensionPages(ctx, tx, e, previous, want.Revision); err != nil {
		return err
	}
	if want.Revision == 0 {
		if _, err = tx.ExecContext(ctx, bind("DELETE FROM brume_extensions WHERE name=?"), e.Name); err != nil {
			return err
		}
		return tx.Commit()
	}
	enabled := 0
	if want.Enabled {
		enabled = 1
	}
	if _, err = tx.ExecContext(ctx, bind("UPDATE brume_extensions SET revision=?,enabled=? WHERE name=?"), current, enabled, e.Name); err != nil {
		return err
	}
	return tx.Commit()
}
