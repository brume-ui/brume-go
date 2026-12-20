// Package form declares create/edit forms and turns them into the protocol's FormPage: fields,
// layout nodes, showWhen conditions and client rules, with the values of the record being edited.
//
// It is pure, like package grid: it never touches HTTP. brume.Admin.Resource fills an Env per
// request and serves what this package builds.
package form

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/upload"
)

// Form is a form declaration. New makes one; the field constructors, layout methods and settings
// fill it. A Form is built per request and must not be shared between goroutines.
type Form struct {
	steps, drafts bool
	top           *Form  // the root form; nil on the root itself
	context       string // "", "section", "fieldset", "row", "columns", "column", "block" or "embeds"
	prefix        string // the path prefix of the fields declared in this scope: "meta." inside Embeds("meta")
	nodes         []node

	// Root only.
	parent       *Form  // a repeater row form: the form the repeater is declared on; nil on a page form
	owner        *Field // a row form: the repeater or relation picker whose rows it declares
	name         string
	record       source.Record
	fields       []*Field
	title        string
	description  string
	presentation string
	size         string
	layout       string
	tabs         bool
	afterOptions []string
	afterDefault string
	recordLabel  func(source.Record) string
	sectionSeq   int
	fieldsetSeq  int
	branchDepth  int // how many when() branches are being declared
	noSubmit     bool
	rich         *richText // the rich text cleaning of this request (useRichText)
	captcha      *Field    // the captcha (Captcha): in nodes, never in fields, so it is no value
	embeds       []string  // the Embeds paths, an inner block before the one holding it
	// rowPlan is the JSON repeater rows of the last ValidateSave by concrete row path (items.0,
	// items.0.lines.3), rebuilt from the form's record on every run; Fill and Archive read it.
	rowPlan map[string]*plannedRow
	// rowSources is, for the same run, the repeaters whose rows are the submitted ones, by rowsKey
	// (the template and the chain of the row holding it): Archive deletes the files of the stored
	// rows they no longer have.
	rowSources map[string]bool
	// relations is, for the same run, what it decided for the relation containers (relationPlan).
	relations *relationPlan
	// reqCtx is the context of the request the form answers (useContext): a tree's NodesFunc gets it.
	reqCtx context.Context

	submitted func(context.Context, map[string]any) (*page.Feedback, error)
	saving    func(context.Context, source.Record, map[string]any) (*page.Feedback, error)
	saved     func(context.Context, source.Record) (*page.Feedback, error)
	deleting  func(context.Context, source.Record) (*page.Feedback, error)
	deleted   func(context.Context, source.Record) error
}

// Env is what a form needs to know about the request it answers.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
type Env struct {
	StepURL, DraftURL string
	Draft             any
	// Context is the request's context, which a tree's NodesFunc receives when the page needs
	// the tree (the validation and remote options entry points take their own); nil is
	// context.Background().
	Context context.Context

	Locale       string
	Can          func(ability string) bool // already bound to the page's permission key; nil = allow all
	User         auth.User                 // may be nil
	Source       source.DataSource         // the form's records (Unique looks there)
	SubmitURL    string                    // where the form is saved
	SubmitMethod string                    // "post" or "put"; empty = post on create, put on edit
	ListURL      string                    // the list the form returns to (listUrl)
	UploadURL    string                    // the upload endpoint (uploadUrl), set even without upload fields
	OptionsURL   string                    // the remote-options endpoint
	FormID       string                    // a stable id, e.g. "brume.orders" (formId)
	Creatable    bool                      // whether new records may be created (the after-save "create")
	RecordKey    string                    // the edited record's normalized key; "" on create (upload tokens)
	Uploads      *upload.Uploads           // storage, temp files and tokens; nil without uploads
	Logger       *slog.Logger              // where render problems are reported; nil = slog.Default()

	// Sanitize cleans every rich text value saved and sent (Config.RichText.Sanitize); a form
	// with a RichText field fails without it. HTMLLimits bound those values (Config.RichText.Limits).
	Sanitize   func(html string) string
	HTMLLimits HTMLLimits

	// Map is the maps' defaults (Config.Map; the zero value is Laravel's). GeocodeURL is the
	// address search endpoint Leaflet maps call; "" sends no search (ruling G4b-R3).
	Map        MapSettings
	GeocodeURL string

	// CaptchaURL is the captcha image route without a config (<prefix>/_brume/captcha), set
	// only with Config.Captcha; a form with a captcha fails without it (ruling G4b-R5).
	CaptchaURL string
}

func (env Env) can(ability string) bool { return env.Can == nil || env.Can(ability) }

// New starts the form of the records called name (訂單): it names the create and edit titles.
func New(name string) *Form {
	return &Form{
		name:         name,
		presentation: "auto",
		size:         "auto",
		layout:       "stacked",
		afterOptions: []string{"list", "edit", "create"},
		afterDefault: "list",
	}
}

// root is the form this scope belongs to.
func (f *Form) root() *Form {
	if f.top != nil {
		return f.top
	}
	return f
}

// isRow reports whether this scope belongs to a repeater row form (Laravel's nested form).
func (f *Form) isRow() bool { return f.root().parent != nil }

// pageForm is the page form this scope belongs to, through any repeater rows.
func (f *Form) pageForm() *Form {
	r := f.root()
	for r.parent != nil {
		r = r.parent.root()
	}
	return r
}

// ForRecord makes the form edit rec (nil: create). Set it before the declarations that depend on
// the record.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) ForRecord(rec source.Record) *Form {
	f.root().record = rec
	return f
}

// SetDefault sets the default (Default) of the field declared at path in the form itself, not in
// a repeater or relation row, and reports whether there is one.
//
// Plumbing used by brume.Admin.Resource (a tree's ?_brume_parent prefill); hosts declare forms
// through the builder methods only. These may change before v0.2.
func (f *Form) SetDefault(path string, v any) bool {
	for _, fld := range f.root().fields {
		if fld.path() == path {
			fld.def = v
			return true
		}
	}
	return false
}

// Record is the record being edited, or nil on create.
func (f *Form) Record() source.Record { return f.root().record }

// Presentation chooses how the form opens: "auto" (the default: a page with three or more top-level
// sections or more than 16 fields, else a dialog), "modal" or "page".
func (f *Form) Presentation(p string) *Form {
	f.root().presentation = choice(p, "auto", "modal", "page")
	return f
}

// Size sets the dialog width: "auto" (the default), "sm", "md" or "lg".
func (f *Form) Size(s string) *Form {
	f.root().size = choice(s, "auto", "sm", "md", "lg")
	return f
}

// Layout places labels above ("stacked", the default) or beside ("horizontal") their inputs.
func (f *Form) Layout(l string) *Form {
	f.root().layout = choice(l, "stacked", "horizontal")
	return f
}

// WithoutSubmit renders the form with no submit: no save button, no after-save picker, no
// Ctrl+Enter. It is for a page the user may only view (mark its fields ReadOnly too); the page
// needs no Env.SubmitURL then.
func (f *Form) WithoutSubmit() *Form {
	f.root().noSubmit = true
	return f
}

// Tabs shows the top-level sections as tabs.
func (f *Form) Tabs() *Form {
	f.root().tabs = true
	return f
}

// After sets the after-save choices ("list", "edit", "create") and the preselected one. The
// default is After([]string{"list", "edit", "create"}, "list"). Choices the user may not take
// (edit without update, create without create) are left out when the page is built.
func (f *Form) After(options []string, def string) *Form {
	for _, o := range options {
		choice(o, "list", "edit", "create")
	}
	if len(options) == 0 || !slices.Contains(options, def) {
		panic("brume: After-save default must be an available option.")
	}
	var uniq []string
	for _, o := range options {
		if !slices.Contains(uniq, o) {
			uniq = append(uniq, o)
		}
	}
	r := f.root()
	r.afterOptions, r.afterDefault = uniq, def
	return f
}

// Title replaces the page title (新增訂單 / 編輯訂單 by default).
func (f *Form) Title(t string) *Form {
	f.root().title = t
	return f
}

// Description adds a line under the title.
func (f *Form) Description(d string) *Form {
	f.root().description = d
	return f
}

// RecordLabel names the edited record on the edit page (an order number, say).
func (f *Form) RecordLabel(fn func(source.Record) string) *Form {
	f.root().recordLabel = fn
	return f
}

// choice panics unless v is one of choices (Form::choice).
func choice(v string, choices ...string) string {
	if !slices.Contains(choices, v) {
		panic("brume: Invalid form setting: " + v)
	}
	return v
}

// add declares a field in this scope.
func (f *Form) add(fld *Field) *Field {
	r := f.root()
	fld.prefix = f.prefix
	p := fld.path()
	for _, e := range r.embeds {
		if e == p || hasPathPrefix(e, p) {
			panic("brume: Conflicting embeds path: " + p)
		}
	}
	if r.captcha != nil && (p == CaptchaName || hasPathPrefix(p, CaptchaName)) {
		panic("brume: Duplicate or conflicting form field path: " + p)
	}
	for _, other := range r.fields {
		q := other.path()
		if r.branchDepth > 0 && q == p {
			panic(`brume: Field "` + p + `" is already declared. A when() branch cannot declare a name that exists elsewhere in the form; declare the field once and share it between branches with showWhen(Conditions::in(...)).`)
		}
		if q == p || hasPathPrefix(q, p) || hasPathPrefix(p, q) {
			panic("brume: Duplicate or conflicting form field path: " + p)
		}
	}
	fld.form, fld.scope = r, f
	r.fields = append(r.fields, fld)
	f.nodes = append(f.nodes, fld)
	return fld
}

func hasPathPrefix(path, prefix string) bool {
	return len(path) > len(prefix) && path[:len(prefix)] == prefix && path[len(prefix)] == '.'
}

// capture runs fn on a child scope of kind context and returns the nodes it declared.
func (f *Form) capture(context string, fn func(*Form)) []node {
	return f.captureIn(context, f.prefix, fn)
}

// captureIn is capture with the child scope's fields under prefix (an embeds block's path and ".").
func (f *Form) captureIn(context, prefix string, fn func(*Form)) []node {
	if (f.context == "row" || f.context == "columns") && !(f.context == "columns" && context == "column") {
		panic("brume: Invalid nested form structure in " + f.context)
	}
	child := &Form{top: f.root(), context: context, prefix: prefix}
	if fn != nil {
		fn(child)
	}
	return child.nodes
}

// cascade declares a when() branch of source in this scope (Form::cascade): fn runs here, every
// field it declares gets cond, and its nodes are wrapped in one group (except directly in a row,
// which holds fields only). If fn panics, the form is left as it was before.
func (f *Form) cascade(source *Field, cond Condition, fn func(*Form)) {
	r := f.root()
	before := len(f.nodes)
	fields, embeds, sectionSeq, fieldsetSeq := slices.Clone(r.fields), slices.Clone(r.embeds), r.sectionSeq, r.fieldsetSeq
	done := false
	r.branchDepth++
	defer func() {
		r.branchDepth--
		if !done {
			r.fields, r.embeds, r.sectionSeq, r.fieldsetSeq = fields, embeds, sectionSeq, fieldsetSeq
			f.nodes = f.nodes[:before]
		}
	}()
	fn(f)
	added := slices.Clone(f.nodes[before:])
	if len(added) > 0 && f.context != "row" {
		group := &layoutNode{kind: "group", children: added}
		addCascade(group, source, cond)
		added = []node{group}
	} else {
		for _, n := range added {
			addCascade(n, source, cond)
		}
	}
	f.nodes = append(f.nodes[:before], added...)
	done = true
}

// addCascade puts a when() branch in front of the branches n sits in: on every field below n,
// however deep, and on every group node, so a group names the same condition as its fields.
// html, button and block are layoutNodes too: the recursion below reaches the fields a block
// holds, and none of them carries a condition of its own (FormNode::cascade).
func addCascade(n node, source *Field, cond Condition) {
	c := cascade{source, cond}
	if fld, ok := n.(*Field); ok {
		fld.cascades = append([]cascade{c}, fld.cascades...)
		return
	}
	l, ok := n.(*layoutNode)
	if !ok {
		// Only a node kind that is neither a Field nor a layoutNode gets here; none exists yet.
		return
	}
	if l.kind == "group" {
		l.cascades = append([]cascade{c}, l.cascades...)
	}
	for _, child := range l.children {
		addCascade(child, source, cond)
	}
}

// fieldCount is every declared field, display fields and the captcha included (the presentation
// and size rules: Form.php:1223 counts the captcha though fields() leaves it out).
func (f *Form) fieldCount() int {
	r := f.root()
	if r.captcha != nil {
		return len(r.fields) + 1
	}
	return len(r.fields)
}

// resolvedPresentation is "modal" or "page" (Form::resolvedPresentation).
func (f *Form) resolvedPresentation() string {
	r := f.root()
	if r.steps {
		r.step("")
		return "page"
	}
	if r.presentation != "auto" {
		return r.presentation
	}
	sections := 0
	for _, n := range r.nodes {
		if l, ok := n.(*layoutNode); ok && l.kind == "section" {
			sections++
		}
	}
	if sections >= 3 || r.fieldCount() > 16 {
		return "page"
	}
	return "modal"
}

// ResolvedPresentation is how the form opens, "modal" or "page": the declared Presentation, or
// what the auto rule chooses from the declarations.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) ResolvedPresentation() string { return f.resolvedPresentation() }

// resolvedSize is "sm", "md" or "lg".
func (f *Form) resolvedSize() string {
	r := f.root()
	if r.size != "auto" {
		return r.size
	}
	count := r.fieldCount()
	long := slices.ContainsFunc(r.fields, (*Field).isLong) || len(r.embeds) > 0
	switch {
	case r.layout == "horizontal" || count > 8:
		return "lg"
	case count <= 3 && !long:
		return "sm"
	}
	return "md"
}

// afterSchema is the after-save picker for env (Form::afterSchema with the Resource's hiding).
func (f *Form) afterSchema(env Env) map[string]any {
	r := f.root()
	hidden := map[string]bool{"edit": !env.can("update"), "create": !env.Creatable || !env.can("create")}
	var options []string
	for _, o := range r.afterOptions {
		if !hidden[o] {
			options = append(options, o)
		}
	}
	if len(options) == 0 {
		options = []string{"list"}
	}
	def := r.afterDefault
	if !slices.Contains(options, def) {
		def = options[0]
	}
	return map[string]any{"options": options, "default": def}
}

// check runs the declaration checks (DeclarationRegistry) and panics on a mistake. Repeater rows
// are checked too, their fields at their templates.
func (f *Form) check(resource bool) {
	r := f.root()
	if r.steps {
		r.step("")

	}
	decls := r.declarations()
	checkDependencies(decls)
	checkRemoteDependencies(decls)
	for _, d := range decls {
		fld := d.fld
		lo, hasMin := fld.schema.get("min")
		hi, hasMax := fld.schema.get("max")
		if fld.typ == "list" && hasMin && hasMax && lo.(int) > hi.(int) {
			panic("brume: List minimum exceeds maximum.")
		}
		if fld.rows != nil {
			fld.checkRepeater()
		}
		if fld.typ == "relation" {
			fld.checkPicker()
		}
		fld.checkOrderColumn()
	}
	if resource {
		for _, d := range decls {
			if d.fld.typ == "password" && d.fld.hash == nil {
				panic(fmt.Sprintf("brume: password field %q needs Hash(...) to store its value", d.template))
			}
		}
	}
}

// declared is a field of the page with its template (items.*.sku for a row field) and the
// template prefix of its row ("" at the page's root, "items.*." in a row of items).
type declared struct {
	fld      *Field
	template string
	prefix   string
	parents  []string // the templates of the repeaters it sits in, outermost first
}

// declarations are the form's fields in declaration order, each repeater followed by its row
// fields and each relation picker by its Extra fields (DeclarationRegistry walks rows with the
// template path.*, a Multiple(false) picker's with path).
func (f *Form) declarations() []declared {
	var out []declared
	var walk func(form *Form, prefix string, parents []string)
	walk = func(form *Form, prefix string, parents []string) {
		for _, fld := range form.root().fields {
			t := prefix + fld.path()
			out = append(out, declared{fld, t, prefix, parents})
			if rf := fld.rowForm(); rf != nil {
				child := t + ".*."
				if fld.typ == "relation" && !fld.pickerMultiple() {
					child = t + "."
				}
				walk(rf, child, append(slices.Clone(parents), t))
			}
		}
	}
	walk(f, "", nil)
	return out
}

// CheckResource validates a completed resource declaration at startup, before
// serving any requests. Runtime panics and non-declaration failures propagate.
func (f *Form) CheckResource() (err error) {
	defer func() {
		if failure := recover(); failure != nil {
			message, ok := failure.(string)
			if !ok || !strings.HasPrefix(message, "brume:") {
				panic(failure)
			}
			err = errors.New(message)
		}
	}()
	f.check(true)
	return nil
}

// CheckDialogForm applies resource declaration checks and rejects multi-step
// forms, whose navigation and drafts require a full page.
func (f *Form) CheckDialogForm() error {
	if f.root().steps {
		return errors.New("brume: dialogForm cannot render Steps; register a page Resource instead")
	}
	return f.CheckResource()
}
