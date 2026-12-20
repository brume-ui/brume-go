// Command brume-make emits a resource to stdout. Fields are explicitly
// listed so new database columns cannot silently become writable.
package main

import (
	"flag"
	"fmt"
	"go/format"
	"go/token"
	"io"
	"os"
	"strconv"
	"strings"
)

func generate(pkg, name string, fields []string) ([]byte, error) {
	return generateResource(pkg, name, fields, nil)
}
func generateResource(pkg, name string, fields []string, with features) ([]byte, error) {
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
		label := with.fieldLabel(field)
		fmt.Fprintf(&columns, "g.Column(%q,%s)\n", field, label)
		fmt.Fprintf(&inputs, "f.%s(%q,%s)%s\n", method, field, label, rules)
	}
	receiver, req, extra := "", "_", ""
	if with["locale"] || with["action"] {
		receiver, req = "r ", "req"
	}
	if with["locale"] {
		extra = "; Locale func(*http.Request) string"
	}
	if with["action"] {
		columns.WriteString("r.registerAction(req,g)\n")
	}
	return format.Source([]byte(fmt.Sprintf(`package %s
import(
"net/http"
"github.com/brume-ui/brume-go/form"
"github.com/brume-ui/brume-go/grid"
"github.com/brume-ui/brume-go/source"
)
type %s struct{ Open func(*http.Request) source.DataSource%s }
func (r %s)Source(req *http.Request)source.DataSource{return r.Open(req)}
func (%s)Grid(%s *http.Request,g *grid.Grid)error{
%s
return nil
}
func (%s)Form(%s *http.Request,f *form.Form)error{
%s
return nil
}
`, pkg, name, extra, name, receiver+name, req, columns.String(), receiver+name, req, inputs.String())))
}
func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
}

func run(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("brume-make", flag.ContinueOnError)
	dir := flags.String("out", "", "relative destination for scaffold preview")
	parts := flags.String("with", "", "optional model,show,locale,seed,action")
	apply := flags.Bool("apply", false, "create missing files after checking the entire plan")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() < 3 {
		return fmt.Errorf("usage: brume-make [-out admin [-with model,show,locale,seed,action] [-apply]] admin Products name:text price:number")
	}
	pkg, name := flags.Arg(0), flags.Arg(1)
	fields := flags.Args()[2:]
	if len(fields) == 3 && strings.HasPrefix(fields[0], "-") {
		var err error
		fields, err = inspect(fields[0], fields[1], fields[2])
		if err != nil {
			return err
		}
	}
	if *dir == "" {
		if flags.NFlag() != 0 {
			return fmt.Errorf("scaffold options require -out")
		}
		b, err := generate(pkg, name, fields)
		if err != nil {
			return err
		}
		_, err = out.Write(b)
		return err
	}
	files, err := scaffold(pkg, name, fields, *parts)
	if err != nil {
		return err
	}
	return plan(*dir, files, *apply, out)
}
