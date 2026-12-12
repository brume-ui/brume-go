package xlsx

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"math"
	"reflect"
	"strings"
	"testing"
)

// cell is a cell read back: its reference, type, style and value (the inline text or <v>).
type cell struct {
	Ref, Type, Style, Value string
	Formula                 bool
}

// readBack unzips a workbook, checks every part is well-formed XML and returns the parts and
// the sheet's rows.
func readBack(t *testing.T, b []byte) (map[string][]byte, [][]cell) {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatalf("not a zip: %v", err)
	}
	parts := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		parts[f.Name] = data
		dec := xml.NewDecoder(bytes.NewReader(data))
		for {
			if _, err := dec.Token(); err == io.EOF {
				break
			} else if err != nil {
				t.Fatalf("%s is not well-formed: %v", f.Name, err)
			}
		}
	}
	var sheet struct {
		Rows []struct {
			R     string `xml:"r,attr"`
			Cells []struct {
				R  string `xml:"r,attr"`
				T  string `xml:"t,attr"`
				S  string `xml:"s,attr"`
				V  string `xml:"v"`
				IS struct {
					T string `xml:"t"`
				} `xml:"is"`
				F *struct{} `xml:"f"`
			} `xml:"c"`
		} `xml:"sheetData>row"`
	}
	if err := xml.Unmarshal(parts["xl/worksheets/sheet1.xml"], &sheet); err != nil {
		t.Fatalf("sheet: %v", err)
	}
	var rows [][]cell
	for _, r := range sheet.Rows {
		var cells []cell
		for _, c := range r.Cells {
			v := c.V
			if c.T == "inlineStr" {
				v = c.IS.T
			}
			cells = append(cells, cell{Ref: c.R, Type: c.T, Style: c.S, Value: v, Formula: c.F != nil})
		}
		rows = append(rows, cells)
	}
	return parts, rows
}

func write(t *testing.T, header []string, rows ...[]any) []byte {
	t.Helper()
	var buf bytes.Buffer
	x, err := NewWriter(&buf, "Sheet1")
	if err != nil {
		t.Fatal(err)
	}
	if header != nil {
		if err := x.Header(header); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range rows {
		if err := x.Row(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := x.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestWorkbookOpensAsZipWithParts(t *testing.T) {
	b := write(t, []string{"訂單編號", "金額", "備註"},
		[]any{"BR0001", 10, " 前後空白 "},
		[]any{"BR0002", 12.5, nil},
		[]any{"<&>\"'", int64(-3), true, uint8(7), float32(1.5), json.Number("42")},
	)
	parts, rows := readBack(t, b)
	for _, name := range []string{"[Content_Types].xml", "_rels/.rels", "xl/workbook.xml", "xl/_rels/workbook.xml.rels", "xl/styles.xml", "xl/worksheets/sheet1.xml"} {
		if _, ok := parts[name]; !ok {
			t.Errorf("missing part %s", name)
		}
	}
	if len(parts) != 6 {
		t.Errorf("parts %d", len(parts))
	}
	// Each part the package names is declared with its content type.
	ct := string(parts["[Content_Types].xml"])
	for _, want := range []string{`PartName="/xl/workbook.xml"`, `PartName="/xl/worksheets/sheet1.xml"`, `PartName="/xl/styles.xml"`, `Extension="rels"`} {
		if !strings.Contains(ct, want) {
			t.Errorf("content types lack %s", want)
		}
	}
	if !strings.Contains(string(parts["xl/workbook.xml"]), `name="Sheet1"`) {
		t.Errorf("workbook %s", parts["xl/workbook.xml"])
	}
	// One bold font among the styles; the header cells use the xf that applies it.
	styles := string(parts["xl/styles.xml"])
	if strings.Count(styles, "<b/>") != 1 {
		t.Errorf("styles %s", styles)
	}

	want := [][]cell{
		{{"A1", "inlineStr", "1", "訂單編號", false}, {"B1", "inlineStr", "1", "金額", false}, {"C1", "inlineStr", "1", "備註", false}},
		{{"A2", "inlineStr", "", "BR0001", false}, {"B2", "", "", "10", false}, {"C2", "inlineStr", "", " 前後空白 ", false}},
		{{"A3", "inlineStr", "", "BR0002", false}, {"B3", "", "", "12.5", false}},
		{{"A4", "inlineStr", "", "<&>\"'", false}, {"B4", "", "", "-3", false}, {"C4", "b", "", "1", false},
			{"D4", "", "", "7", false}, {"E4", "", "", "1.5", false}, {"F4", "", "", "42", false}},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("rows\n got %v\nwant %v", rows, want)
	}
}

func TestStringsAreNeverFormulas(t *testing.T) {
	texts := []any{"=1+1", "+1", "-1", "@x", "\t=1+1", "=HYPERLINK(\"http://evil.example\",\"x\")"}
	b := write(t, nil, texts)
	parts, rows := readBack(t, b)
	if bytes.Contains(parts["xl/worksheets/sheet1.xml"], []byte("<f")) {
		t.Errorf("a formula element: %s", parts["xl/worksheets/sheet1.xml"])
	}
	for i, c := range rows[0] {
		if c.Type != "inlineStr" || c.Value != texts[i] || c.Formula {
			t.Errorf("cell %d: %+v", i, c)
		}
	}
}

func TestInvalidXMLCharactersAreStripped(t *testing.T) {
	b := write(t, []string{"a\x00b"}, []any{"x\x01y\x1Fz￾w\x7F", "tab\tline\ncr\r", "bad\xffutf8"})
	_, rows := readBack(t, b)
	if rows[0][0].Value != "ab" {
		t.Errorf("header %q", rows[0][0].Value)
	}
	// \x7F is allowed in XML 1.0; tab, newline and carriage return survive (escaped).
	if got := []string{rows[1][0].Value, rows[1][1].Value, rows[1][2].Value}; !reflect.DeepEqual(got, []string{"xyzw\x7F", "tab\tline\ncr\r", "badutf8"}) {
		t.Errorf("cells %q", got)
	}
}

func TestEmptyValuesWriteNoCell(t *testing.T) {
	_, rows := readBack(t, write(t, nil, []any{nil, "", "x"}, []any{}))
	if len(rows) != 2 || !reflect.DeepEqual(rows[0], []cell{{"C1", "inlineStr", "", "x", false}}) || rows[1] != nil {
		t.Errorf("rows %v", rows)
	}
}

func TestColumnLetters(t *testing.T) {
	for n, want := range map[int]string{0: "A", 25: "Z", 26: "AA", 51: "AZ", 52: "BA", 701: "ZZ", 702: "AAA"} {
		if got := column(n); got != want {
			t.Errorf("column(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestRefusals(t *testing.T) {
	for _, name := range []string{"", "a/b", "a[b]", "a:b", "a*b", "a?b", `a\b`, "'a", "a'", strings.Repeat("字", 32)} {
		if _, err := NewWriter(io.Discard, name); err == nil {
			t.Errorf("sheet name %q accepted", name)
		}
	}
	x, err := NewWriter(io.Discard, strings.Repeat("字", 31))
	if err != nil {
		t.Fatal(err)
	}
	if err := x.Row([]any{struct{}{}}); err == nil {
		t.Error("a struct cell accepted")
	}
	if err := x.Row([]any{math.NaN()}); err == nil {
		t.Error("NaN accepted")
	}
	if err := x.Row([]any{"ok"}); err != nil {
		t.Fatal(err)
	}
	if err := x.Header([]string{"late"}); err == nil {
		t.Error("a header after a row accepted")
	}
	if err := x.Close(); err != nil {
		t.Fatal(err)
	}
	if err := x.Row([]any{"x"}); err == nil {
		t.Error("a row after Close accepted")
	}
}

// failWriter fails every write after n bytes.
type failWriter struct{ n int }

func (f *failWriter) Write(p []byte) (int, error) {
	if f.n -= len(p); f.n < 0 {
		return 0, io.ErrClosedPipe
	}
	return len(p), nil
}

func TestWriteErrorsSurface(t *testing.T) {
	fw := &failWriter{n: 1 << 20}
	x, err := NewWriter(fw, "Sheet1")
	if err != nil {
		t.Fatal(err)
	}
	if err := x.Header([]string{"a"}); err != nil {
		t.Fatal(err)
	}
	fw.n = 0
	var got error
	for i := 0; i < 10000 && got == nil; i++ {
		got = x.Row([]any{strings.Repeat("x", 100), i})
	}
	if got == nil {
		got = x.Close()
	}
	if got == nil {
		t.Error("a failing writer never surfaced an error")
	}
}

type status string
type flag bool

func TestNamedStringAndBoolTypes(t *testing.T) {
	_, rows := readBack(t, write(t, nil, []any{status("x"), flag(true), status("")}))
	if want := []cell{{"A1", "inlineStr", "", "x", false}, {"B1", "b", "", "1", false}}; !reflect.DeepEqual(rows[0], want) {
		t.Errorf("row %v", rows[0])
	}
}

// A refused value is ErrCell and leaves the writer usable; only write failures stick.
func TestRefusedCellIsErrCellAndNotSticky(t *testing.T) {
	var buf bytes.Buffer
	x, err := NewWriter(&buf, "Sheet1")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []any{struct{}{}, math.Inf(1)} {
		if err := x.Row([]any{"a", v}); !errors.Is(err, ErrCell) {
			t.Errorf("%v: %v", v, err)
		}
	}
	if err := x.Row([]any{"after"}); err != nil {
		t.Fatal(err)
	}
	if err := x.Close(); err != nil {
		t.Fatal(err)
	}
	_, rows := readBack(t, buf.Bytes())
	if len(rows) != 1 || rows[0][0].Value != "after" || rows[0][0].Ref != "A1" {
		t.Errorf("rows %v", rows)
	}
}
