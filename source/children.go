package source

import "context"

// ChildStore reads and writes the rows a relation container owns: the children of one parent,
// a repeater's rows or a picker's links. A host that does not use SQL implements the two
// methods itself; sqlsource.HasMany, Pivot and Direct are the SQL implementations. A store that
// writes to a database must join the transaction its Transactor opened (for sqlsource,
// sqlsource.Tx(ctx)) so that a save is never half-written.
type ChildStore interface {
	// Children returns the parent's children, locked when the context carries a transaction,
	// ordered by the order column (when order is not empty), then by id.
	Children(ctx context.Context, parent, order string) ([]Child, error)
	// Save applies diff to the parent's children: Removed first, then Rows in order.
	Save(ctx context.Context, parent string, diff ChildDiff) error
}

// Child is one stored child. ID is the child's key, or the related id for a link row; Values is
// the stored row.
type Child struct {
	ID     string
	Values Record
}

// ChildDiff is what a save changes. Removed holds the ids of children to remove (delete, detach
// or unset, as the store decides); Rows are written in submitted order after the removals.
type ChildDiff struct {
	Removed []string
	Rows    []ChildWrite
}

// ChildWrite is one row to write. ID is empty only for a new repeater row. Exists reports that
// the row is already a child of the parent; an existing row carries only its changed columns.
type ChildWrite struct {
	ID     string
	Exists bool
	Values Record
}

// ChildIdentity is implemented by a ChildStore that knows the columns identifying its rows: the
// parent and related columns of a link table, a child's foreign key and key. A form refuses an
// order column or a row field that names one of them.
type ChildIdentity interface {
	IdentityColumns() []string
}

// ChildIDStore returns one key per submitted row, in input order. This lets
// nested HasMany rows write newly generated parent IDs in the same transaction.
// Keys must be nonempty and unique in the batch. Return the original ID for
// existing rows and for all picker selections, including newly attached ones.
type ChildIDStore interface {
	ChildStore
	SaveIDs(context.Context, string, ChildDiff) ([]string, error)
}
