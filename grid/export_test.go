package grid

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/internal/xlsx"
	"github.com/brume-ui/brume-go/source"
)

// exportOrders is n rows: id i, number BR000i, status paid on odd ids and pending on even ones,
// amount 10 × i.
func exportOrders(n int) *fakeSource {
	f := newFake()
	for i := 1; i <= n; i++ {
		status := "paid"
		if i%2 == 0 {
			status = "pending"
		}
		f.rows = append(f.rows, source.Record{"id": int64(i), "number": fmt.Sprintf("BR%04d", i), "status": status, "amount": int64(10 * i)})
	}
	return f
}

// exportGrid is the orders grid (10 a page, quick search on number) over src, exportable.
func exportGrid(src source.DataSource) *Grid {
	g := New("Orders").Source(src).PerPage(10).QuickSearch("", "number").Exportable("")
	g.Column("number", "Number").Sortable()
	g.Column("status", "Status").Label("", LabelOption{Value: "paid", Label: "Paid"}, LabelOption{Value: "pending", Label: "Pending"})
	g.Column("amount", "Amount").Numeric()
	return g
}

func exportRequest(g *Grid, env Env, method, rawQuery string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, "/admin/orders/_brume/export?"+rawQuery, nil)
	g.ServeEndpoint(context.Background(), env, w, r, EndpointExport, "")
	return w
}

// sheet reads the rows of an exported workbook: strings, float64 numbers, bools, nil for a
// missing cell.
func sheet(t *testing.T, w *httptest.ResponseRecorder) [][]any {
	t.Helper()
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	return readSheet(t, w.Body.Bytes())
}

func readSheet(t *testing.T, b []byte) [][]any {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatalf("not a zip: %v", err)
	}
	var data []byte
	for _, f := range zr.File {
		if f.Name == "xl/worksheets/sheet1.xml" {
			rc, _ := f.Open()
			data, _ = io.ReadAll(rc)
			rc.Close()
		}
	}
	var raw struct {
		Rows []struct {
			Cells []struct {
				R  string `xml:"r,attr"`
				T  string `xml:"t,attr"`
				V  string `xml:"v"`
				IS string `xml:"is>t"`
			} `xml:"c"`
		} `xml:"sheetData>row"`
	}
	if err := xml.Unmarshal(data, &raw); err != nil {
		t.Fatalf("sheet: %v", err)
	}
	var rows [][]any
	for _, r := range raw.Rows {
		row := []any{}
		for _, c := range r.Cells {
			col := 0
			for _, ch := range strings.TrimRight(c.R, "0123456789") {
				col = col*26 + int(ch-'A'+1)
			}
			for len(row) < col-1 {
				row = append(row, nil)
			}
			switch c.T {
			case "inlineStr":
				row = append(row, c.IS)
			case "b":
				row = append(row, c.V == "1")
			default:
				f, err := strconv.ParseFloat(c.V, 64)
				if err != nil {
					t.Fatalf("cell %s: %q", c.R, c.V)
				}
				row = append(row, f)
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func numbers(rows [][]any) []string {
	var out []string
	for _, r := range rows[1:] {
		out = append(out, r[0].(string))
	}
	return out
}

func brs(from, to int) []string {
	var out []string
	for i := from; i <= to; i++ {
		out = append(out, fmt.Sprintf("BR%04d", i))
	}
	return out
}

func TestExportFormulaLikeTextStaysText(t *testing.T) {
	texts := []string{"=1+1", "+1", "-1", "@x", "=HYPERLINK(\"http://evil.example\",\"x\")"}
	src := newFake()
	for i, s := range texts {
		src.rows = append(src.rows, source.Record{"id": int64(i + 1), "number": s})
	}
	g := New("Orders").Source(src).Exportable("")
	g.Column("number", "Number")
	g.Column("formula", "Formula").ExportUsing(func(any, source.Record) any { return "=1+1" })
	w := exportRequest(g, testEnv, "GET", "")
	rows := sheet(t, w)
	for i, s := range texts {
		if !reflect.DeepEqual(rows[i+1], []any{s, "=1+1"}) {
			t.Errorf("row %d: %v", i+1, rows[i+1])
		}
	}
	zr, _ := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	for _, f := range zr.File {
		if f.Name == "xl/worksheets/sheet1.xml" {
			rc, _ := f.Open()
			data, _ := io.ReadAll(rc)
			rc.Close()
			if bytes.Contains(data, []byte("<f>")) || bytes.Contains(data, []byte("<f ")) {
				t.Errorf("formula in %s", data)
			}
			if n := bytes.Count(data, []byte(`t="inlineStr"`)); n != 2+2*len(texts) {
				t.Errorf("%d inline strings", n)
			}
		}
	}
}

func withClock(t *testing.T, at time.Time) {
	t.Helper()
	old := now
	now = func() time.Time { return at }
	t.Cleanup(func() { now = old })
}

func TestExportFilenameHeader(t *testing.T) {
	withClock(t, time.Date(2026, 10, 29, 9, 5, 7, 0, time.Local))
	cases := []struct {
		title, filename, fallback, encoded string
	}{
		{"訂單 \"A\"\x01/", "", `__ _A___-2026-10-29-090507.xlsx`, "%E8%A8%82%E5%96%AE%20%22A%22__-2026-10-29-090507.xlsx"},
		{"Orders", "", "Orders-2026-10-29-090507.xlsx", "Orders-2026-10-29-090507.xlsx"},
		{"", "", "export-2026-10-29-090507.xlsx", "export-2026-10-29-090507.xlsx"},
		{"x", "出貨單/十月", "______.xlsx", "%E5%87%BA%E8%B2%A8%E5%96%AE_%E5%8D%81%E6%9C%88.xlsx"},
		{"x", `a\b%c~d.XLSX`, `a_b_c~d.XLSX`, "a_b%25c~d.XLSX"},
	}
	for _, c := range cases {
		g := New(c.title).Source(exportOrders(1)).Exportable(c.filename)
		g.Column("number", "Number")
		w := exportRequest(g, testEnv, "GET", "")
		want := fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, c.fallback, c.encoded)
		if got := w.Header().Get("Content-Disposition"); got != want {
			t.Errorf("%q %q:\n got %s\nwant %s", c.title, c.filename, got, want)
		}
	}
	w := exportRequest(exportGrid(exportOrders(1)), testEnv, "GET", "")
	for k, v := range map[string]string{
		"Content-Type":           "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		"Cache-Control":          "no-store, private",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := w.Header().Get(k); got != v {
			t.Errorf("%s: %q", k, got)
		}
	}
}

func TestExportScopes(t *testing.T) {
	src := exportOrders(25)
	g := exportGrid(src)

	rows := sheet(t, exportRequest(g, testEnv, "GET", "q=BR&sort=-number&export_scope=all"))
	if !reflect.DeepEqual(rows[0], []any{"Number", "Status", "Amount"}) || !reflect.DeepEqual(numbers(rows), brs(1, 25)) {
		t.Errorf("all: %v", rows)
	}
	// The current search and sort apply, with no paging.
	q := src.last()
	if q.Search == nil || q.Search.Term != "BR" || !reflect.DeepEqual(q.Sort, []source.Order{{Field: "number", Desc: true}, {Field: "id"}}) || !q.NoCount || q.Offset != 0 || q.Limit != 500 {
		t.Errorf("all query %+v", q)
	}
	// A missing or unknown scope is all.
	for _, raw := range []string{"", "export_scope=nope", "export_scope=page&export_scope=x"} {
		if rows := sheet(t, exportRequest(g, testEnv, "GET", raw)); len(rows) != 26 {
			t.Errorf("%q: %d rows", raw, len(rows))
		}
	}

	rows = sheet(t, exportRequest(g, testEnv, "GET", "export_scope=page&page=2"))
	if !reflect.DeepEqual(numbers(rows), brs(11, 20)) {
		t.Errorf("page 2: %v", numbers(rows))
	}
	// Past the end: the last page, as the list shows it.
	if rows := sheet(t, exportRequest(g, testEnv, "GET", "export_scope=page&page=9")); !reflect.DeepEqual(numbers(rows), brs(21, 25)) {
		t.Errorf("page 9: %v", numbers(rows))
	}

	// selected: ids normalized, invalid ones skipped, each once, among the list's rows.
	src.queries = nil
	rows = sheet(t, exportRequest(g, testEnv, "GET", "q=BR&export_scope=selected&ids[]=4&ids[]=2&ids[]=999&ids[]=1abc&ids[]=02&ids[]=-1"))
	if !reflect.DeepEqual(rows, [][]any{{"Number", "Status", "Amount"}, {"BR0002", "Pending", 20.0}, {"BR0004", "Pending", 40.0}}) {
		t.Errorf("selected: %v", rows)
	}
	if len(src.queries) != 1 || !reflect.DeepEqual(src.queries[0].Keys, []string{"4", "2", "999"}) || src.queries[0].Search == nil || !src.queries[0].NoCount {
		t.Errorf("selected queries %+v", src.queries)
	}
	// No ids, or ids not given as ids[], select nothing.
	src.queries = nil
	for _, raw := range []string{"export_scope=selected", "export_scope=selected&ids=1", "export_scope=selected&ids[]=x"} {
		if rows := sheet(t, exportRequest(g, testEnv, "GET", raw)); len(rows) != 1 {
			t.Errorf("%q: %v", raw, rows)
		}
	}
	if len(src.queries) != 0 {
		t.Errorf("an empty selection queried %+v", src.queries)
	}

	// More selected ids than the largest page is a 422; the largest page itself is fine.
	ids := func(n int) string {
		var parts []string
		for i := 1; i <= n; i++ {
			parts = append(parts, "ids[]="+strconv.Itoa(i))
		}
		return strings.Join(parts, "&")
	}
	w := exportRequest(g, testEnv, "GET", "export_scope=selected&"+ids(101)+"&ids[]=01")
	if w.Code != 422 {
		t.Fatalf("101 ids: %d", w.Code)
	}
	body := decodeBody(t, w)
	contract.Assert(t, body, "ErrorResponse")
	want := map[string]any{"message": "You can export at most 100 selected rows at once.", "errors": map[string]any{"ids": []any{"You can export at most 100 selected rows at once."}}}
	if !reflect.DeepEqual(body, want) {
		t.Errorf("422 %v", body)
	}
	// Duplicates and invalid ids do not count.
	if w := exportRequest(g, testEnv, "GET", "export_scope=selected&"+ids(100)+"&ids[]=001&ids[]=x"); w.Code != 200 {
		t.Errorf("100 ids: %d %s", w.Code, w.Body)
	}
}

func decodeBody(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("%d %q: %v", w.Code, w.Body, err)
	}
	return body
}

func TestExportNeedsAbility(t *testing.T) {
	src := exportOrders(3)
	env := testEnv
	env.Can = func(ability string) bool { return ability != "export" }
	for _, g := range []*Grid{exportGrid(src), New("Orders").Source(src)} {
		src.queries = nil
		w := exportRequest(g, env, "GET", "")
		if w.Code != 403 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		body := decodeBody(t, w)
		contract.Assert(t, body, "ErrorResponse")
		if body["message"] != "You don't have permission to use this" || len(src.queries) != 0 {
			t.Errorf("%v %d queries", body, len(src.queries))
		}
	}
	env.Can = func(string) bool { return true }
	if w := exportRequest(exportGrid(src), env, "GET", ""); w.Code != 200 {
		t.Errorf("allowed: %d", w.Code)
	}
}

func TestExportEnvelopeKey(t *testing.T) {
	src := exportOrders(1)
	page, _ := envelope(t, exportGrid(src), "")
	if !reflect.DeepEqual(page["export"], map[string]any{"url": "/admin/orders/_brume/export"}) {
		t.Errorf("export %v", page["export"])
	}
	if page, _ := envelope(t, New("Orders").Source(src), ""); page["export"] != nil {
		t.Errorf("not exportable: %v", page["export"])
	}
	deny := testEnv
	deny.Can = func(ability string) bool { return ability != "export" }
	allow := testEnv
	allow.Can = func(string) bool { return true }
	noBase := Env{Locale: "en"}
	for env, want := range map[*Env]bool{&deny: false, &allow: true, &noBase: false} {
		page, _, err := exportGrid(src).Envelope(context.Background(), *env, State{})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := page["export"]; ok != want {
			t.Errorf("%+v: export %v", *env, page["export"])
		}
	}
}

func TestExportChunksOf500(t *testing.T) {
	src := exportOrders(1201)
	rows := sheet(t, exportRequest(exportGrid(src), testEnv, "GET", ""))
	if len(rows) != 1202 || rows[1201][0] != "BR1201" {
		t.Errorf("%d rows", len(rows))
	}
	var got [][2]int
	for _, q := range src.queries {
		if !q.NoCount {
			t.Errorf("a counted query %+v", q)
		}
		got = append(got, [2]int{q.Offset, q.Limit})
	}
	if want := [][2]int{{0, 500}, {500, 500}, {1000, 500}}; !reflect.DeepEqual(got, want) {
		t.Errorf("chunks %v", got)
	}
}

func TestExportValues(t *testing.T) {
	at := time.Date(2026, 10, 29, 9, 5, 7, 0, time.FixedZone("TPE", 8*3600))
	src := newFake(source.Record{"id": int64(1), "number": "00123", "status": "cancelled", "amount": "1250.00", "code": "42",
		"flag": true, "created_at": at, "file": "https://example.com/a.pdf", "secret": "s"})
	g := New("Orders").Source(src).Exportable("")
	g.Column("number", "Number")
	g.Column("status", "Status").Label("", LabelOption{Value: "cancelled", Label: "Cancelled"})
	g.Column("amount", "Amount").Numeric()
	g.Column("code", "Code").Numeric().Display(func(v any, _ source.Record) any { return v })
	g.Column("tags", "Tags").Display(func(_ any, r source.Record) any { return []any{r["status"], "x"} }).
		Label("", LabelOption{Value: "cancelled", Label: "Cancelled"})
	g.Column("flag", "Flag").Label("", LabelOption{Value: "1", Label: "Yes"})
	g.Column("created_at", "Created")
	g.Column("when", "When").ExportUsing(func(any, source.Record) any { return at })
	g.Column("list", "List").ExportUsing(func(any, source.Record) any { return []any{"甲", 2, nil} })
	g.Column("file", "File").Downloadable().Display(func(v any, _ source.Record) any {
		return []map[string]any{{"url": v, "name": "A"}}
	})
	g.Column("secret", "Secret").Exportable(false)
	g.Column("later", "Later").Hidden().ExportUsing(func(v any, r source.Record) any { return r["number"].(string) + "!" })
	g.Column("none", "None")

	rows := sheet(t, exportRequest(g, testEnv, "GET", ""))
	want := [][]any{
		{"Number", "Status", "Amount", "Code", "Tags", "Flag", "Created", "When", "List", "File", "Later", "None"},
		{"00123", "Cancelled", 1250.0, "42", "Cancelled, x", "Yes", "2026-10-29T09:05:07+08:00", "2026-10-29 09:05:07", "甲, 2, ", "https://example.com/a.pdf", "00123!"},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("rows\n got %#v\nwant %#v", rows, want)
	}
	// The separator is the locale's.
	env := testEnv
	env.Locale = "zh_TW"
	if rows := sheet(t, exportRequest(g, env, "GET", "")); rows[1][4] != "Cancelled、x" {
		t.Errorf("zh_TW tags %v", rows[1][4])
	}
}

func TestExportInterruptedRow(t *testing.T) {
	// A value a cell cannot hold on a later row ends the file with the notice.
	src := exportOrders(3)
	g := exportGrid(src)
	g.Column("check", "Check").ExportUsing(func(_ any, r source.Record) any {
		if r["id"] == int64(2) {
			return struct{}{}
		}
		return "ok"
	})
	var logs bytes.Buffer
	env := testEnv
	env.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	rows := sheet(t, exportRequest(g, env, "GET", ""))
	notice := "Export interrupted: the file has only the rows before the error. Export again, or contact an administrator."
	want := [][]any{{"Number", "Status", "Amount", "Check"}, {"BR0001", "Paid", 10.0, "ok"}, {notice}}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("rows %v", rows)
	}
	if !strings.Contains(logs.String(), "check") || !strings.Contains(logs.String(), "level=ERROR") {
		t.Errorf("log %s", logs.String())
	}

	// So does a source failing on a later chunk.
	big := exportOrders(600)
	big.queryErr = func(q source.Query) error {
		if q.Offset > 0 {
			return errors.New("connection reset")
		}
		return nil
	}
	logs.Reset()
	rows = sheet(t, exportRequest(exportGrid(big), env, "GET", ""))
	if len(rows) != 502 || !reflect.DeepEqual(rows[501], []any{notice}) {
		t.Errorf("%d rows, last %v", len(rows), rows[len(rows)-1])
	}
	if !strings.Contains(logs.String(), "connection reset") {
		t.Errorf("log %s", logs.String())
	}
}

func TestExportEarlyErrorsAre500(t *testing.T) {
	env := testEnv
	env.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	src := exportOrders(3)
	src.queryErr = func(source.Query) error { return errors.New("db down") }
	for _, scope := range []string{"all", "page", "selected&ids[]=1"} {
		w := exportRequest(exportGrid(src), env, "GET", "export_scope="+scope)
		if w.Code != 500 || w.Header().Get("Content-Disposition") != "" {
			t.Errorf("%s: %d %v", scope, w.Code, w.Header())
			continue
		}
		body := decodeBody(t, w)
		contract.Assert(t, body, "ErrorResponse")
	}
	// A first row whose value no cell can hold fails before the download starts.
	g := exportGrid(exportOrders(3))
	g.Column("self", "Self").ExportUsing(func(_ any, r source.Record) any { return r })
	if w := exportRequest(g, env, "GET", "export_scope=page"); w.Code != 500 || w.Header().Get("Content-Disposition") != "" {
		t.Errorf("first row: %d", w.Code)
	}
}

func TestExportHead(t *testing.T) {
	src := exportOrders(3)
	w := exportRequest(exportGrid(src), testEnv, "HEAD", "")
	if w.Code != 200 || w.Body.Len() != 0 || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment; ") {
		t.Errorf("%d %d %v", w.Code, w.Body.Len(), w.Header())
	}
}

func TestExportEmpty(t *testing.T) {
	rows := sheet(t, exportRequest(exportGrid(newFake()), testEnv, "GET", ""))
	if !reflect.DeepEqual(rows, [][]any{{"Number", "Status", "Amount"}}) {
		t.Errorf("rows %v", rows)
	}
}

type exportStatus string

func TestExportNamedStringType(t *testing.T) {
	g := exportGrid(exportOrders(2))
	g.Column("kind", "Kind").ExportUsing(func(any, source.Record) any { return exportStatus("x") })
	rows := sheet(t, exportRequest(g, testEnv, "GET", ""))
	if len(rows) != 3 || rows[1][3] != "x" || rows[2][3] != "x" {
		t.Errorf("rows %v", rows)
	}
}

// refusingSheet is an xlsx.Writer whose nth data row is refused as a cell no sheet can hold.
type refusingSheet struct {
	*xlsx.Writer
	n, rows int
}

func (s *refusingSheet) Row(cells []any) error {
	if s.rows++; s.rows == s.n {
		return fmt.Errorf("%w: test", xlsx.ErrCell)
	}
	return s.Writer.Row(cells)
}

// A value the writer refuses mid-stream ends the file with the notice; the workbook is still
// closed and valid.
func TestExportRefusedCellEndsWithNotice(t *testing.T) {
	src := exportOrders(3)
	g := exportGrid(src)
	var logs, buf bytes.Buffer
	env := testEnv
	env.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	x, err := xlsx.NewWriter(&buf, "Sheet1")
	if err != nil {
		t.Fatal(err)
	}
	cols := g.exportColumns()
	read := g.chunkReader(g.correct(g.ParseState(nil)), nil)
	batch, _ := read(context.Background())
	first, _ := exportCells("en", cols, batch[0])
	g.writeSheet(context.Background(), env, "/admin/orders/_brume/export", &refusingSheet{Writer: x, n: 2}, cols, read, batch, first)
	rows := readSheet(t, buf.Bytes())
	notice := "Export interrupted: the file has only the rows before the error. Export again, or contact an administrator."
	if want := [][]any{{"Number", "Status", "Amount"}, {"BR0001", "Paid", 10.0}, {notice}}; !reflect.DeepEqual(rows, want) {
		t.Errorf("rows %v", rows)
	}
	if !strings.Contains(logs.String(), "interrupted") {
		t.Errorf("log %s", logs.String())
	}
}
