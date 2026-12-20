package brume

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/internal/optrace"
	"github.com/brume-ui/brume-go/internal/phpval"
	"github.com/brume-ui/brume-go/internal/txhook"
	bpage "github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// cancelled carries a Submitted or Saving Feedback out of the transaction, which it rolls back.
type cancelled struct{ feedback *bpage.Feedback }

func (*cancelled) Error() string { return "brume: the save was cancelled by a form hook" }

// inTx runs fn in one transaction of src when src is a source.Transactor, else as it is. The
// outermost call runs the callbacks registered with internal/txhook (the upload clean-up) once
// the transaction has committed or rolled back.
func inTx(ctx context.Context, src source.DataSource, fn func(ctx context.Context) error) error {
	return txhook.InTx(ctx, src, fn)
}

// formBuilder declares the form a save runs for the record rec (nil on create).
type formBuilder func(r *http.Request, rec source.Record) (*form.Form, error)

// resourceForm is rt's own form (Resource.Form).
func (a *Admin) resourceForm(rt *route) formBuilder {
	return func(r *http.Request, rec source.Record) (*form.Form, error) { return a.buildForm(r, rt, rec) }
}

// quickForm is the form of rt's quick create: fields on a form named as rt's records.
func quickForm(rt *route, fields func(f *form.Form)) formBuilder {
	return func(_ *http.Request, rec source.Record) (*form.Form, error) {
		f := form.New(rt.res.name).ForRecord(rec)
		fields(f)
		return f, nil
	}
}

// saveResource answers a save (POST <uri>, or PUT <uri>/{id} for the record id, already found)
// of the form build declares: brume-laravel's Resource::persist and FormSaver::save, minus
// the operation log. The form is declared, values must be a JSON object (422), then
// persist runs in one transaction. A 200 FormSubmitResponse is written after the commit. Quick
// create runs it too, with build its quickForm.
func (a *Admin) saveResource(w http.ResponseWriter, r *http.Request, rt *route, src source.DataSource, id string, rec source.Record, build formBuilder) {
	declared, buildErr := build(r, rec)
	if err := buildErr; err != nil {
		a.answerSaveError(w, r, err)
		return
	}
	body, tooLarge := phpval.ReadJSONBody(r)
	if tooLarge {
		writeJSONError(w, http.StatusRequestEntityTooLarge, http.StatusText(http.StatusRequestEntityTooLarge))
		return
	}
	values, ok := body["values"].(map[string]any)
	if !ok {
		bpage.Invalid("values", "Values must be an object.").Write(w)
		return
	}
	var result map[string]any
	err := inTx(r.Context(), src, func(ctx context.Context) error {
		var err error
		result, err = a.persist(ctx, r, rt, src, id, values, build)
		return err
	})
	if err != nil {
		a.answerSaveError(w, r, err)
		return
	}
	if declared.HasDrafts() {
		path, err := a.draftPath(r, rt, id)
		if err == nil {
			err = a.deleteDraft(r.Context(), path)
		}
		if err != nil {
			a.logger.Error("brume: discard submitted draft", "err", err)
		}
	}
	writeJSONValue(w, http.StatusOK, result)
}

// answerSaveError answers what stopped a save: a hook's Feedback (200 cancelled), a refusal
// (its 422), a record that is gone (404), or a Form error as Admin.Page answers it.
func (a *Admin) answerSaveError(w http.ResponseWriter, r *http.Request, err error) {
	var c *cancelled
	var refusal *bpage.ValidationError
	switch {
	case errors.As(err, &c):
		if t := optrace.From(r.Context()); t != nil {
			t.Cancelled = true
		}
		writeJSONValue(w, http.StatusOK, map[string]any{"cancelled": true, "feedback": feedbackObject(c.feedback)})
	case errors.As(err, &refusal):
		refusal.Write(w)
	case errors.Is(err, source.ErrNotFound):
		a.resourceNotFound(w, r)
	case notNullViolation(err):
		bpage.Invalid("values", "A required value or relation cannot be cleared.").Write(w)
	default:
		a.failBuild(w, r, err, "brume: save resource")
	}
}

// persist is the transaction's part of a save (FormSaver::save), in order:
//
//  1. on edit, Find re-reads the record with ctx (inside the transaction, so it is locked);
//  2. the form is declared again for that fresh record;
//  3. the captcha, when the form has one, is checked and its answer dropped from the values
//     (checkCaptcha: the session's brume.captcha is pulled and consumed, pass or fail; a failure
//     is a 422 on __captcha__ alone, before any other validation);
//  4. Submitted gets the normalized raw values (a Feedback cancels);
//  5. ValidateSave (a refusal is the 422): the values judged on RelationPlanner's view, then the
//     remote selects' eligibility;
//  6. Saving gets the record (a new, empty one on create) and the clean values, and may change
//     both (a Feedback cancels; changing the record's key is a 422);
//  7. ValidateSave again, on the values Saving left (the JSON repeater rows are planned again
//     from the locked record, the rows Fill merges the saved ones into);
//  8. the uploads are archived (form.Archive: tokens claimed, files stored; the clean-up runs
//     after the commit or the rollback);
//  9. Create or Update writes Fill's columns over what Saving changed on the record (an update
//     that changes nothing writes nothing), BelongsTo pickers' columns included;
//  10. SaveRelations writes the relation containers the save touched to their stores, in
//     declaration order, with the record's key (on create, the new record's), even when step 9
//     wrote nothing (B§7 item 5: the root first, then each container, removals before upserts);
//  11. Saved gets the written record (its Feedback is the base of the answer's);
//  12. the answer, id, feedback and urls, is made before the commit.
//
// Every write joins the one transaction: an error at any step (a store's Save too) rolls back
// the root and every store written before it.
func (a *Admin) persist(ctx context.Context, r *http.Request, rt *route, src source.DataSource, id string, values map[string]any, build formBuilder) (map[string]any, error) {
	r = r.WithContext(ctx)
	k := src.Key()
	var rec source.Record
	if id != "" {
		var err error
		if rec, err = src.Find(ctx, id); err != nil {
			return nil, err
		}
	}
	f, err := build(r, rec)
	if err != nil {
		return nil, err
	}
	env := a.formEnv(r, rt, src, id)
	if values, err = a.checkCaptcha(ctx, r, f, env, values); err != nil {
		return nil, err
	}
	if fb, err := f.FireSubmitted(ctx, form.Normalize(values)); err != nil || fb != nil {
		return nil, cancel(fb, err)
	}
	clean, err := f.ValidateSave(ctx, env, values)
	if err != nil {
		return nil, err
	}

	target := source.Record{}
	if rec != nil {
		target = maps.Clone(rec)
	}
	before := maps.Clone(target)
	if fb, err := f.FireSaving(ctx, target, clean); err != nil || fb != nil {
		return nil, cancel(fb, err)
	}
	if !reflect.DeepEqual(target[k.Field], before[k.Field]) {
		return nil, bpage.Invalid("record", "Saving hooks cannot change root identity or connection.")
	}
	if clean, err = f.ValidateSave(ctx, env, clean); err != nil {
		return nil, err
	}
	if err := f.Archive(ctx, env, clean); err != nil {
		return nil, err
	}
	columns, err := f.Fill(clean)
	if err != nil {
		return nil, err
	}
	for col, v := range target {
		if old, ok := before[col]; !ok || !reflect.DeepEqual(old, v) {
			if _, filled := columns[col]; !filled {
				columns[col] = v
			}
		}
	}
	if id == "" {
		if id, err = src.Create(ctx, columns); err != nil {
			return nil, err
		}
		maps.Copy(target, columns)
		target[k.Field] = keyValue(k, id)
	} else {
		if len(columns) > 0 {
			if err := src.Update(ctx, id, columns); err != nil {
				return nil, err
			}
		}
		maps.Copy(target, columns)
	}
	parent, ok := source.NormalizeKey(k, id)
	if !ok {
		return nil, errors.New("brume: the record's key " + strconv.Quote(id) + " is not a valid key")
	}
	if err := f.SaveRelations(ctx, parent); err != nil {
		return nil, err
	}
	fb, err := f.FireSaved(ctx, target)
	if err != nil {
		return nil, err
	}

	locale := a.locale(r)
	message := i18n.T(locale, "form.updated", nil)
	if rec == nil {
		message = i18n.T(locale, "form.created", map[string]string{"name": rt.res.name})
	}
	feedback := feedbackObject(fb)
	if _, ok := feedback["toast"]; !ok {
		feedback["toast"] = map[string]any{"type": "success", "message": message}
	}
	u := a.resourceURLs(rt)
	urls := map[string]any{"list": u.list(), "edit": u.edit(id)}
	if env.Creatable && a.gridEnv(r, rt).Can("create") {
		urls["create"] = u.create()
	}
	return map[string]any{"id": keyValue(k, id), "feedback": feedback, "urls": urls}, nil
}

// cancel is a hook's answer as persist's error: its error, else its Feedback as a cancellation.
func cancel(fb *bpage.Feedback, err error) error {
	if err != nil {
		return err
	}
	return &cancelled{feedback: fb}
}

// feedbackObject is fb as the JSON object it encodes to; {} for nil.
func feedbackObject(fb *bpage.Feedback) map[string]any {
	out := map[string]any{}
	if fb == nil {
		return out
	}
	b, err := json.Marshal(fb)
	if err == nil {
		err = json.Unmarshal(b, &out)
	}
	if err != nil {
		panic(err) // a Feedback is strings and bools: unreachable
	}
	return out
}

// Map only explicit NOT NULL driver failures, after the enclosing transaction rolled back.
func notNullViolation(err error) bool {
	var state interface{ SQLState() string }
	if errors.As(err, &state) && state.SQLState() == "23502" {
		return true
	}
	var sqlite interface{ Code() int }
	if errors.As(err, &sqlite) && sqlite.Code() == 1299 {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "NOT NULL constraint failed:") || (strings.Contains(msg, "Error 1048 (23000)") && strings.Contains(msg, "cannot be null"))
}
