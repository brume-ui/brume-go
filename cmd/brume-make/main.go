// Command brume-make emits a resource to stdout. Fields are explicitly
// listed so new database columns cannot silently become writable.
package main

import (
	"fmt"
	"go/format"
	"go/token"
	"os"
	"strconv"
	"strings"
)

func generate(pkg, name string, fields []string) ([]byte, error) {
	valid := func(s string) bool { return token.IsIdentifier(s) && s != "_" }
	if !valid(pkg) || !valid(name) || len(fields) == 0 {
		return nil, fmt.Errorf("supply a package, resource name and fields")
	}
	var columns, inputs strings.Builder
	seen := map[string]bool{}
	types := map[string]string{"text": "Text", "number": "Number", "email": "Email", "bool": "Switch", "date": "Date", "datetime": "Datetime", "time": "Time", "textarea": "Textarea"}
	for _, spec := range fields {
		field, kind, _ := strings.Cut(spec, ":")
		parts := strings.Split(kind, ":")
		method := types[parts[0]]
		rules := ""
		for _, r := range parts[1:] {
			switch r {
			case "required":
				rules += ".Required()"
			case "unique":
				rules += ".Unique()"
			default:
				n, e := strconv.Atoi(strings.TrimPrefix(r, "max="))
				if !strings.HasPrefix(r, "max=") || e != nil || n < 1 || n > 999999 {
					return nil, fmt.Errorf("invalid validation rule")
				}
				rules += fmt.Sprintf(".MaxLength(%d)", n)
			}
		}
		if !valid(field) || field == "id" || seen[field] || method == "" || strings.HasPrefix(field, "__") || field == "constructor" || field == "prototype" || field == "_brume" {
			return nil, fmt.Errorf("invalid or duplicate field %q", spec)
		}
		seen[field] = true
		label := strings.ReplaceAll(field, "_", " ")
		fmt.Fprintf(&columns, "g.Column(%q,%q)\n", field, label)
		fmt.Fprintf(&inputs, "f.%s(%q,%q)%s\n", method, field, label, rules)
	}
	return format.Source([]byte(fmt.Sprintf(`package %s
import(
"net/http"
"github.com/brume-ui/brume-go/form"
"github.com/brume-ui/brume-go/grid"
"github.com/brume-ui/brume-go/source"
)
type %s struct{ Open func(*http.Request) source.DataSource }
func (r %s)Source(req *http.Request)source.DataSource{return r.Open(req)}
func (%s)Grid(_ *http.Request,g *grid.Grid)error{
%s
return nil
}
func (%s)Form(_ *http.Request,f *form.Form)error{
%s
return nil
}
`, pkg, name, name, name, columns.String(), name, inputs.String())))
}
func main() {
	if len(os.Args) < 4 {
		fmt.Fprintln(os.Stderr, "usage: brume-make admin Products name:text price:number")
		os.Exit(2)
	}
	fields := os.Args[3:]
	if len(fields) == 3 && strings.HasPrefix(fields[0], "-") {
		var err error
		fields, err = inspect(fields[0], fields[1], fields[2])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	}
	b, err := generate(os.Args[1], os.Args[2], fields)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if _, err = os.Stdout.Write(b); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
