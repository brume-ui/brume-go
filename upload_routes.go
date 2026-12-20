package brume

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/i18n"
	bpage "github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/upload"
)

// previewPath is where a temp image is previewed: <prefix>/_brume/uploads/{token}.
const previewPath = "/_brume/uploads/"

const (
	maxContextBytes = 65536   // rowContext and ancestorSources (UploadController::json)
	multipartSlack  = 1 << 20 // what an upload body may add to the largest maxSize (ruling G3-R9)
	sweepInterval   = time.Hour
	maxNameBytes    = 255
)

// uploadInput is what an upload request's multipart body carried.
type uploadInput struct {
	field, rowContext, ancestors *string
	tooLong                      map[string]bool // a context part over maxContextBytes
	part                         string          // the received file in Temp, "" for none
	size                         int64
	name                         string // clientName of the file name
	rawName                      string // the file name as sent
}

// serveUpload answers POST <uri>[/{id}]/_brume/upload of a Resource (view already checked), in
// brume-laravel's order (C§2.3): the route's ability (create, or update for a record; 403), the
// throttle (60 a minute per user and route; 429), a create upload of a Resource that is not
// Creatable and a record that is not found (404), a record the Resource's EditableRows refuses
// (403), the form is declared for the record, then the body is read under its own limit (the
// largest maxSize + 1 MiB; 413) and judged:
//
//  1. rowContext and ancestorSources, when sent, must be JSON lists of at most 64 KiB
//     (422 "Invalid upload context.");
//  2. field must name a declared upload, markdown or rich text field, a concrete path inside
//     repeater rows (items.2.photo; 422 field "Invalid upload field.");
//  3. ancestorSources must be empty (no relation pickers in this version), and rowContext must
//     name the field's row: a {path, key} per repeater holding it, outermost first, path the
//     repeater's template and key a stored row's or a new row's (422 "Invalid options
//     context."; stored rows Go cannot read are a 500);
//  4. the field and every repeater holding it must be editable for the record (422 field
//     "Invalid upload field.");
//  5. a file is required (422 file);
//  6. Config.Storage must be set (500);
//  7. the file must fit maxSize (422 file);
//  8. its sniffed type must be safe and accepted (422 file "Unsupported file type.").
//
// A markdown or rich text field's image is then judged and stored at once by storeEditorImage.
// An upload field's file waits in Config.UploadTemp under a random name, and the answer is an
// UploadTempResponse whose token binds the user, form, field template, row chain and record.
func (a *Admin) serveUpload(w *sessionWriter, r *http.Request, rt *route, id string) {
	st := a.state(r)
	ctx := r.Context()
	ability := "create"
	if id != "" {
		ability = "update"
	}
	if !a.gridEnv(r, rt).Can(ability) {
		failJSON(w, r, a.ForbiddenPage(r))
		return
	}
	serverError := func(what string, err error) {
		a.logger.Error(what, "err", err, "path", r.URL.Path)
		failJSON(w, r, a.ServerErrorPage(r))
	}
	key := "brume-upload:" + rt.uri + "|" + ability + "|" + auth.Subject(st.user)
	too, retry, err := a.uploadThrottle.TooMany(ctx, key)
	if err != nil {
		serverError("brume: upload throttle", err)
		return
	}
	if too {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(retry.Seconds()))))
		writeJSONError(w, http.StatusTooManyRequests, "Too Many Attempts.")
		return
	}
	if _, _, err := a.uploadThrottle.Hit(ctx, key); err != nil {
		serverError("brume: upload throttle", err)
		return
	}
	a.sweepUploads()

	notFound := func() {
		writeJSONError(w, http.StatusNotFound, i18n.T(st.locale, "error.not_found.message", nil))
	}
	if id == "" && !rt.res.creatable(r) {
		notFound()
		return
	}
	src := a.resourceSource(r, rt)
	if src == nil {
		serverError("brume: resource", errNoSource)
		return
	}
	var rec source.Record
	if id != "" {
		var ok bool
		if id, ok = source.NormalizeKey(src.Key(), id); !ok {
			notFound()
			return
		}
		if rec, err = src.Find(ctx, id); errors.Is(err, source.ErrNotFound) {
			notFound()
			return
		} else if err != nil {
			serverError("brume: resource record", err)
			return
		}
		if !rt.res.mayEdit(r, rec) {
			failJSON(w, r, a.ForbiddenPage(r))
			return
		}
	}
	f, err := a.buildForm(r, rt, rec)
	switch {
	case errors.Is(err, ErrNotFound):
		notFound()
		return
	case errors.Is(err, ErrForbidden):
		failJSON(w, r, a.ForbiddenPage(r))
		return
	case err != nil:
		serverError("brume: build resource form", err)
		return
	}

	limit := f.MaxUploadSize() + multipartSlack
	if r.ContentLength > limit {
		bodyTooLarge(w)
		return
	}
	body := st.rawBody
	if body == nil {
		body = r.Body
	}
	r.Body = http.MaxBytesReader(w.ResponseWriter, body, limit)
	in, err := a.readUpload(r)
	defer func() {
		if in.part != "" {
			_ = a.uploads.Temp.Discard(in.part)
		}
	}()
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		bodyTooLarge(w)
		return
	case err != nil:
		serverError("brume: read upload", err)
		return
	}
	slot, refusal, err := a.judgeUpload(f, a.formEnv(r, rt, src, id), in)
	if err != nil {
		serverError("brume: upload row context", err)
		return
	}
	if refusal != nil {
		refusal.Write(w)
		return
	}
	if slot.RichText && a.cfg.RichText.Sanitize == nil {
		serverError("brume: editor image upload", errors.New("brume: RichText fields need Config.RichText.Sanitize"))
		return
	}
	if a.uploads.Storage == nil {
		serverError("brume: upload", errors.New("brume: upload fields need Config.Storage"))
		return
	}
	var resp map[string]any
	if slot.Editor {
		resp, refusal, err = a.storeEditorImage(ctx, st, rt, slot, &in)
	} else {
		resp, refusal, err = a.keepUpload(ctx, st, rt, slot, id, rec != nil, &in)
	}
	switch {
	case err != nil:
		serverError("brume: store upload", err)
	case refusal != nil:
		refusal.Write(w)
	default:
		writeJSONValue(w, http.StatusOK, resp)
	}
}

func bodyTooLarge(w http.ResponseWriter) {
	writeJSONError(w, http.StatusRequestEntityTooLarge, http.StatusText(http.StatusRequestEntityTooLarge))
}

// readUpload reads the multipart body: the first "file" part with a file name goes to a new temp
// file, the field and context parts are kept (the last of each), anything else is drained. A body
// that is not multipart carries nothing. An error is the size limit's or the disk's.
func (a *Admin) readUpload(r *http.Request) (uploadInput, error) {
	in := uploadInput{tooLong: map[string]bool{}}
	mr, err := r.MultipartReader()
	if err != nil {
		return in, nil
	}
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return in, nil
		}
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				return in, err
			}
			return in, nil // a malformed body: judged with what arrived
		}
		switch name := p.FormName(); {
		case name == "file" && in.part == "" && p.FileName() != "":
			in.rawName = p.FileName()
			in.name = clientName(in.rawName)
			if in.part, in.size, err = a.uploads.Temp.Receive(p); err != nil {
				return in, err
			}
		case name == "field" || name == "rowContext" || name == "ancestorSources":
			b, err := io.ReadAll(io.LimitReader(p, maxContextBytes+1))
			if err != nil {
				return in, err
			}
			s := string(b)
			in.tooLong[name] = len(b) > maxContextBytes
			switch name {
			case "field":
				in.field = &s
			case "rowContext":
				in.rowContext = &s
			default:
				in.ancestors = &s
			}
		default:
			if _, err := io.Copy(io.Discard, p); err != nil {
				return in, err
			}
		}
	}
}

// clientName is the base name of the client's file name (display only, never a path): after the
// last slash or backslash, without control characters, at most 255 bytes; "file" when that is
// empty, "." or "..".
func clientName(s string) string {
	return nameOr(cutName(baseName(s)), "file")
}

// baseName is s after its last slash or backslash, without control characters or invalid UTF-8.
func baseName(s string) string {
	s = s[strings.LastIndexAny(s, `/\`)+1:]
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == utf8.RuneError {
			return -1
		}
		return r
	}, s)
}

// cutName cuts s to at most 255 bytes on a character boundary.
func cutName(s string) string {
	for len(s) > maxNameBytes {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	return s
}

// nameOr is s, or fallback when s is empty, "." or "..".
func nameOr(s, fallback string) string {
	if s == "" || s == "." || s == ".." {
		return fallback
	}
	return s
}

// judgeUpload runs checks 1 to 5 of serveUpload. An error is stored rows Go cannot read (500).
func (a *Admin) judgeUpload(f *form.Form, env form.Env, in uploadInput) (form.UploadSlot, *bpage.ValidationError, error) {
	var rowContext, ancestors []any
	for _, c := range []struct {
		key  string
		raw  *string
		list *[]any
	}{{"rowContext", in.rowContext, &rowContext}, {"ancestorSources", in.ancestors, &ancestors}} {
		if c.raw == nil {
			continue
		}
		var v any
		if in.tooLong[c.key] || json.Unmarshal([]byte(*c.raw), &v) != nil {
			return form.UploadSlot{}, bpage.Invalid(c.key, "Invalid upload context."), nil
		}
		list, ok := v.([]any)
		if !ok {
			// PHP decodes a JSON object to stdClass, which is_array refuses (UploadController::store).
			return form.UploadSlot{}, bpage.Invalid("rowContext", "Invalid upload context."), nil
		}
		*c.list = list
	}
	invalidField := bpage.Invalid("field", "Invalid upload field.")
	if in.field == nil || in.tooLong["field"] {
		return form.UploadSlot{}, invalidField, nil
	}
	chain, chainOK := form.ParseRowContext(rowContext)
	slot, err := f.UploadSlotWithAncestors(env, *in.field, chain, ancestors)
	var invalid *bpage.ValidationError
	switch {
	case errors.Is(err, form.ErrUnknownUploadField):
		return slot, invalidField, nil
	case errors.As(err, &invalid):
		return slot, invalid, nil
	case !chainOK || errors.Is(err, form.ErrInvalidRowContext):
		return slot, bpage.Invalid("rowContext", "Invalid options context."), nil
	case err != nil:
		return slot, nil, err
	case !slot.Editable:
		return slot, invalidField, nil
	case in.part == "":
		return slot, bpage.Invalid("file", i18n.T(env.Locale, "validation.required", map[string]string{"attribute": "file"})), nil
	}
	return slot, nil, nil
}

// keepUpload runs checks 7 and 8 of serveUpload on the received file, then keeps it under its
// temp name and answers its UploadTempResponse. The token binds the user, the form, the field
// template, the row chain and the record (create when edit is false).
func (a *Admin) keepUpload(ctx context.Context, st *reqState, rt *route, slot form.UploadSlot, id string, edit bool, in *uploadInput) (map[string]any, *bpage.ValidationError, error) {
	if in.size > slot.MaxSize {
		msg := i18n.T(st.locale, "form.upload_too_large", map[string]string{"max": humanSize(slot.MaxSize)})
		return nil, bpage.Invalid("file", msg), nil
	}
	file, err := a.uploads.Temp.OpenPart(in.part)
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	mime, ext := upload.Sniff(file, in.size)
	if ext == "" || len(slot.Accept) > 0 && !contains(slot.Accept, mime) {
		return nil, bpage.Invalid("file", "Unsupported file type."), nil
	}
	var digest string
	if p := a.cfg.PrivateUploads; p != nil {
		if p.Validate != nil && p.Validate(ctx, mime, io.NewSectionReader(file, 0, in.size)) != nil {
			return nil, bpage.Invalid("file", "File validation failed."), nil
		}
		digest, err = upload.Digest(file, in.size)
		if err != nil {
			return nil, nil, err
		}
	}
	name, err := a.uploads.Temp.Commit(in.part, ext)
	if err != nil {
		return nil, nil, err
	}
	in.part = name // discarded if sealing fails
	c := upload.Claims{
		Digest: digest, User: auth.Subject(st.user), Form: a.formID(rt.uri), Field: slot.Path, Row: slot.Row, Temp: name,
		Mime: mime, Size: in.size, Name: in.name, Expires: a.uploads.Clock().Add(a.uploads.TTL).UTC().Truncate(time.Second),
	}
	if edit {
		c.Record = &id
	}
	token, err := a.uploads.Tokens.Seal(c)
	if err != nil {
		return nil, nil, err
	}
	in.part = "" // kept
	resp := map[string]any{"token": token, "name": c.Name, "size": c.Size, "mime": mime, "expiresAt": c.Expires.Format(time.RFC3339)}
	if upload.Raster(mime) {
		resp["previewUrl"] = a.url(previewPath + token)
	}
	return resp, nil, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// humanSize is a maxSize for the too-large message: whole megabytes as "10 MB", else kilobytes.
func humanSize(bytes int64) string {
	kb := bytes / 1024
	if kb >= 1024 && kb%1024 == 0 {
		return strconv.FormatInt(kb/1024, 10) + " MB"
	}
	return strconv.FormatInt(kb, 10) + " KB"
}

// servePreview answers GET <prefix>/_brume/uploads/{token} for a signed-in user (brume.auth
// only, no permission): the temp file of a token of this user that has not expired, when it is
// a raster image, with headers that keep the browser from running it. Anything else is a 404.
func (a *Admin) servePreview(w *sessionWriter, r *http.Request, token string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, []string{http.MethodGet, http.MethodHead})
		return
	}
	st := a.state(r)
	c, err := a.uploads.Tokens.Open(token, a.uploads.Clock())
	if err != nil || c.User != auth.Subject(st.user) || !upload.Raster(c.Mime) {
		a.fail(w, r, a.NotFoundPage(r))
		return
	}
	f, err := a.uploads.Temp.Open(c.Temp)
	if err != nil {
		a.fail(w, r, a.NotFoundPage(r))
		return
	}
	defer f.Close()
	if a.uploads.Verify && !c.Matches(f) {
		a.fail(w, r, a.NotFoundPage(r))
		return
	}
	h := w.Header()
	h.Set("Cache-Control", "private, no-store")
	h.Set("Content-Type", c.Mime)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'")
	h.Set("Content-Disposition", "inline")
	if fi, err := f.Stat(); err == nil {
		h.Set("Content-Length", strconv.FormatInt(fi.Size(), 10))
	}
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = io.Copy(w, f)
	}
}

// CleanUploads deletes the temp files of uploads older than Config.UploadTTL (whose tokens have
// expired) from Config.UploadTemp; files whose names Brume did not make are never touched. Run
// it from a scheduler (hourly, say). In private mode this also retries failed
// object deletions. Requests only sweep temporary files, at most once an hour.
func (a *Admin) CleanUploads(ctx context.Context) error {
	err := a.uploads.Temp.Clean(a.uploads.Clock(), a.uploads.TTL)
	if objects, ok := a.uploads.Storage.(protectedObjects); ok {
		return errors.Join(err, objects.retry(ctx))
	}
	return err
}

// sweepUploads runs CleanUploads at most once per sweepInterval; errors are logged.
func (a *Admin) sweepUploads() {
	now := a.uploads.Clock()
	a.sweepMu.Lock()
	if !a.lastSweep.IsZero() && now.Sub(a.lastSweep) < sweepInterval {
		a.sweepMu.Unlock()
		return
	}
	a.lastSweep = now
	a.sweepMu.Unlock()
	if err := a.uploads.Temp.Clean(now, a.uploads.TTL); err != nil {
		a.logger.Error("brume: clean uploads", "err", err)
	}
}
