package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"strings"
)

var capital = regexp.MustCompile("([a-z0-9])([A-Z])")
var length = regexp.MustCompile(`^(?:varchar|character varying|char)\(([1-9][0-9]{0,5})\)$`)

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
	case t == "timestamp" || t == "datetime" || t == "timestamp without time zone" || t == "time.time":
		kind = "datetime"
	case t == "time":
		kind = "time"
	case t == "date":
		kind = "date"
	case t == "varchar" || t == "character varying" || t == "string" || t == "text" || length.MatchString(t):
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
	case "-postgres", "-mysql", "-live-postgres", "-live-mysql":
		// Accept metadata exported from information_schema, without passing credentials to the CLI.
		var data []byte
		var err error
		if strings.HasPrefix(mode, "-live-") {
			data, err = liveColumns(mode, file, target)
		} else {
			data, err = os.ReadFile(file)
		}
		if err != nil {
			return nil, err
		}
		var cols []struct {
			Table     string `json:"table_name"`
			Name      string `json:"column_name"`
			Type      string `json:"data_type"`
			Nullable  string `json:"is_nullable"`
			Default   any    `json:"column_default"`
			Width     int    `json:"character_maximum_length"`
			Extra     string `json:"extra"`
			Generated string `json:"is_generated"`
			Key       string `json:"column_key"`
			Identity  string `json:"is_identity"`
		}
		if err = json.Unmarshal(data, &cols); err != nil {
			return nil, err
		}
		for _, c := range cols {
			if c.Table != target || c.Key == "PRI" || c.Identity == "YES" || c.Generated == "ALWAYS" || strings.Contains(strings.ToLower(c.Extra), "generated") || strings.Contains(c.Extra, "auto_increment") || !token.IsIdentifier(c.Name) {
				continue
			}
			if (c.Type == "varchar" || c.Type == "character varying") && c.Width > 0 && c.Width < 1000000 {
				c.Type = fmt.Sprintf("varchar(%d)", c.Width)
			}
			add(infer(c.Name, c.Type, c.Nullable == "NO" && c.Default == nil, c.Key == "UNI"))
		}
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
			var fieldType string
			switch expr := typ.(type) {
			case *ast.Ident:
				fieldType = expr.Name
			case *ast.SelectorExpr:
				if name, ok := expr.X.(*ast.Ident); ok && name.Name == "time" && expr.Sel.Name == "Time" {
					fieldType = "time.Time"
				}
			default:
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
				t := fieldType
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

// liveColumns accepts identifiers only. Credentials stay in native client configuration.
func liveColumns(mode, schema, table string) ([]byte, error) {
	valid := regexp.MustCompile("^[A-Za-z_][A-Za-z_0-9]*$")
	if !valid.MatchString(schema) || !valid.MatchString(table) {
		return nil, fmt.Errorf("invalid metadata identifier")
	}
	where := fmt.Sprintf(" FROM information_schema.columns WHERE table_schema='%s' AND table_name='%s'", schema, table)
	if mode == "-live-postgres" {
		return exec.Command("psql", "-X", "-w", "-At", "-v", "ON_ERROR_STOP=1", "-c", "SELECT json_agg(c ORDER BY ordinal_position) FROM (SELECT table_name,column_name,data_type,is_nullable,column_default,character_maximum_length,is_generated,is_identity,ordinal_position"+where+") c").Output()
	}
	rows, err := exec.Command("mysql", "--batch", "--skip-column-names", "--raw", "-e", "SELECT JSON_OBJECT('table_name',table_name,'column_name',column_name,'data_type',data_type,'is_nullable',is_nullable,'column_default',column_default,'character_maximum_length',character_maximum_length,'extra',extra,'column_key',column_key)"+where+" ORDER BY ordinal_position").Output()
	return []byte("[" + strings.ReplaceAll(strings.TrimSpace(string(rows)), "\n", ",") + "]"), err
}
