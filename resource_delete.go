package brume

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/internal/txhook"
	bpage "github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// resourceDeleter is how rt's grid deletes rows (brume-laravel's ResourceDeletion): in one
// transaction (the grid action's, which it joins), for each row, its form is declared (a form
// that refuses the row with ErrForbidden or ErrNotFound rolls every row back and is answered 403
// or 404 as the Resource's other routes; another error is a 500), Deleting
// runs (a Feedback rolls every row back, as a *grid.Rollback, and is the answer; an error rolls
// back and is answered as a handler's), the row is deleted
// (a row the Source did not delete is kept and not counted) and Deleted runs. The files the
// row's upload fields stored (form.StoredFiles, every upload field) are deleted from the Storage
// only after the transaction commits; a delete error is logged. Then the counts are answered as
// for a plain grid.
func (a *Admin) resourceDeleter(r *http.Request, rt *route, src source.DataSource) func(ctx context.Context, rows []source.Record) (*bpage.Feedback, error) {
	return func(ctx context.Context, rows []source.Record) (*bpage.Feedback, error) {
		k := src.Key()
		deleted := 0
		err := inTx(ctx, src, func(ctx context.Context) error {
			r := r.WithContext(ctx)
			for _, row := range rows {
				f, err := a.buildForm(r, rt, row)
				if err != nil {
					return a.deleteRefusal(r, err)
				}
				fb, err := f.FireDeleting(ctx, row)
				if err != nil {
					return err
				}
				if fb != nil {
					return &grid.Rollback{Feedback: fb}
				}
				id, ok := source.NormalizeKey(k, row[k.Field])
				if !ok {
					return fmt.Errorf("brume: a row's key %q is %#v, which cannot be a row id", k.Field, row[k.Field])
				}
				var files []string
				if a.uploads.Storage != nil {
					files, err = f.FilesForDelete(ctx, row, id)
					if err != nil {
						return err
					}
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
				if len(files) > 0 {
					txhook.AfterCommit(ctx, func() { a.uploads.DeleteStored(context.WithoutCancel(ctx), files) })
				}
				deleted++
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		return deleteFeedback(a.locale(r), deleted, len(rows)), nil
	}
}

// deleteRefusal is the grid action error for the Resource's Form refusing a row: ErrNotFound a
// 404 and ErrForbidden a 403 with the bodies of the Resource's JSON routes (form options,
// uploads), as a *page.ValidationError the grid writes with its Status; anything else as it is.
func (a *Admin) deleteRefusal(r *http.Request, err error) error {
	switch {
	case errors.Is(err, ErrNotFound):
		return &bpage.ValidationError{Status: http.StatusNotFound, Message: i18n.T(a.locale(r), "error.not_found.message", nil)}
	case errors.Is(err, ErrForbidden):
		return &bpage.ValidationError{Status: http.StatusForbidden, Message: a.ForbiddenPage(r)["title"].(string)}
	}
	return err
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
