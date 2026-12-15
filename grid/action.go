package grid

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"unicode/utf8"

	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/source"
)

// The action targets: an ActionRequest's target, and where an action is declared.
const (
	targetRow   = "row"
	targetBatch = "batch"
	targetTool  = "tool"
)

var (
	actionTargets = []string{targetRow, targetBatch, targetTool}
	// shortcutKeys are the shortcut names allowed besides a single character.
	shortcutKeys = []string{"Enter", "Delete", "Backspace"}
	abilityName  = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)
)

// Action is a row action (the ⋯ menu of a row), a batch action (over the selected rows) or a
// tool (on the list's toolbar). The page runs it through the grid's action endpoint with the rows
// it names, looked up in the grid's Source; see Handle.
type Action struct {
	key, label string
	target     string
	icon       string
	danger     bool
	confirm    *confirmDef
	shortcut   string
	exposed    bool
	ability    string
	visible    func(row source.Record) bool
	handler    func(ctx context.Context, c *ActionCall) (*Feedback, error)
	// form is Form's: the fields func, and the dialog's title and submit label.
	formFields            func(f *form.Form)
	formTitle, formSubmit string
	// deletes marks Deletable's built-in delete, which runs deleteRows instead of a handler.
	deletes bool
}

// ActionCall is what an action runs on: the target ("row", "batch" or "tool"), the normalized
// keys the request named, each once, and their rows from the grid's Source (one for a row
// action, the selection for a batch action, none for a tool). Rows[i] is the row of Keys[i].
// User is the signed-in user, or nil. Input is the action's Form input as validated: the
// declared, editable and active fields that were sent, trimmed and blank-to-null, each as sent
// (a decimal stays the string it was) except where its column would store it otherwise: a
// colour, tel, ip, icon, month, slider, time, range or time range is canonical (a time "22:00"
// as "22:00:00", a month "7" as the int 7); empty for an action without Form.
type ActionCall struct {
	Target string
	Keys   []string
	Rows   []source.Record
	User   auth.User
	Input  map[string]any
}

// RowAction declares an action in each row's menu, keyed key (unique among row actions), and
// returns it for configuration. It needs Handle.
func (g *Grid) RowAction(key, label string) *Action { return g.addAction(targetRow, key, label) }

// BatchAction declares an action on the selected rows, at most the largest per-page option of
// them at once. It needs Handle.
func (g *Grid) BatchAction(key, label string) *Action { return g.addAction(targetBatch, key, label) }

// Tool declares an action on the list's toolbar, run on no row. It needs Handle.
func (g *Grid) Tool(key, label string) *Action { return g.addAction(targetTool, key, label) }

func (g *Grid) addAction(target, key, label string) *Action {
	if key == "" {
		panic("brume: an action key cannot be empty")
	}
	if g.findDeclared(target, key) != nil || key == deleteKey && g.deletable && target != targetTool {
		panic(fmt.Sprintf("brume: the grid already has a %s action %q", target, key))
	}
	a := &Action{key: key, label: label, target: target}
	g.actions = append(g.actions, a)
	return a
}

// findDeclared is the action declared for target under key, nil when none.
func (g *Grid) findDeclared(target, key string) *Action {
	for _, a := range g.actions {
		if a.target == target && a.key == key {
			return a
		}
	}
	return nil
}

// Icon sets a lucide icon name in kebab-case, e.g. "check" or "refresh-cw".
func (a *Action) Icon(s string) *Action { a.icon = s; return a }

// Danger shows the action in the danger tone.
func (a *Action) Danger() *Action { a.danger = true; return a }

// Confirm asks before running. The texts may hold placeholders, which the page fills in:
// "{count}" is the number of rows the action runs on; "{label}" is the row's label (the plain text
// of its Primary column, else the first column, else "#<id>"), and "{row.<key>}" the row's <key>
// value as plain text, both only for a row action run on one row (elsewhere they stay as written).
// The value is what the server sent: a Display result is used, but the page's own displays (Label
// and badge mappings, number, currency and date formats) are not applied, so a Label column
// "status" showing 已付款 gives "paid". An unknown <key> stays as written, and the texts are filled in one pass, so a
// row value holding "{count}" shows as is. description "" shows none; confirmLabel "" is the action's label.
func (a *Action) Confirm(title, description, confirmLabel string) *Action {
	if confirmLabel == "" {
		confirmLabel = a.label
	}
	a.confirm = &confirmDef{Title: title, Description: description, ConfirmLabel: confirmLabel}
	return a
}

// Shortcut sets a keyboard shortcut: a single character, or "Enter", "Delete" or "Backspace".
func (a *Action) Shortcut(s string) *Action {
	if utf8.RuneCountInString(s) != 1 && !slices.Contains(shortcutKeys, s) {
		panic(fmt.Sprintf("brume: the shortcut %q must be a single character or one of %v", s, shortcutKeys))
	}
	a.shortcut = s
	return a
}

// Exposed shows a row action as a button on the row, not only in its ⋯ menu (keep it to two).
func (a *Action) Exposed() *Action { a.exposed = true; return a }

// Permission sets the ability the user needs to see and run the action, relative to the page's
// permission key: Permission("refund") on a page with PermissionKey("orders") checks
// "orders.refund". Without it an action needs "update" (the built-in delete "delete").
func (a *Action) Permission(ability string) *Action {
	if !abilityName.MatchString(ability) {
		panic(fmt.Sprintf("brume: Permission takes an ability such as \"refund\" (the page's key is added), not %q", ability))
	}
	a.ability = ability
	return a
}

// Visible decides per row whether a row action is offered: a row it returns false for leaves
// the action out of that row's menu, and a request naming that row is refused with 403. Only
// row actions take it.
func (a *Action) Visible(fn func(row source.Record) bool) *Action {
	if a.target != targetRow {
		panic(fmt.Sprintf("brume: only a row action takes Visible; %q is a %s action", a.key, a.target))
	}
	a.visible = fn
	return a
}

// Form asks for input before the action runs: fields declares a flat form (no layout, upload,
// dotted name or remote options; anything else panics here), shown in a dialog titled title (""
// for the action's label) with the submit button submitLabel ("" for the page's default). The
// request's input is validated as a form save is (422 with the field names as keys), after
// every other check and before the handler, which gets it as ActionCall.Input. A field's Default
// is where the dialog starts, and is posted when the user leaves it alone (the server adds no
// defaults of its own). Unique on one of its fields looks in the grid's Source.
func (a *Action) Form(fields func(f *form.Form), title, submitLabel string) *Action {
	if fields == nil {
		panic(fmt.Sprintf("brume: Form of action %q needs a func", a.key))
	}
	a.formFields, a.formTitle, a.formSubmit = fields, title, submitLabel
	a.inputForm().PlainFields(form.Env{}) // panics on a field an action form cannot take
	return a
}

// inputForm is a fresh declaration of Form's fields.
func (a *Action) inputForm() *form.Form {
	f := form.New("")
	a.formFields(f)
	return f
}

// Handle sets the work. fn runs once the request passed every check, inside a transaction of the
// grid's Source when it is a source.Transactor (ctx carries it; without one, fn runs without a
// transaction). A Feedback commits; a nil Feedback answers a success toast "Done" and a refresh.
// An error rolls back: a *page.ValidationError (wrapped or not) is answered as a 422 (or its
// Status) with its own keys, anything else is logged and answered with a 500.
func (a *Action) Handle(fn func(ctx context.Context, c *ActionCall) (*Feedback, error)) *Action {
	if fn == nil {
		panic(fmt.Sprintf("brume: Handle of action %q needs a func", a.key))
	}
	a.handler = fn
	return a
}

// requiredAbility is the ability the action needs: Permission's, else delete for the built-in
// delete and update for any other.
func (a *Action) requiredAbility() string {
	switch {
	case a.ability != "":
		return a.ability
	case a.deletes:
		return "delete"
	}
	return "update"
}

func (a *Action) visibleFor(row source.Record) bool { return a.visible == nil || a.visible(row) }

// confirmDef is ActionDef.confirm.
type confirmDef struct {
	Title        string `json:"title"`
	Description  string `json:"description,omitempty"`
	ConfirmLabel string `json:"confirmLabel"`
}

// actionDef is the protocol's ActionDef, in brume-laravel's key order.
type actionDef struct {
	Key      string         `json:"key"`
	Label    string         `json:"label"`
	Form     *actionFormDef `json:"form,omitempty"`
	Icon     string         `json:"icon,omitempty"`
	Tone     string         `json:"tone,omitempty"`
	Confirm  *confirmDef    `json:"confirm,omitempty"`
	Shortcut string         `json:"shortcut,omitempty"`
	Exposed  bool           `json:"exposed,omitempty"`
}

// actionFormDef is ActionDef.form (Action::toSchema): the fields as for a new record, then the
// title and submit label when set. brume-laravel never sends description.
type actionFormDef struct {
	Fields      []map[string]any `json:"fields"`
	Title       string           `json:"title,omitempty"`
	SubmitLabel string           `json:"submitLabel,omitempty"`
}

func (a *Action) schema(env Env) actionDef {
	def := actionDef{Key: a.key, Label: a.label, Icon: a.icon, Confirm: a.confirm, Shortcut: a.shortcut, Exposed: a.exposed}
	if a.danger {
		def.Tone = "danger"
	}
	if a.formFields != nil {
		fields := a.inputForm().PlainFields(form.Env{Locale: env.Locale, Can: env.Can, User: env.User})
		def.Form = &actionFormDef{Fields: fields, Title: a.formTitle, SubmitLabel: a.formSubmit}
	}
	return def
}

// actionsOf is target's actions: the declared ones in order, then a Resource tree's 新增子項
// (row actions only; see addChildAction), then Deletable's delete. A tree has no selection, so
// no batch actions. ctx is the request's: 新增子項's visibility reads the tree with it.
func (g *Grid) actionsOf(ctx context.Context, env Env, target string) []*Action {
	if g.tree != nil && target == targetBatch {
		return nil
	}
	var out []*Action
	for _, a := range g.actions {
		if a.target == target {
			out = append(out, a)
		}
	}
	if target == targetRow {
		if a := g.addChildAction(ctx, env); a != nil {
			out = append(out, a)
		}
	}
	if g.deletable && target != targetTool {
		out = append(out, deleteAction(env.Locale, target))
	}
	return out
}

// findAction is target's action keyed key, the built-in ones included; nil when none.
func (g *Grid) findAction(ctx context.Context, env Env, target, key string) *Action {
	for _, a := range g.actionsOf(ctx, env, target) {
		if a.key == key {
			return a
		}
	}
	return nil
}

// allowedActions is target's actions the user may run, in order.
func (g *Grid) allowedActions(ctx context.Context, env Env, target string) []*Action {
	var out []*Action
	for _, a := range g.actionsOf(ctx, env, target) {
		if env.may(a) {
			out = append(out, a)
		}
	}
	return out
}

// may reports whether the user may see and run a.
func (env Env) may(a *Action) bool { return env.Can == nil || env.Can(a.requiredAbility()) }

// actionsSchema is the envelope's actions key: what the user may run, by target; nothing
// without the endpoint that would run it.
func (g *Grid) actionsSchema(ctx context.Context, env Env, withEndpoint bool) map[string]any {
	out := map[string]any{}
	for _, target := range actionTargets {
		defs := []actionDef{}
		if withEndpoint {
			for _, a := range g.allowedActions(ctx, env, target) {
				defs = append(defs, a.schema(env))
			}
		}
		name := target
		if target == targetTool {
			name = "tools"
		}
		out[name] = defs
	}
	return out
}

// rowActionKeys is a row's _meta.actions: the keys of rowActions (the allowed row actions)
// visible for r, or nil when none of them has Visible (every action then applies).
func rowActionKeys(rowActions []*Action, r source.Record) []string {
	if !slices.ContainsFunc(rowActions, func(a *Action) bool { return a.visible != nil }) {
		return nil
	}
	keys := []string{}
	for _, a := range rowActions {
		if a.visibleFor(r) {
			keys = append(keys, a.key)
		}
	}
	return keys
}

// hasActions reports whether the grid may have actions: declared row, batch or tool actions,
// Deletable, or a TreeView (a Resource's tree offers 新增子項).
func (g *Grid) hasActions() bool { return len(g.actions) > 0 || g.deletable || g.tree != nil }

// checkActions panics on an action declared without Handle, as declaration mistakes do.
func (g *Grid) checkActions() {
	for _, a := range g.actions {
		if a.handler == nil {
			panic(fmt.Sprintf("brume: the %s action %q has no Handle", a.target, a.key))
		}
	}
}
