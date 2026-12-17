package form

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/internal/phpval"
	"github.com/brume-ui/brume-go/source"
)

// plainTypes are the field types an action form, quick create or upload Extra may hold.
var plainTypes = []string{"text", "textarea", "email", "url", "password", "hidden", "display", "number", "decimal", "currency",
	"date", "datetime", "dateRange", "datetimeRange", "select", "multipleSelect", "radio", "checkbox", "switch", "tags",
	"mobile", "color", "tel", "ip", "icon", "autocomplete", "rate", "slider", "time", "range", "timeRange"}

// Envelope is the protocol's FormPage for mode ("create" or "edit", which must match Record()).
// An error is a stored value the form cannot read (a malformed date, say), which the caller
// answers with a 500; a declaration mistake panics.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) Envelope(env Env, mode string) (map[string]any, error) {
	f.useContext(env.Context)
	out, err := f.envelope(env, mode)
	return out, f.orTreeFailure(err)
}

func (f *Form) envelope(env Env, mode string) (map[string]any, error) {
	r := f.root()
	rec := r.record
	switch {
	case mode != "create" && mode != "edit":
		return nil, fmt.Errorf("brume: form mode %q is neither create nor edit", mode)
	case (mode == "edit") != (rec != nil):
		return nil, fmt.Errorf("brume: form mode %q does not match its record", mode)
	case env.SubmitURL == "" && !r.noSubmit:
		return nil, errors.New("brume: the form has no Env.SubmitURL")
	}
	r.check(true)
	if err := r.useRichText(env); err != nil {
		return nil, err
	}
	if r.captcha != nil && env.CaptchaURL == "" {
		return nil, errNoCaptcha
	}
	edit := mode == "edit"

	nodes, err := nodesSchema(r.nodes, render{locale: env.Locale, rec: rec, edit: edit, optionsURL: env.OptionsURL, logger: env.Logger, mapSettings: env.Map, geocodeURL: env.GeocodeURL, captchaURL: env.CaptchaURL})
	if err != nil {
		return nil, err
	}
	snap := r.newSnapshot(rec, env)
	values, err := snap.values()
	if err != nil {
		return nil, err
	}
	formID := env.FormID
	if formID == "" {
		if slices.ContainsFunc(r.fields, func(fld *Field) bool { return fld.typ == "upload" }) {
			panic("brume: Configure Env.FormID with a stable identity before using uploads.")
		}
		if slices.ContainsFunc(r.declarations(), func(d declared) bool { return d.fld.isEditor() && d.fld.images.on }) {
			// Form::toSchema: an editor with images on, at any depth, needs the id its image
			// directory and upload endpoint use.
			panic("brume: Configure Env.FormID with a stable identity before using uploads or editor images (or call WithoutImages() on the editor).")
		}
		formID = env.SubmitURL
	}
	title := r.title
	if title == "" {
		key := "form.create_title"
		if edit {
			key = "form.edit_title"
		}
		title = i18n.T(env.Locale, key, map[string]string{"name": r.name})
	}
	method := strings.ToLower(env.SubmitMethod)
	if method == "" {
		method = "post"
		if edit {
			method = "put"
		}
	}
	form := map[string]any{"layout": r.layout, "nodes": nodes}
	if r.tabs {
		form["sections"] = "tabs"
	}
	if len(snap.rowFields) > 0 {
		form["rowFields"] = snap.rowFields
	}
	page := map[string]any{
		"type":         "form",
		"title":        title,
		"formId":       formID,
		"name":         r.name,
		"mode":         mode,
		"form":         form,
		"values":       values,
		"after":        r.afterSchema(env),
		"presentation": r.resolvedPresentation(),
		"size":         r.resolvedSize(),
	}
	if r.steps {
		if env.StepURL == "" {
			return nil, errors.New("brume: steps require a step URL")
		}
		form["sections"] = "steps"
		page["stepUrl"] = env.StepURL
		if r.drafts {
			if env.DraftURL == "" {
				return nil, errors.New("brume: drafts require a draft URL")
			}
			form["drafts"] = true
			page["draftUrl"] = env.DraftURL
			page["draft"] = env.Draft
		}
	}
	if !r.noSubmit {
		page["submit"] = map[string]any{"method": choice(method, "post", "put"), "url": env.SubmitURL, "label": i18n.T(env.Locale, "form.save", nil)}
	}
	if r.description != "" {
		page["description"] = r.description
	}
	if edit {
		record := map[string]any{"id": recordKey(env, rec)}
		if r.recordLabel != nil {
			record["label"] = r.recordLabel(rec)
		}
		page["record"] = record
	}
	if env.UploadURL != "" {
		page["uploadUrl"] = env.UploadURL
	}
	if env.ListURL != "" {
		page["listUrl"] = env.ListURL
	}
	return page, nil
}

// recordKey is the edited record's key value, read from the key field of env.Source ("id"
// without a source).
func recordKey(env Env, rec source.Record) any {
	field := "id"
	if env.Source != nil {
		field = env.Source.Key().Field
	}
	return rec[field]
}

// values is FormPage.values (snapshot.values).
func (f *Form) values(rec source.Record, env Env) (map[string]any, error) {
	return f.newSnapshot(rec, env).values()
}

// newSnapshot reads the form's values for rec (nil on create).
func (f *Form) newSnapshot(rec source.Record, env Env) *snapshot {
	s := &snapshot{page: f.root(), rec: rec, locale: env.Locale, env: env, contexts: map[string]bool{}}
	if rec != nil {
		key := env.RecordKey
		if key == "" {
			key = phpval.String(recordKey(env, rec))
		}
		s.recordKey = &key
	}
	return s
}

// dataSet writes v at a dotted path, making the maps on the way.
func dataSet(m map[string]any, path string, v any) {
	segs := strings.Split(path, ".")
	for _, s := range segs[:len(segs)-1] {
		next, ok := m[s].(map[string]any)
		if !ok {
			next = map[string]any{}
			m[s] = next
		}
		m = next
	}
	m[segs[len(segs)-1]] = v
}

// PlainFields is the protocol's PlainFieldDef list of a flat form, as an action form or quick
// create sends it (for a new record). It panics on a layout node, an upload, a listbox, a keyValue
// or list, a dotted name, a remote select, an ExcludeSelectedIn field, a relation picker or a
// repeater.
//
// Plumbing used by package grid; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) PlainFields(env Env) []map[string]any {
	r := f.root()
	out := make([]map[string]any, 0, len(r.nodes))
	for _, n := range r.nodes {
		if fld, ok := n.(*Field); !ok || !fld.isPlain() {
			panic("brume: action and quick-create forms take flat fields only (no layout, upload, listbox, keyValue, list, dotted name, remote options, ExcludeSelectedIn, relation picker or repeater)")
		}
	}
	r.check(false)
	for _, n := range r.nodes {
		def, err := n.(*Field).schemaFor(render{locale: env.Locale})
		if err != nil {
			panic(err)
		}
		out = append(out, plain(def).(map[string]any))
	}
	return out
}
