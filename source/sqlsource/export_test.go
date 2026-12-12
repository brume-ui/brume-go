package sqlsource

import "github.com/brume-ui/brume-go/source"

// Build is the row query for q.
func (s *Source) Build(q source.Query) (string, []any) { return s.build(q) }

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
