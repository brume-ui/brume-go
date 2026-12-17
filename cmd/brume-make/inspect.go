package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os/exec"
	"reflect"
	"regexp"
	"strings"
)

var capital = regexp.MustCompile("([a-z0-9])([A-Z])")
var length = regexp.MustCompile("^(?:varchar|character varying|char)\\(([1-9][0-9]{0,5})\\)$")

func infer(name, typ string, required, unique bool) string {
	lower := strings.ToLower(name)
	if regexp.MustCompile("(^id$|password|secret|token|credential|salt|_at$|^is_admin$|^role$)").MatchString(lower) {
		return ""
	}
	t := strings.ToLower(typ)
	kind := "text"
	switch {
	case strings.Contains(t, "bool"):
		kind = "bool"
	case regexp.MustCompile("^(u?int|float|real|decimal|numeric|double|smallint|bigint)").MatchString(t):
		kind = "number"
	case t == "date":
		kind = "date"
	case t == "string" || t == "text" || length.MatchString(t):
		if lower == "email" {
			kind = "email"
		}
	default:
		return ""
	}
	s := name + ":" + kind
	if required && kind != "bool" {
		s += ":required"
	}
	if unique {
		s += ":unique"
	}
	if m := length.FindStringSubmatch(t); m != nil {
		s += ":max=" + m[1]
	}
	return s
}
func inspect(mode, file, target string) ([]string, error) {
	var specs []string
	add := func(s string) {
		if s != "" {
			specs = append(specs, s)
		}
	}
	if !token.IsIdentifier(target) {
		return nil, fmt.Errorf("invalid name")
	}
	switch mode {
	case "-sqlite":
		data, err := exec.Command("sqlite3", "-readonly", "-json", file, "PRAGMA table_info('"+target+"')").Output()
		if err != nil {
			return nil, err
		}
		var cols []struct {
			Name, Type  string
			Notnull, Pk int
			Default     *string `json:"dflt_value"`
		}
		if err = json.Unmarshal(data, &cols); err != nil {
			return nil, err
		}
		for _, c := range cols {
			if c.Pk == 0 {
				add(infer(c.Name, c.Type, c.Notnull != 0 && c.Default == nil, false))
			}
		}
	case "-model":
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			return nil, err
		}
		obj := f.Scope.Lookup(target)
		if obj == nil || obj.Kind != ast.Typ {
			return nil, fmt.Errorf("missing type %s", target)
		}
		st, ok := obj.Decl.(*ast.TypeSpec).Type.(*ast.StructType)
		if !ok {
			return nil, fmt.Errorf("expected struct")
		}
		for _, field := range st.Fields.List {
			typ := field.Type
			if ptr, ok := typ.(*ast.StarExpr); ok {
				typ = ptr.X
			}
			id, ok := typ.(*ast.Ident)
			if !ok {
				continue
			}
			tags := map[string]string{}
			if field.Tag != nil {
				for _, part := range strings.Split(reflect.StructTag(strings.Trim(field.Tag.Value, "`")).Get("gorm"), ";") {
					k, v, _ := strings.Cut(part, ":")
					tags[strings.ToLower(k)] = v
				}
			}
			has := func(key string) bool { _, ok := tags[key]; return ok }
			if has("-") || has("primarykey") || has("->") || has("autoincrement") || has("<-") {
				continue
			}
			for _, n := range field.Names {
				if !n.IsExported() {
					continue
				}
				name := strings.ToLower(capital.ReplaceAllString(n.Name, "${1}_${2}"))
				if has("column") {
					name = tags["column"]
				}
				t := id.Name
				if has("size") && t == "string" {
					t = "varchar(" + tags["size"] + ")"
				}
				add(infer(name, t, has("not null") && !has("default"), has("unique") || has("uniqueindex") && tags["uniqueindex"] == ""))
			}
		}
	default:
		return nil, fmt.Errorf("unknown input %s", mode)
	}
	if len(specs) == 0 {
		return nil, fmt.Errorf("no editable columns")
	}
	return specs, nil
}
