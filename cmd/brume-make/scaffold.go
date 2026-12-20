package main

import (
	"fmt"
	"go/format"
	"go/token"
	"strconv"
	"strings"
)

type features map[string]bool

func (f features) fieldLabel(key string) string {
	return f.label(key, strings.ReplaceAll(key, "_", " "))
}
func (f features) label(key, fallback string) string {
	if f["locale"] {
		return fmt.Sprintf("r.label(req,%q,%q)", key, fallback)
	}
	return strconv.Quote(fallback)
}

// Scaffold names are used for exported Go identifiers and portable filenames.
func scaffold(pkg, name string, fields []string, options string) (map[string][]byte, error) {
	if !metadataIdentifier.MatchString(name) || !token.IsExported(name) {
		return nil, fmt.Errorf("use an exported ASCII resource name")
	}
	with := features{}
	if options != "" {
		for _, key := range strings.Split(options, ",") {
			switch key {
			case "model", "show", "locale", "seed", "action":
			default:
				return nil, fmt.Errorf("unknown scaffold option %q", key)
			}
			if with[key] {
				return nil, fmt.Errorf("duplicate scaffold option %q", key)
			}
			with[key] = true
		}
	}
	b, err := generateResource(pkg, name, fields, with)
	if err != nil {
		return nil, err
	}
	stem := strings.ToLower(name) + "_"
	result := map[string][]byte{stem + "resource.go": b}
	var members, record, cards, labels, values strings.Builder
	used := map[string]bool{"Record": true}
	for _, spec := range fields {
		parts := strings.Split(spec, ":")
		field, kind := parts[0], parts[1]
		if !metadataIdentifier.MatchString(field) {
			return nil, fmt.Errorf("scaffold requires ASCII field names")
		}
		var member string
		for _, word := range strings.Split(field, "_") {
			if word != "" {
				member += strings.ToUpper(word[:1]) + word[1:]
			}
		}
		if with["model"] && (!token.IsExported(member) || used[member]) {
			return nil, fmt.Errorf("invalid or duplicate model member %q", member)
		}
		used[member] = true
		typ, sample := "string", strconv.Quote("Sample")
		switch kind {
		case "number":
			typ, sample = "float64", "1"
		case "bool":
			typ, sample = "bool", "true"
		case "email":
			sample = strconv.Quote("demo@example.org")
		case "date":
			sample = strconv.Quote("2026-01-01")
		case "datetime":
			sample = strconv.Quote("2026-01-01 12:00:00")
		case "time":
			sample = strconv.Quote("12:00:00")
		}
		for _, rule := range parts[2:] {
			if strings.HasPrefix(rule, "max=") && (kind == "text" || kind == "textarea") {
				n, _ := strconv.Atoi(rule[4:])
				sample = strconv.Quote("Sample"[:min(6, n)])
			}
		}
		fmt.Fprintf(&members, "%s %s `json:%q`\n", member, typ, field)
		fmt.Fprintf(&record, "%q:m.%s,\n", field, member)
		fmt.Fprintf(&values, "%q:%s,\n", field, sample)
		fmt.Fprintf(&cards, "page.Card(%s,page.Text(fmt.Sprint(row[%q]))),\n", with.fieldLabel(field), field)
		label := map[string]string{"name": "名稱", "price": "價格", "email": "電子郵件", "qty": "數量", "active": "啟用", "title": "標題"}[field]
		if label == "" {
			label = strings.ReplaceAll(field, "_", " ")
		}
		fmt.Fprintf(&labels, "%q:%q,\n", field, label)
	}
	bodies := map[string]string{
		"model": fmt.Sprintf(`import "github.com/brume-ui/brume-go/source"
 type %[1]sModel struct{
 %[2]s
 }
 func(m %[1]sModel)Record() source.Record{return source.Record{
%[3]s}}
 `, name, members.String(), record.String()),
		"seed": fmt.Sprintf(`import (
 "context"
 "github.com/brume-ui/brume-go/source"
 )
 // Seed%s inserts one sample into an empty development source.
 func Seed%s(ctx context.Context,src source.DataSource)(string,error){
 rows,err:=src.Query(ctx,source.Query{Limit:1})
 if err!=nil || len(rows.Rows)>0{return "",err}
 return src.Create(ctx,source.Record{
%s})
 }
 `, name, name, values.String()),
		"show": fmt.Sprintf(`import (
 "fmt"
 "net/http"
 "github.com/brume-ui/brume-go"
 "github.com/brume-ui/brume-go/page"
 "github.com/brume-ui/brume-go/source"
 )
 func(r %s)Show(req *http.Request,row source.Record)(brume.PageNode,error){
 return brume.CustomPage(%s,
%s),nil
 }`, name, with.label("@details", "Details"), cards.String()),
		"locale": fmt.Sprintf(`import "net/http"
 func(r %s)label(req *http.Request,key,fallback string)string{
 if r.Locale!=nil{
 switch r.Locale(req){
 case "zh_TW","zh-TW":
 labels:=map[string]string{
"@details":"詳細資料",
"@inspect":"查看編號",
%s}
 if text,ok:=labels[key];ok{return text}
 }
 }
 return fallback
 }`, name, labels.String()),
		"action": fmt.Sprintf(`import (
 "context"
 "net/http"
 "github.com/brume-ui/brume-go/grid"
 )
 func(r %s)registerAction(req *http.Request,g *grid.Grid){
 label:=%s
 g.RowAction("inspect",label).Permission("view").Handle(func(_ context.Context,c *grid.ActionCall)(*grid.Feedback,error){
 return grid.Toast("success",label+" #"+c.Keys[0]),nil
 })
 }`, name, with.label("@inspect", "Inspect ID")),
	}
	for key := range with {
		raw := "package " + pkg + "\n" + bodies[key]
		file, err := format.Source([]byte(raw))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		result[stem+key+".go"] = file
	}
	return result, nil
}
