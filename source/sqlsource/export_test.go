package sqlsource

import "github.com/brume-ui/brume-go/source"

// Build is the row query for q.
func (s *Source) Build(q source.Query) (string, []any) { return s.build(q) }

// BuildIn is the row query for q as run inside (inTx) or outside a transaction.
func (s *Source) BuildIn(q source.Query, inTx bool) (string, []any) { return s.buildIn(q, inTx) }

// BuildCount is the total query for q.
func (s *Source) BuildCount(q source.Query) (string, []any) { return s.buildCount(q) }

// BuildFind is the query Find runs for key.
func (s *Source) BuildFind(key string) (string, []any) { return s.buildFind(key) }

// BuildUpdate is the UPDATE statement Update runs for key.
func (s *Source) BuildUpdate(key string, values source.Record) (string, []any) {
	return s.buildUpdate(key, values)
}

// BuildDelete is the DELETE statement Delete runs for keys.
func (s *Source) BuildDelete(keys []string) (string, []any) { return s.buildDelete(keys) }

// BuildChildrenSelect is the query Children runs for an integer parent.
func (c *Children) BuildChildrenSelect(parent any, order string, lock bool) (string, []any) {
	return c.buildSelect(parent, order, lock)
}

// BuildChildrenRemove is the statement Save runs for the removed ids.
func (c *Children) BuildChildrenRemove(parent any, ids []string) (string, []any) {
	return c.buildRemove(parent, ids)
}

// BuildChildrenUpdate is the UPDATE Save runs for an existing row.
func (c *Children) BuildChildrenUpdate(parent any, w source.ChildWrite) (string, []any) {
	return c.buildUpdate(parent, w)
}

// BuildChildrenInsert is the INSERT Save runs for a new row.
func (c *Children) BuildChildrenInsert(parent any, w source.ChildWrite) (string, []any, error) {
	return c.buildInsert(parent, w)
}
