package grid

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/internal/optrace"
	"github.com/brume-ui/brume-go/internal/xlsx"
	"github.com/brume-ui/brume-go/source"
)

// xlsxContentType is the export's Content-Type.
const xlsxContentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

// exportChunk is how many rows the export reads at a time (Laravel's lazy(500)).
const exportChunk = 500

// now is the clock the default export filename reads; this package's tests replace it.
var now = time.Now

// Exportable offers an Excel (.xlsx) download of the list at <page>/_brume/export, to users with
// the "export" ability: all the rows matching the current search, filters and scope, the current
// page, or the selected rows, in the list's order, with every column not Exportable(false).
// filename names the file (".xlsx" is added when missing); "" names it after the title and the
// request time, "<title>-2006-01-02-150405".
func (g *Grid) Exportable(filename string) *Grid {
	g.exportable = true
	g.exportFilename = filename
	return g
}

// exportName is the download's file name at t: control characters, / and \ become "_", and it
// ends in .xlsx (Grid::exportFilename).
func (g *Grid) exportName(t time.Time) string {
	name := g.exportFilename
	if name == "" {
		title := g.title
		if title == "" {
			title = "export"
		}
		name = title + "-" + t.Format("2006-01-02-150405")
	}
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7F || r == '/' || r == '\\' {
			return '_'
		}
		return r
	}, name)
	if !strings.HasSuffix(strings.ToLower(name), ".xlsx") {
		name += ".xlsx"
	}
	return name
}

// contentDisposition is an attachment named filename: an ASCII fallback with one "_" per
// character outside printable ASCII and for " \ %, and the UTF-8 name in RFC 5987's filename*.
func contentDisposition(filename string) string {
	fallback := "export.xlsx"
	if utf8.ValidString(filename) {
		fallback = strings.Map(func(r rune) rune {
			if r < 0x20 || r > 0x7E || r == '"' || r == '\\' || r == '%' {
				return '_'
			}
			return r
		}, filename)
	}
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, fallback, rawURLEncode(filename))
}

// rawURLEncode is PHP's rawurlencode: every byte but A-Z a-z 0-9 - _ . ~ as %XX.
func rawURLEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func (g *Grid) exportColumns() []*Column {
	var cols []*Column
	for _, c := range g.columns {
		if !c.noExport {
			cols = append(cols, c)
		}
	}
	return cols
}

// rowReader returns the export's rows a batch at a time; an empty batch ends them.
type rowReader func(ctx context.Context) ([]source.Record, error)

// serveExport answers GET <page>/_brume/export, as brume-laravel's XlsxExporter: the "export"
// ability (403), an exportable grid (404), export_scope all (or anything else), page or selected
// with ids[] (more than the largest page: 422). The first batch is read and its first row turned
// into cells before the 200 is sent, so those failures are an ordinary 500. A later failure ends
// the file with a grid.export.interrupted_generic row, the error logged.
func (g *Grid) serveExport(ctx context.Context, env Env, w http.ResponseWriter, r *http.Request) {
	if !env.can("export") {
		forbidden(env, w)
		return
	}
	if !g.exportable {
		g.unavailable(env, w)
		return
	}
	if g.src == nil {
		serverError(env, w, r, "grid export", errors.New("brume: the grid has no Source"))
		return
	}
	g.filters.check()
	query := r.URL.Query()
	st := g.correct(g.ParseState(query))

	var read rowReader
	switch lastValue(query, "export_scope") {
	case "page":
		read = g.pageReader(st)
	case "selected":
		ids := g.exportIDs(query["ids[]"])
		if limit := slices.Max(g.perPageChoices()); len(ids) > limit {
			errs := &validationErrors{}
			errs.add("ids", i18n.T(env.Locale, "grid.export.too_many", map[string]string{"max": strconv.Itoa(limit)}))
			errs.write(w)
			return
		}
		read = g.chunkReader(st, ids)
	default:
		read = g.chunkReader(st, nil)
	}

	cols := g.exportColumns()
	batch, err := read(ctx)
	if err != nil {
		serverError(env, w, r, "grid export", err)
		return
	}
	var first []any
	if len(batch) > 0 {
		if first, err = exportCells(env.Locale, cols, batch[0]); err != nil {
			serverError(env, w, r, "grid export", err)
			return
		}
	}

	h := w.Header()
	h.Set("Content-Type", xlsxContentType)
	h.Set("Content-Disposition", contentDisposition(g.exportName(now())))
	h.Set("Cache-Control", "no-store, private")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}

	x, err := xlsx.NewWriter(w, "Sheet1")
	if err != nil {
		if t := optrace.From(ctx); t != nil {
			t.Failed = true
		}
		env.logger().Error("brume: grid export write", "err", err, "path", r.URL.Path)
		return
	}
	g.writeSheet(ctx, env, r.URL.Path, x, cols, read, batch, first)
}

// sheetWriter is the part of *xlsx.Writer the export writes through.
type sheetWriter interface {
	Header(cells []string) error
	Row(cells []any) error
	Close() error
}

// writeSheet writes the headings and the rows (batch, whose first row's cells are first, then
// every batch read returns) and closes the workbook. A row that cannot be read, converted or
// held by a cell ends the file with a grid.export.interrupted_generic row; the error is logged.
// A write failure (most likely the client went away) is only logged: no one is left to tell.
func (g *Grid) writeSheet(ctx context.Context, env Env, path string, x sheetWriter, cols []*Column, read rowReader, batch []source.Record, first []any) {
	fail := func(what string, err error) {
		if t := optrace.From(ctx); t != nil {
			t.Failed = true
		}
		env.logger().Error("brume: grid export "+what, "err", err, "path", path)
	}
	headings := make([]string, len(cols))
	for i, c := range cols {
		headings[i] = c.label
	}
	writeErr := x.Header(headings)
	if writeErr == nil {
		var rowErr error
		rowErr, writeErr = writeRows(ctx, env.Locale, x, cols, read, batch, first)
		if rowErr != nil {
			fail("interrupted", rowErr)
			writeErr = x.Row([]any{i18n.T(env.Locale, "grid.export.interrupted_generic", nil)})
		}
	}
	if writeErr == nil {
		writeErr = x.Close()
	}
	if writeErr != nil {
		fail("write", writeErr)
	}
}

// writeRows writes batch, whose first row's cells are first, then every batch read returns. It
// stops at the first error reading or converting rows or that a cell refuses (rowErr: the file
// can still say so), or writing them (writeErr).
func writeRows(ctx context.Context, locale string, x sheetWriter, cols []*Column, read rowReader, batch []source.Record, first []any) (rowErr, writeErr error) {
	for i := 0; len(batch) > 0; i++ {
		for j, row := range batch {
			cells := first
			if i > 0 || j > 0 {
				if cells, rowErr = exportCells(locale, cols, row); rowErr != nil {
					return rowErr, nil
				}
			}
			if err := x.Row(cells); errors.Is(err, xlsx.ErrCell) {
				return err, nil
			} else if err != nil {
				return nil, err
			}
		}
		if batch, rowErr = read(ctx); rowErr != nil {
			return rowErr, nil
		}
	}
	return nil, nil
}

// chunkReader reads the list's rows for st (search, filters, scope and sort, no paging) 500 at
// a time; with keys, only those rows, each once.
func (g *Grid) chunkReader(st State, keys []string) rowReader {
	q := g.query(st)
	q.Offset, q.Limit, q.NoCount = 0, exportChunk, true
	done := false
	if keys != nil {
		if len(keys) == 0 {
			done = true
		}
		q.Keys = keys
	}
	k := g.src.Key()
	wanted := make(map[string]bool, len(keys))
	for _, id := range keys {
		wanted[id] = true
	}
	seen := map[string]bool{}
	return func(ctx context.Context) ([]source.Record, error) {
		for !done {
			res, err := g.src.Query(ctx, q)
			if err != nil {
				return nil, err
			}
			done = len(res.Rows) < exportChunk
			q.Offset += exportChunk
			if keys == nil {
				return res.Rows, nil
			}
			// A row matches only by its exact normalized key, whatever the source's collation
			// returned; a batch this empties is skipped, not taken for the end.
			var rows []source.Record
			for _, row := range res.Rows {
				if id, ok := source.NormalizeKey(k, row[k.Field]); ok && wanted[id] && !seen[id] {
					seen[id] = true
					rows = append(rows, row)
				}
			}
			if len(rows) > 0 {
				return rows, nil
			}
		}
		return nil, nil
	}
}

// pageReader reads the page st shows: past the end, the last page (Grid::currentPage).
func (g *Grid) pageReader(st State) rowReader {
	done := false
	return func(ctx context.Context) ([]source.Record, error) {
		if done {
			return nil, nil
		}
		done = true
		q := g.query(st)
		res, err := g.src.Query(ctx, q)
		if err != nil {
			return nil, err
		}
		if last := max(1, (res.Total+st.PerPage-1)/st.PerPage); st.Page > last {
			q.Offset = (last - 1) * st.PerPage
			if res, err = g.src.Query(ctx, q); err != nil {
				return nil, err
			}
		}
		return res.Rows, nil
	}
}

// exportIDs is ids[] normalized as keys of the Source, the invalid ones skipped, each once.
func (g *Grid) exportIDs(raw []string) []string {
	k := g.src.Key()
	ids := []string{}
	seen := map[string]bool{}
	for _, v := range raw {
		if id, ok := source.NormalizeKey(k, v); ok && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

// exportCells is a row's cells, one per export column.
func exportCells(locale string, cols []*Column, row source.Record) ([]any, error) {
	cells := make([]any, len(cols))
	for i, c := range cols {
		v, err := c.exportValue(locale, row)
		if err != nil {
			return nil, err
		}
		cells[i] = v
	}
	return cells, nil
}

// exportValue is the column's Excel cell for row (Column::exportValue): ExportUsing's result, or
// the value the list shows, a numeric string as a number on a Numeric column without a Display
// closure, a label value as its option's label.
func (c *Column) exportValue(locale string, row source.Record) (any, error) {
	if c.exportUsing != nil {
		return c.exportScalar(locale, c.exportUsing(row[c.key], row), nil)
	}
	if c.editor != nil && c.editor.typ == "switchGroup" && c.value == nil {
		labels := []string{}
		for _, k := range c.editor.keys {
			if phpTruthy(row[k.Key]) {
				labels = append(labels, k.Label)
			}
		}
		return c.exportScalar(locale, labels, nil)
	}
	v, err := c.cellValue(row)
	if err != nil {
		return nil, err
	}
	if s, ok := v.(string); ok && c.numeric && c.value == nil && phpNumeric(s) {
		return phpNumber(s), nil
	}
	if c.displayType() == "table" {
		v = tableLists(c.tableColumns, v)
	}
	var item func(any) any
	if options, ok := c.display["options"].(map[string]any); ok && c.displayType() == "label" {
		item = func(v any) any {
			if v != nil && isScalar(v) {
				if o, ok := options[phpString(v)].(map[string]any); ok {
					return o["label"]
				}
			}
			return v
		}
	}
	return c.exportScalar(locale, v, item)
}

// exportScalar is v as one cell: a time.Time as 2006-01-02 15:04:05, a file map as its URL, a
// list as its items joined with grid.separator, item applied to each scalar.
func (c *Column) exportScalar(locale string, v any, item func(any) any) (any, error) {
	if t, ok := v.(time.Time); ok {
		v = t.Format("2006-01-02 15:04:05")
	}
	v = normalize(v)
	if m, ok := fileItem(v); ok {
		v = m["url"]
	}
	if rv := reflect.ValueOf(v); v != nil && (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array) {
		parts := make([]string, rv.Len())
		for i := range parts {
			p, err := c.exportScalar(locale, rv.Index(i).Interface(), item)
			if err != nil {
				return nil, err
			}
			parts[i] = phpString(p)
		}
		return strings.Join(parts, i18n.T(locale, "grid.separator", nil)), nil
	}
	if item != nil {
		v = item(v)
	}
	if f := reflect.ValueOf(v); v != nil && (f.Kind() == reflect.Float32 || f.Kind() == reflect.Float64) && (math.IsNaN(f.Float()) || math.IsInf(f.Float(), 0)) {
		return nil, fmt.Errorf("brume: column %q: the export value %v is not a number an Excel cell can hold", c.key, v)
	}
	if !isScalar(v) {
		return nil, fmt.Errorf("brume: column %q: the export value is a %T, and an Excel cell takes only a string, number, bool or nil. Use ExportUsing to turn it into one", c.key, v)
	}
	return v, nil
}

// tableLists is a table display's rows as lists of their cells in column order, so they join in
// that order.
func tableLists(cols []TableColumn, v any) any {
	rows, ok := v.([]map[string]any)
	if !ok {
		return v
	}
	out := make([]any, len(rows))
	for i, row := range rows {
		cells := make([]any, len(cols))
		for j, col := range cols {
			cells[j] = row[col.Key]
		}
		out[i] = cells
	}
	return out
}

// phpNumber is a numeric string plus 0 in PHP: an int64 when it is a whole number within range,
// else a float64.
func phpNumber(s string) any {
	s = strings.Trim(s, " \t\n\r\v\f")
	if i, err := strconv.ParseInt(strings.TrimPrefix(s, "+"), 10, 64); err == nil {
		return i
	}
	f, _ := strconv.ParseFloat(s, 64)
	return f
}
