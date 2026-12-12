// Package xlsx writes a minimal Office Open XML workbook (.xlsx) with one sheet, streamed row by
// row: the fixed parts are written first, then the sheet XML as rows arrive. Strings are always
// inline strings, never formulas, so a cell such as "=1+1" stays text.
package xlsx

import (
	"archive/zip"
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ErrCell is wrapped by the error Row returns for a value no cell can hold. Such a row is not
// written and the workbook stays usable; any other error is a write failure, which sticks.
var ErrCell = errors.New("xlsx: a cell cannot hold this value")

// Writer writes one workbook to an io.Writer. It is not safe for concurrent use.
type Writer struct {
	zw     *zip.Writer
	sheet  *bufio.Writer
	rows   int
	closed bool
	err    error // the first write error; every later call returns it
}

// NewWriter starts a workbook whose only sheet is named sheetName (1 to 31 characters, none of
// / \ ? * : [ ], not starting or ending with '), and writes its fixed parts to w.
func NewWriter(w io.Writer, sheetName string) (*Writer, error) {
	if err := checkSheetName(sheetName); err != nil {
		return nil, err
	}
	zw := zip.NewWriter(w)
	parts := []struct{ name, body string }{
		{"[Content_Types].xml", contentTypes},
		{"_rels/.rels", rootRels},
		{"xl/workbook.xml", fmt.Sprintf(workbook, escape(sheetName, true))},
		{"xl/_rels/workbook.xml.rels", workbookRels},
		{"xl/styles.xml", styles},
	}
	for _, p := range parts {
		f, err := zw.Create(p.name)
		if err == nil {
			_, err = io.WriteString(f, p.body)
		}
		if err != nil {
			return nil, err
		}
	}
	f, err := zw.Create("xl/worksheets/sheet1.xml")
	if err != nil {
		return nil, err
	}
	x := &Writer{zw: zw, sheet: bufio.NewWriter(f)}
	x.writeString(sheetStart)
	return x, x.err
}

func checkSheetName(name string) error {
	n := utf8.RuneCountInString(name)
	switch {
	case n == 0 || n > 31:
		return fmt.Errorf("xlsx: a sheet name has 1 to 31 characters, not %d", n)
	case strings.ContainsAny(name, `/\?*:[]`):
		return fmt.Errorf("xlsx: a sheet name cannot contain / \\ ? * : [ or ]: %q", name)
	case strings.HasPrefix(name, "'") || strings.HasSuffix(name, "'"):
		return fmt.Errorf("xlsx: a sheet name cannot start or end with ': %q", name)
	case !utf8.ValidString(name):
		return fmt.Errorf("xlsx: a sheet name must be UTF-8: %q", name)
	}
	return nil
}

// Header writes cells as the first row, in bold. It must come before any Row.
func (x *Writer) Header(cells []string) error {
	if err := x.usable(); err != nil {
		return err
	}
	if x.rows > 0 {
		return errors.New("xlsx: the header must be the first row")
	}
	values := make([]any, len(cells))
	for i, c := range cells {
		values[i] = c
	}
	return x.row(values, true)
}

// Row writes the next row. A string is an inline string (characters XML 1.0 cannot hold are
// dropped); an integer or a finite float a number; a json.Number a number when it reads as one,
// else text; a bool a boolean (named string and bool types alike); nil or "" no cell at all.
// Any other value is an error wrapping ErrCell, and nothing of the row is written.
func (x *Writer) Row(cells []any) error {
	if err := x.usable(); err != nil {
		return err
	}
	return x.row(cells, false)
}

func (x *Writer) usable() error {
	if x.closed {
		return errors.New("xlsx: the workbook is closed")
	}
	return x.err
}

func (x *Writer) row(cells []any, bold bool) error {
	n := x.rows + 1
	var b strings.Builder
	fmt.Fprintf(&b, `<row r="%d">`, n)
	for i, v := range cells {
		if err := writeCell(&b, column(i)+strconv.Itoa(n), v, bold); err != nil {
			return fmt.Errorf("%w: row %d, column %s: %w", ErrCell, n, column(i), err)
		}
	}
	b.WriteString("</row>")
	x.rows = n
	x.writeString(b.String())
	return x.err
}

// writeCell writes one <c>; a nil or "" value writes nothing.
func writeCell(b *strings.Builder, ref string, v any, bold bool) error {
	style := ""
	if bold {
		style = ` s="1"`
	}
	number := func(s string) {
		fmt.Fprintf(b, `<c r="%s"%s><v>%s</v></c>`, ref, style, s)
	}
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		if x == "" {
			return nil
		}
		fmt.Fprintf(b, `<c r="%s"%s t="inlineStr"><is><t xml:space="preserve">%s</t></is></c>`, ref, style, escape(x, false))
		return nil
	case bool:
		val := "0"
		if x {
			val = "1"
		}
		fmt.Fprintf(b, `<c r="%s"%s t="b"><v>%s</v></c>`, ref, style, val)
		return nil
	case json.Number:
		if f, err := strconv.ParseFloat(string(x), 64); err == nil && !math.IsInf(f, 0) {
			number(strconv.FormatFloat(f, 'g', -1, 64))
			return nil
		}
		return writeCell(b, ref, string(x), bold)
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.String, reflect.Bool:
		// A named string or bool type (type Status string) is written as its underlying value.
		if rv.Kind() == reflect.String {
			return writeCell(b, ref, rv.String(), bold)
		}
		return writeCell(b, ref, rv.Bool(), bold)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		number(strconv.FormatInt(rv.Int(), 10))
		return nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		number(strconv.FormatUint(rv.Uint(), 10))
		return nil
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Errorf("%v is not a number a cell can hold", f)
		}
		bits := 64
		if rv.Kind() == reflect.Float32 {
			bits = 32
		}
		number(strconv.FormatFloat(f, 'g', -1, bits))
		return nil
	}
	return fmt.Errorf("a cell holds a string, number, bool or nil, not %T", v)
}

// column is the letters of the zero-based column n: 0 "A", 25 "Z", 26 "AA".
func column(n int) string {
	var s []byte
	for n++; n > 0; n = (n - 1) / 26 {
		s = append([]byte{byte('A' + (n-1)%26)}, s...)
	}
	return string(s)
}

// escape is s as XML character data (or an attribute value), without the characters XML 1.0
// cannot hold and without invalid UTF-8.
func escape(s string, attr bool) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		switch {
		case r == utf8.RuneError && size == 1:
		case r == '&':
			b.WriteString("&amp;")
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r == '"' && attr:
			b.WriteString("&quot;")
		// A raw CR would read back as LF, and a raw tab or LF in an attribute as a space.
		case r == '\r':
			b.WriteString("&#13;")
		case (r == '\t' || r == '\n') && attr:
			fmt.Fprintf(&b, "&#%d;", r)
		case r == '\t' || r == '\n' || r >= 0x20 && r <= 0xD7FF || r >= 0xE000 && r <= 0xFFFD || r >= 0x10000:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (x *Writer) writeString(s string) {
	if x.err == nil {
		_, x.err = x.sheet.WriteString(s)
	}
}

// Close ends the sheet and the workbook. It does not close the underlying writer.
func (x *Writer) Close() error {
	if x.closed {
		return errors.New("xlsx: the workbook is closed")
	}
	x.closed = true
	x.writeString(sheetEnd)
	if x.err == nil {
		x.err = x.sheet.Flush()
	}
	if err := x.zw.Close(); x.err == nil {
		x.err = err
	}
	return x.err
}

const xmlHeader = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"

const contentTypes = xmlHeader + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
	`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
	`<Default Extension="xml" ContentType="application/xml"/>` +
	`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>` +
	`<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>` +
	`<Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>` +
	`</Types>`

const rootRels = xmlHeader + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
	`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>` +
	`</Relationships>`

const workbook = xmlHeader + `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">` +
	`<sheets><sheet name="%s" sheetId="1" r:id="rId1"/></sheets>` +
	`</workbook>`

const workbookRels = xmlHeader + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
	`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>` +
	`<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>` +
	`</Relationships>`

// styles has the default font and one bold font; cell style 1 applies the bold one.
const styles = xmlHeader + `<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
	`<fonts count="2"><font><sz val="11"/><name val="Calibri"/></font><font><b/><sz val="11"/><name val="Calibri"/></font></fonts>` +
	`<fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills>` +
	`<borders count="1"><border><left/><right/><top/><bottom/><diagonal/></border></borders>` +
	`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>` +
	`<cellXfs count="2"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/><xf numFmtId="0" fontId="1" fillId="0" borderId="0" xfId="0" applyFont="1"/></cellXfs>` +
	`<cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles>` +
	`</styleSheet>`

const sheetStart = xmlHeader + `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`

const sheetEnd = `</sheetData></worksheet>`
