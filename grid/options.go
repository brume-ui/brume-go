package grid

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/source"
)

// Remote filter options, brume-laravel's legacy RemoteOptions (B§3.3(b)): the input loads its
// choices from the grid's options endpoint, GET <page>/_brume/options/{filter key}.
const (
	remoteDefaultPerPage = 20
	remoteMaxPerPage     = 50
	remoteMaxValues      = 100
)

// RemoteSelect picks one value from src, searched on the server as the user types (src's Search
// fields, or the label). valueField is the field a choice's value is read from and the filter
// compares ("" for the source's key); labelField the field its label is read from ("" for src's).
// The chip shows the chosen value's label, looked up in src without a record or dependencies.
func (fl *Filter) RemoteSelect(src *source.OptionSource, valueField, labelField string) *Filter {
	return fl.setInput("RemoteSelect", fl.remoteInput("RemoteSelect", "select", src, valueField, labelField))
}

// RemoteMultipleSelect is RemoteSelect choosing several values; only Equal, NotEqual, In and
// NotIn take it.
func (fl *Filter) RemoteMultipleSelect(src *source.OptionSource, valueField, labelField string) *Filter {
	return fl.setInput("RemoteMultipleSelect", fl.remoteInput("RemoteMultipleSelect", "multipleSelect", src, valueField, labelField))
}

func (fl *Filter) remoteInput(method, typ string, src *source.OptionSource, valueField, labelField string) filterInput {
	if src == nil {
		panic(fmt.Sprintf("brume: filter %q: %s needs an option source", fl.key, method))
	}
	return filterInput{typ: typ, remote: src.WithFields(valueField, labelField)}
}

// remote is the option source of the filter keyed key, or nil.
func (f *Filters) remote(key string) *source.OptionSource {
	if fl := f.filter(key); fl != nil {
		return fl.in.remote
	}
	return nil
}

// remoteLabels are the labels of a remote input's chosen values, by value; nil for any other.
func (in filterInput) remoteLabels(ctx context.Context, v any) (map[string]string, error) {
	if in.remote == nil {
		return nil, nil
	}
	var values []string
	for _, s := range anyList(v) {
		values = append(values, s.(string))
	}
	set, err := in.remote.Open(ctx, source.OptionContext{})
	if err != nil {
		return nil, err
	}
	items, err := set.Lookup(ctx, values)
	if err != nil {
		return nil, err
	}
	labels := make(map[string]string, len(items))
	for _, it := range items {
		labels[it.Value] = it.Label
	}
	return labels, nil
}

// serveOptions answers GET <page>/_brume/options/{key} for a remote filter, leniently as
// brume-laravel's RemoteOptions::respond: with value (value=a or value[]=a, blanks dropped, each
// once, at most 100) the choices of those values in the asked order, the missing left out; else
// page q (trimmed) of the search, a page or per_page that is not ^[1-9][0-9]{0,8}$ falling back to
// 1 and 20 and per_page capped at 50. The answer is an OptionsResponse.
func (g *Grid) serveOptions(ctx context.Context, env Env, w http.ResponseWriter, r *http.Request, src *source.OptionSource) {
	query := r.URL.Query()
	set, err := src.Open(ctx, source.OptionContext{})
	if err != nil {
		serverError(env, w, r, "grid options", err)
		return
	}
	if values, ok := remoteValues(query); ok {
		items, err := set.Lookup(ctx, values)
		if err != nil {
			serverError(env, w, r, "grid options", err)
			return
		}
		writeJSON(w, optionsBody(items, 1, max(1, len(values)), false))
		return
	}
	page := lenientPositive(query, "page", 1, 999999)
	perPage := lenientPositive(query, "per_page", remoteDefaultPerPage, remoteMaxPerPage)
	q := ""
	if vals, ok := query["q"]; ok && len(vals) > 0 {
		q = trimSpace(vals[len(vals)-1])
	}
	items, more, err := set.Page(ctx, q, page, perPage)
	if err != nil {
		serverError(env, w, r, "grid options", err)
		return
	}
	writeJSON(w, optionsBody(items, page, perPage, more))
}

// remoteValues are the value parameter's strings (value=a, or value[]=a…), trimmed, blanks
// dropped, each once, at most remoteMaxValues; false when there is no value parameter.
func remoteValues(query url.Values) ([]string, bool) {
	var raw []string
	present := false
	for key, vals := range query {
		if key == "value" || strings.HasPrefix(key, "value[") {
			present = true
			raw = append(raw, vals...)
		}
	}
	if !present {
		return nil, false
	}
	out := []string{}
	for _, v := range raw {
		if v = trimSpace(v); v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out[:min(len(out), remoteMaxValues)], true
}

var positiveParam = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)

// lenientPositive is a plain page or per_page parameter, capped at limit; def when it is absent
// or malformed.
func lenientPositive(query url.Values, name string, def, limit int) int {
	vals := query[name]
	if len(vals) == 0 {
		return def
	}
	s := trimSpace(vals[len(vals)-1])
	if !positiveParam.MatchString(s) {
		return def
	}
	n, _ := strconv.Atoi(s)
	return min(n, limit)
}

func optionsBody(items []source.OptionItem, page, perPage int, more bool) map[string]any {
	data := make([]map[string]any, len(items))
	for i, it := range items {
		data[i] = map[string]any{"value": it.Value, "label": it.Label}
		if it.Depth != nil {
			data[i]["depth"] = *it.Depth
		}
	}
	return map[string]any{"data": data, "pagination": map[string]any{"page": page, "perPage": perPage, "hasMore": more}}
}

// SelectTable opens the remote options in a searchable table.
func (fl *Filter) SelectTable(src *source.OptionSource, valueField, labelField string) *Filter {
	return fl.setInput("SelectTable", fl.remoteInput("SelectTable", "selectTable", src, valueField, labelField))
}

// MultipleSelectTable picks several rows using the same scoped options endpoint.
func (fl *Filter) MultipleSelectTable(src *source.OptionSource, valueField, labelField string) *Filter {
	return fl.setInput("MultipleSelectTable", fl.remoteInput("MultipleSelectTable", "multipleSelectTable", src, valueField, labelField))
}
