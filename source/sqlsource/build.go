package sqlsource

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/source"
)

// Select collects the scope's WHERE fragments.
type Select struct {
	parts []string
	args  []any
}

// Where adds a fragment ANDed with the rest. The fragment is trusted SQL written by the
// application, never request input; it uses "?" placeholders for args, rewritten per dialect.
func (s *Select) Where(sqlFragment string, args ...any) {
	s.parts = append(s.parts, "("+sqlFragment+")")
	s.args = append(s.args, args...)
}

// where is the one WHERE builder every statement shares: scope, keys, conditions, search.
// It returns "" when nothing restricts the rows. Placeholders are "?" until finish.
func (s *Source) where(q source.Query) (string, []any) {
	w := &Select{}
	if s.scope != nil {
		s.scope(w)
	}
	if q.Keys != nil {
		s.whereKeys(w, q.Keys)
	}
	for _, c := range q.Conditions {
		s.condition(w, c)
	}
	if q.Search != nil && q.Search.Term != "" && len(q.Search.Fields) > 0 {
		pattern := "%" + escapeLike(q.Search.Term) + "%"
		ors := make([]string, len(q.Search.Fields))
		for i, f := range q.Search.Fields {
			ors[i] = "lower(" + s.dialect.quote(f) + ") LIKE lower(?) ESCAPE '!'"
			w.args = append(w.args, pattern)
		}
		w.parts = append(w.parts, "("+strings.Join(ors, " OR ")+")")
	}
	if len(w.parts) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(w.parts, " AND "), w.args
}

// whereKeys restricts to keys. Keys that cannot be keys of this source match nothing.
func (s *Source) whereKeys(w *Select, keys []string) {
	args := s.keyArgs(keys)
	if len(args) == 0 {
		w.parts = append(w.parts, "1=0")
		return
	}
	w.parts = append(w.parts, s.dialect.quote(s.key.Field)+" IN ("+marks(len(args))+")")
	w.args = append(w.args, args...)
}

// keyArgs normalizes keys and returns them as bind values: int64 for integer keys.
func (s *Source) keyArgs(keys []string) []any {
	args := make([]any, 0, len(keys))
	for _, k := range keys {
		n, ok := source.NormalizeKey(s.key, k)
		if !ok {
			continue
		}
		if s.key.Integer {
			i, _ := strconv.ParseInt(n, 10, 64)
			args = append(args, i)
		} else {
			args = append(args, n)
		}
	}
	return args
}

func (s *Source) condition(w *Select, c source.Condition) {
	col := s.dialect.quote(c.Field)
	add := func(part string, args ...any) {
		w.parts = append(w.parts, part)
		w.args = append(w.args, args...)
	}
	text := func() string {
		if str, ok := c.Value.(string); ok {
			return escapeLike(str)
		}
		return escapeLike(fmt.Sprint(c.Value))
	}
	switch c.Op {
	case source.Eq:
		add(col+" = ?", c.Value)
	case source.Ne:
		add(col+" <> ?", c.Value)
	case source.Like:
		add(col+" LIKE ? ESCAPE '!'", "%"+text()+"%")
	case source.ILike:
		add("lower("+col+") LIKE lower(?) ESCAPE '!'", "%"+text()+"%")
	case source.StartsWith:
		add(col+" LIKE ? ESCAPE '!'", text()+"%")
	case source.EndsWith:
		add(col+" LIKE ? ESCAPE '!'", "%"+text())
	case source.Gt:
		add(col+" > ?", c.Value)
	case source.Lt:
		add(col+" < ?", c.Value)
	case source.Gte:
		add(col+" >= ?", c.Value)
	case source.Lte:
		add(col+" <= ?", c.Value)
	case source.In:
		if len(c.Values) == 0 {
			add("1=0")
		} else {
			add(col+" IN ("+marks(len(c.Values))+")", c.Values...)
		}
	case source.NotIn:
		if len(c.Values) > 0 {
			add(col+" NOT IN ("+marks(len(c.Values))+")", c.Values...)
		}
	case source.Between:
		rangeParts(add, col, c.Start, c.End)
	case source.Day, source.Month, source.Year:
		part := string(c.Op)
		n, err := strconv.Atoi(fmt.Sprint(c.Value))
		if err != nil || n < 1 || n > 9999 {
			add("1=0")
			break
		}
		if s.dialect == SQLite {
			format := map[source.Op]string{source.Day: "%d", source.Month: "%m", source.Year: "%Y"}[c.Op]
			add("CAST(strftime('"+format+"', "+col+") AS INTEGER) = ?", n)
		} else {
			add("EXTRACT("+part+" FROM "+col+") = ?", n)
		}
	case source.FindInSet:
		value := fmt.Sprint(c.Value)
		if strings.Contains(value, ",") {
			add("1=0")
			break
		}
		switch s.dialect {
		case MySQL:
			add("FIND_IN_SET(?, "+col+") > 0", value)
		case Postgres:
			add("? = ANY(string_to_array("+col+", ','))", value)
		default:
			add("instr(',' || "+col+" || ',', ',' || ? || ',') > 0", value)
		}
	case source.JSONEq:
		parts := strings.Split(c.JSONPath, ".")
		for _, p := range parts {
			checkColumn(p)
		}
		value := fmt.Sprint(c.Value)
		switch s.dialect {
		case MySQL:
			add("JSON_UNQUOTE(JSON_EXTRACT("+col+", ?)) = ?", "$."+c.JSONPath, value)
		case Postgres:
			add("("+col+"::jsonb #>> CAST(? AS text[])) = ?", "{"+strings.Join(parts, ",")+"}", value)
		default:
			add("CAST(json_extract("+col+", ?) AS TEXT) = ?", "$."+c.JSONPath, value)
		}
	case source.DateEq:
		add("date("+col+") = ?", c.Value)
	case source.DateBetween:
		rangeParts(add, "date("+col+")", c.Start, c.End)
	default:
		panic(`sqlsource: unknown op "` + string(c.Op) + `"`)
	}
}

// rangeParts adds expr >= start and/or expr <= end; neither end is no condition.
func rangeParts(add func(string, ...any), expr string, start, end *string) {
	switch {
	case start != nil && end != nil:
		add("("+expr+" >= ? AND "+expr+" <= ?)", *start, *end)
	case start != nil:
		add(expr+" >= ?", *start)
	case end != nil:
		add(expr+" <= ?", *end)
	}
}

// escapeLike escapes LIKE wildcards with "!", the ESCAPE character every statement declares.
func escapeLike(s string) string {
	return strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(s)
}

func marks(n int) string {
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

func (s *Source) finish(sql string, args []any) (string, []any) {
	return s.dialect.placeholders(sql), args
}

// build is the row query as run outside a transaction.
func (s *Source) build(q source.Query) (string, []any) { return s.buildIn(q, false) }

// buildIn is the row query: SELECT, WHERE, ORDER BY, LIMIT/OFFSET, and FOR UPDATE when q.Lock
// and inTx (on PostgreSQL and MySQL).
func (s *Source) buildIn(q source.Query, inTx bool) (string, []any) {
	where, args := s.where(q)
	var b strings.Builder
	b.WriteString("SELECT " + s.selectList + " FROM " + s.table + where)
	for i, o := range q.Sort {
		if i == 0 {
			b.WriteString(" ORDER BY ")
		} else {
			b.WriteString(", ")
		}
		col := s.dialect.quote(o.Field)
		if o.NullsLast {
			b.WriteString(col + " IS NULL, ")
		}
		b.WriteString(col)
		if o.Desc {
			b.WriteString(" DESC")
		} else {
			b.WriteString(" ASC")
		}
	}
	if q.Limit > 0 {
		b.WriteString(" LIMIT " + strconv.Itoa(q.Limit))
		if q.Offset > 0 {
			b.WriteString(" OFFSET " + strconv.Itoa(q.Offset))
		}
	}
	return s.finish(s.lock(b.String(), q.Lock && inTx), args)
}

// buildCount is the total for q, with the same WHERE as build.
func (s *Source) buildCount(q source.Query) (string, []any) {
	where, args := s.where(q)
	return s.finish("SELECT COUNT(*) FROM "+s.table+where, args)
}

func (s *Source) buildFind(key string) (string, []any) {
	return s.build(source.Query{Keys: []string{key}})
}

// buildUpdate sets values (columns in name order) on the row with key, within the scope.
func (s *Source) buildUpdate(key string, values source.Record) (string, []any) {
	cols := slices.Sorted(maps.Keys(values))
	sets := make([]string, len(cols))
	args := make([]any, 0, len(cols))
	for i, c := range cols {
		sets[i] = s.dialect.quote(c) + " = ?"
		args = append(args, values[c])
	}
	where, wargs := s.where(source.Query{Keys: []string{key}})
	return s.finish("UPDATE "+s.table+" SET "+strings.Join(sets, ", ")+where, append(args, wargs...))
}

func (s *Source) buildDelete(keys []string) (string, []any) {
	where, args := s.where(source.Query{Keys: keys})
	return s.finish("DELETE FROM "+s.table+where, args)
}

// buildInsert inserts values (columns in name order); returning adds RETURNING <key>.
func (s *Source) buildInsert(values source.Record, returning bool) (string, []any) {
	cols := slices.Sorted(maps.Keys(values))
	var sql string
	args := make([]any, len(cols))
	switch {
	case len(cols) > 0:
		quoted := make([]string, len(cols))
		for i, c := range cols {
			quoted[i] = s.dialect.quote(c)
			args[i] = values[c]
		}
		sql = "INSERT INTO " + s.table + " (" + strings.Join(quoted, ", ") + ") VALUES (" + marks(len(cols)) + ")"
	case s.dialect == MySQL:
		sql = "INSERT INTO " + s.table + " () VALUES ()"
	default:
		sql = "INSERT INTO " + s.table + " DEFAULT VALUES"
	}
	if returning {
		sql += " RETURNING " + s.dialect.quote(s.key.Field)
	}
	return s.finish(sql, args)
}

// Predicate exposes the same validated identifiers and bound values used by Query.
// Placeholders remain question marks so the ORM can bind them for its own dialect.
func (s *Source) Predicate(q source.Query) (string, []any) {
	where, args := s.where(q)
	return strings.TrimPrefix(where, " WHERE "), args
}
