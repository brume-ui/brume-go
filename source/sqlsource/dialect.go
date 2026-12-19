package sqlsource

import (
	"regexp"
	"strconv"
	"strings"
)

// Dialect selects identifier quoting, placeholders and how Create reads the new key.
type Dialect int

// The supported dialects.
const (
	Postgres Dialect = iota
	MySQL
	SQLite
)

func (d Dialect) String() string {
	switch d {
	case Postgres:
		return "postgres"
	case MySQL:
		return "mysql"
	case SQLite:
		return "sqlite"
	}
	return "Dialect(" + strconv.Itoa(int(d)) + ")"
}

var identRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)

// checkIdent panics unless name is a column or table name, optionally qualified once.
func checkIdent(name string) {
	if !identRE.MatchString(name) {
		panic(`sqlsource: invalid identifier "` + name + `"`)
	}
}

// checkColumn panics unless name is a bare column name (no table qualifier): the key and the
// SELECT list name the fields of the records read back, which are keyed by bare column name.
func checkColumn(name string) {
	checkIdent(name)
	if strings.Contains(name, ".") {
		panic(`sqlsource: invalid identifier "` + name + `" (a key or column is a bare column name)`)
	}
}

// quote validates name and quotes each dotted part for the dialect.
func (d Dialect) quote(name string) string {
	checkIdent(name)
	q := `"`
	if d == MySQL {
		q = "`"
	}
	parts := strings.Split(name, ".")
	for i, p := range parts {
		parts[i] = q + p + q
	}
	return strings.Join(parts, ".")
}

// placeholders rewrites each "?" outside quotes to the dialect's placeholder: $1, $2, … for
// PostgreSQL; MySQL and SQLite keep "?". Quoted text ('…', "…", `…`) is left as is.
func (d Dialect) placeholders(sql string) string {
	if d != Postgres {
		return sql
	}
	var b strings.Builder
	n := 0
	var quote byte
	for i := 0; i < len(sql); i++ {
		c := sql[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0 // a doubled quote reopens on the next byte
			}
		case c == '\'' || c == '"' || c == '`':
			quote = c
		case c == '?':
			n++
			b.WriteString("$" + strconv.Itoa(n))
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// Bind numbers question-mark placeholders for this dialect.
func (d Dialect) Bind(query string) string { return d.placeholders(query) }
