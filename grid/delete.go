package grid

import (
	"context"
	"errors"
	"strconv"

	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/source"
)

// deleteKey is the key of Deletable's row and batch action.
const deleteKey = "delete"

// Refusal is the error a Deletable hook returns (wrapped or not) to refuse the deletion: the
// page shows Message as an error toast and nothing is deleted.
type Refusal struct{ Message string }

func (r *Refusal) Error() string { return r.Message }

// Deletable adds a "delete" action to the rows and to the selection, after the declared ones.
// It needs the "delete" ability. The optional hook runs first with the rows about to go: a
// *Refusal refuses with its message; any other error is logged and answered with a 500. Then
// the Source deletes the keys, and the page is told how many rows went. A second call panics.
func (g *Grid) Deletable(hook ...func(ctx context.Context, rows []source.Record) error) *Grid {
	if len(hook) > 1 {
		panic("brume: Deletable takes at most one hook")
	}
	if g.deletable {
		panic("brume: Deletable already declared")
	}
	if g.findDeclared(targetRow, deleteKey) != nil || g.findDeclared(targetBatch, deleteKey) != nil {
		panic("brume: Deletable adds the action \"delete\", which the grid already declares")
	}
	g.deletable = true
	if len(hook) == 1 {
		g.deleteHook = hook[0]
	}
	return g
}

// DeleteUsing replaces how Deletable's action deletes the rows: after the Deletable hook, fn gets
// the rows and its Feedback is the answer (it reports the counts itself). An error is answered as
// a handler's: a *page.ValidationError is a 422, anything else a 500. It does not add the action:
// that is still Deletable.
//
// Plumbing used by brume.Admin.Resource; hosts declare grids through the builder methods only.
// These may change before v0.2.
func (g *Grid) DeleteUsing(fn func(ctx context.Context, rows []source.Record) (*Feedback, error)) *Grid {
	g.deleteUsing = fn
	return g
}

// deleteAction is Deletable's action for target, its texts in locale. "{count}" stays for the
// page to fill in.
func deleteAction(locale, target string) *Action {
	label := i18n.T(locale, "grid.delete.label", nil)
	a := &Action{key: deleteKey, label: label, target: target, icon: "trash-2", danger: true, deletes: true}
	if target == targetRow {
		return a.Confirm(i18n.T(locale, "grid.delete.confirm_row", nil), i18n.T(locale, "grid.delete.confirm_row_description", nil), label)
	}
	return a.Confirm(i18n.T(locale, "grid.delete.confirm_batch", nil), "", i18n.T(locale, "grid.delete.confirm_batch_label", nil))
}

// deleteRows runs the hook, then deletes c.Keys from the Source, and reports how it went.
func (g *Grid) deleteRows(ctx context.Context, locale string, c *ActionCall) (*Feedback, error) {
	if g.deleteHook != nil {
		if err := g.deleteHook(ctx, c.Rows); err != nil {
			var refusal *Refusal
			if errors.As(err, &refusal) {
				return Toast("error", refusal.Message).Refresh(), nil
			}
			return nil, err
		}
	}
	if g.deleteUsing != nil {
		return g.deleteUsing(ctx, c.Rows)
	}
	deleted, err := g.src.Delete(ctx, c.Keys)
	if err != nil {
		return nil, err
	}
	total := len(c.Keys)
	switch {
	case deleted == 0:
		return Toast("warning", i18n.T(locale, "grid.delete.none", nil)).Refresh(), nil
	case deleted < total:
		args := map[string]string{"count": strconv.Itoa(deleted), "kept": strconv.Itoa(total - deleted), "total": strconv.Itoa(total)}
		return Toast("warning", i18n.T(locale, "grid.delete.partial", args)).Refresh(), nil
	}
	return Toast("success", i18n.Choice(locale, "grid.delete.done", deleted, nil)).Refresh(), nil
}
