package source

import "context"

// Transactor is implemented by a DataSource that can run several of its calls in one
// transaction. InTx runs fn with a context that carries the transaction: every call the source
// receives with that context (Query, Find, Create, Update, Delete) joins it, and a Find locks
// the row where the database can. fn returning an error, or panicking, rolls the transaction
// back (the panic continues); returning nil commits. A nested InTx on the same source joins the
// outer transaction; there are no savepoints.
//
// A source that does not implement it is used without a transaction.
type Transactor interface {
	InTx(ctx context.Context, fn func(ctx context.Context) error) error
}
