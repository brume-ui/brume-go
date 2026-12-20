package brume

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/internal/phpval"
	bpage "github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/upload"
)

// storeEditorImage judges and stores an image pasted, dropped or picked in a markdown or rich
// text field (RichTextImages::store), after serveUpload's route and field checks. In this order:
//
//  1. the field's images must be on (422 file form.rich_text_images_disabled);
//  2. the file must fit the field's MaxSize (422 file form.upload_too_large);
//  3. its sniffed type must be safe, not SVG, and accepted, and
//  4. its header must give a size as that type (422 file form.upload_type, naming the accepted
//     types);
//  5. neither side may exceed Config.MaxImageDimension (422 file
//     form.rich_text_image_dimensions);
//  6. the field's directory must be a safe path (500);
//
// then the file is stored permanently in Config.Storage as <dir>/<uuid>.<sniffed ext>: no temp
// file, no token, no archive. A Storage URL the page may not follow (page.SafeHref) deletes the
// file again (422 file form.rich_text_no_public_url). The answer is a RichTextImageResponse: the
// URL, and the client's base name (trimmed, "image" when empty, "." or "..") as an alt text.
func (a *Admin) storeEditorImage(ctx context.Context, st *reqState, rt *route, slot form.UploadSlot, in *uploadInput) (map[string]any, *bpage.ValidationError, error) {
	refuse := func(key string, params map[string]string) (map[string]any, *bpage.ValidationError, error) {
		return nil, bpage.Invalid("file", i18n.T(st.locale, key, params)), nil
	}
	if !slot.Images {
		return refuse("form.rich_text_images_disabled", nil)
	}
	if in.size > slot.MaxSize {
		return refuse("form.upload_too_large", map[string]string{"max": humanSize(slot.MaxSize)})
	}
	file, err := a.uploads.Temp.OpenPart(in.part)
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	types := make([]string, len(slot.Accept))
	for i, m := range slot.Accept {
		types[i] = strings.ToUpper(strings.TrimPrefix(m, "image/"))
	}
	badType := map[string]string{"types": strings.Join(types, ", ")}
	mime, ext := upload.Sniff(file, in.size)
	if ext == "" || ext == "svg" || strings.Contains(mime, "svg") || !contains(slot.Accept, mime) {
		return refuse("form.upload_type", badType)
	}
	w, h, ok := upload.ImageSize(file, in.size, mime)
	if !ok {
		return refuse("form.upload_type", badType)
	}
	if limit := a.cfg.MaxImageDimension; max(w, h) > limit {
		return refuse("form.rich_text_image_dimensions", map[string]string{"max": strconv.Itoa(limit)})
	}
	dir := strings.Trim(slot.ImageDir(a.formID(rt.uri)), "/")
	if !upload.SafePath(dir) {
		return nil, nil, errors.New("brume: unsafe editor image directory")
	}
	path := dir + "/" + newUUID() + "." + ext
	if p := a.cfg.PrivateUploads; p != nil && p.Validate != nil && p.Validate(ctx, mime, io.NewSectionReader(file, 0, in.size)) != nil {
		return nil, bpage.Invalid("file", "File validation failed."), nil
	}
	if err := a.uploads.Storage.Put(ctx, path, io.NewSectionReader(file, 0, in.size)); err != nil {
		return nil, nil, err
	}
	url := a.uploads.Storage.URL(path)
	if url == "" || !bpage.SafeHref(url) {
		a.uploads.DeleteStored(ctx, []string{path})
		return refuse("form.rich_text_no_public_url", nil)
	}
	name := nameOr(cutName(phpval.PHPTrim(baseName(in.rawName))), "image")
	return map[string]any{"url": url, "name": name}, nil, nil
}
