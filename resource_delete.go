package brume

import (
	"context"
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
// transaction (the grid action's, which it joins), for each row, its form is declared, Deleting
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
					return err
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
				if files := f.StoredFiles(row); len(files) > 0 && a.uploads.Storage != nil {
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
