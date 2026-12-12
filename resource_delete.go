package brume

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/brume-ui/brume-go/i18n"
	bpage "github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// errDeleteRefused rolls back a delete a Deleting hook answered with a Feedback.
var errDeleteRefused = errors.New("brume: a Deleting hook refused the delete")

// resourceDeleter is how rt's grid deletes rows (brume-laravel's ResourceDeletion): in one
// transaction, for each row, its form is declared, Deleting runs (a Feedback rolls every row back
// and is the answer; an error rolls back and is answered as a handler's), the row is deleted
// (a row the Source did not delete is kept and not counted) and Deleted runs. Then the counts
// are answered as for a plain grid.
func (a *Admin) resourceDeleter(r *http.Request, rt *route, src source.DataSource) func(ctx context.Context, rows []source.Record) (*bpage.Feedback, error) {
	return func(ctx context.Context, rows []source.Record) (*bpage.Feedback, error) {
		k := src.Key()
		var refusal *bpage.Feedback
		deleted := 0
		err := inTx(ctx, src, func(ctx context.Context) error {
			r := r.WithContext(ctx)
			for _, row := range rows {
				f, err := a.buildForm(r, rt, row)
				if err != nil {
					return err
				}
				// The row's stored uploads are collected here, to delete after the commit, once
				// uploads exist.
				fb, err := f.FireDeleting(ctx, row)
				if err != nil {
					return err
				}
				if fb != nil {
					refusal = fb
					return errDeleteRefused
				}
				id, ok := source.NormalizeKey(k, row[k.Field])
				if !ok {
					return fmt.Errorf("brume: a row's key %q is %#v, which cannot be a row id", k.Field, row[k.Field])
				}
				n, err := src.Delete(ctx, []string{id})
				if err != nil {
					return err
				}
				if n == 0 {
					continue
				}
				if err := f.FireDeleted(ctx, row); err != nil {
					return err
				}
				deleted++
			}
			return nil
		})
		switch {
		case errors.Is(err, errDeleteRefused):
			return refusal, nil
		case err != nil:
			return nil, err
		}
		return deleteFeedback(a.locale(r), deleted, len(rows)), nil
	}
}

// deleteFeedback is the grid delete's answer for deleted of total rows (DeleteAction::run).
func deleteFeedback(locale string, deleted, total int) *bpage.Feedback {
	switch {
	case deleted == 0:
		return bpage.Toast("warning", i18n.T(locale, "grid.delete.none", nil)).Refresh()
	case deleted < total:
		args := map[string]string{"count": strconv.Itoa(deleted), "kept": strconv.Itoa(total - deleted), "total": strconv.Itoa(total)}
		return bpage.Toast("warning", i18n.T(locale, "grid.delete.partial", args)).Refresh()
	}
	return bpage.Toast("success", i18n.Choice(locale, "grid.delete.done", deleted, nil)).Refresh()
}
