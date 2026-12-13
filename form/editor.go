package form

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/brume-ui/brume-go/internal/phpval"
	"github.com/brume-ui/brume-go/upload"
)

// markdownMaxLength is a markdown field's default and largest MaxLength (Markdown::MAX_LENGTH).
const markdownMaxLength = 65535

// editorImageTypes are the image types an editor accepts by default and at most, in this order
// (RichText::DEFAULT_ACCEPT; not an image upload's order). SVG is never one of them.
var editorImageTypes = []string{"image/jpeg", "image/png", "image/gif", "image/webp"}

// editorImages are the image options a markdown or rich text field shares (HasEditorImages):
// whether pasted, dropped and toolbar images are uploaded, their types, their largest size and
// the storage directory ("" for brume/<form id>/editor or brume/<form id>/markdown).
type editorImages struct {
	on       bool
	accept   []string
	maxBytes int64
	dir      string
}

// newEditorField is a markdown or rich text field with the default image options, images on or
// off as imagesOn says (on for rich text, off for markdown).
func newEditorField(typ, name, label string, imagesOn bool) *Field {
	fld := newField(typ, name, label)
	fld.images = editorImages{
		on:       imagesOn,
		accept:   slices.Clone(editorImageTypes),
		maxBytes: defaultMaxSizeKB * 1024,
	}
	return fld
}

// isEditor reports whether the field is a markdown or rich text field.
func (fld *Field) isEditor() bool { return fld.typ == "markdown" || fld.typ == "richText" }

// Markdown is Markdown source edited with a text area, toolbar and preview. The server stores the
// text and never renders it. Line endings are stored as "\n"; a value JavaScript's trim() empties
// is null, any other text is kept as is. MaxLength counts characters of that text (65535 by
// default and at most). Images turns image uploads on (they need Env.FormID).
func (f *Form) Markdown(name, label string) *Field {
	return f.add(newEditorField("markdown", name, label, false))
}

// Height is an editor's height in pixels, 120 to 2000 (markdown, rich text), or a map's, 160 to
// 800.
func (fld *Field) Height(px int) *Field {
	fld.only("Height", "markdown", "richText", "map")
	if fld.typ == "map" {
		if px < 160 || px > 800 {
			panic("brume: Map height must be between 160 and 800.")
		}
	} else if px < 120 || px > 2000 {
		panic("brume: Editor height must be between 120 and 2000.")
	}
	fld.schema.set("height", px)
	return fld
}

// Images lets a markdown field upload pasted, dropped and toolbar images (off by default). The
// form then needs Env.FormID.
func (fld *Field) Images() *Field {
	fld.only("Images", "markdown")
	fld.images.on = true
	return fld
}

// WithoutImages stops a rich text field uploading pasted and dropped images (on by default);
// inserting an image by URL stays possible.
func (fld *Field) WithoutImages() *Field {
	fld.only("WithoutImages", "richText")
	fld.images.on = false
	return fld
}

// ImageDirectory is where an editor's images are stored in Config.Storage: a relative path
// without "." or ".." segments (brume/<form id>/editor for rich text, brume/<form id>/markdown
// for markdown, by default).
func (fld *Field) ImageDirectory(dir string) *Field {
	fld.only("ImageDirectory", "markdown", "richText")
	if !upload.SafePath(dir) {
		panic(`brume: Editor image directory must be a relative path without "." or ".." segments.`)
	}
	fld.images.dir = dir
	return fld
}

// EditorImages are a markdown or rich text field's image options: whether images are uploaded,
// the accepted types, the largest file in bytes, and the declared directory ("" for the default,
// brume/<form id>/editor or brume/<form id>/markdown).
//
// Plumbing used by brume.Admin's upload endpoint; hosts declare forms through the builder
// methods only. These may change before v0.2.
func (fld *Field) EditorImages() (on bool, accept []string, maxBytes int64, dir string) {
	fld.only("EditorImages", "markdown", "richText")
	im := fld.images
	return im.on, slices.Clone(im.accept), im.maxBytes, im.dir
}

// imageDirFor is the directory an editor's images go to for a form id: the declared one, else
// brume/<form id>/editor (rich text) or brume/<form id>/markdown.
func (fld *Field) imageDirFor(formID string) string {
	if fld.images.dir != "" {
		return fld.images.dir
	}
	segment := "editor"
	if fld.typ == "markdown" {
		segment = "markdown"
	}
	return "brume/" + formID + "/" + segment
}

// editorAccept is Accept on an editor (HasEditorImages::accept): each type lowercased and
// trimmed, one of editorImageTypes, duplicates dropped; never empty.
func (fld *Field) editorAccept(mimes []string) {
	if len(mimes) == 0 {
		if fld.typ == "richText" {
			panic("brume: Editor image types cannot be empty; use withoutImages() to disable images.")
		}
		panic("brume: Editor image types cannot be empty; leave out images() to disable them.")
	}
	accept := make([]string, 0, len(mimes))
	for _, m := range mimes {
		m = strings.ToLower(phpval.PHPTrim(m))
		if !slices.Contains(editorImageTypes, m) {
			panic("brume: Editor images must be image/jpeg, image/png, image/gif or image/webp; SVG is never accepted.")
		}
		if !slices.Contains(accept, m) {
			accept = append(accept, m)
		}
	}
	fld.images.accept = accept
}

// imagesSchema is the FieldDef's images option, nil while images are off.
func (fld *Field) imagesSchema() *obj {
	if !fld.images.on {
		return nil
	}
	return newObj().set("accept", slices.Clone(fld.images.accept)).set("maxSize", fld.images.maxBytes)
}

// markdownCanonical is Markdown::canonicalInput: CRLF and lone CR become LF, and a string
// JavaScript's trim() empties is null. Anything else is returned as is.
func markdownCanonical(v any) any {
	s, ok := v.(string)
	if !ok {
		return v
	}
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	if phpval.JSTrim(s) == "" {
		return nil
	}
	return s
}

// validUTF8 is the markdown encoding rule: a string must be valid UTF-8 (anything else passes).
func validUTF8(v any) bool {
	s, ok := v.(string)
	return !ok || utf8.ValidString(s)
}

// editorText is an editor value as a string (Markdown::normalizeValue, RichText::string): a
// string as stored, a number or a time (PHP DATE_ATOM) or a fmt.Stringer as a string, anything
// else null. Markdown hydrates with it; rich text hydrates and fills with it.
func editorText(v any) any {
	switch x := v.(type) {
	case string:
		return x
	case time.Time:
		return x.Format("2006-01-02T15:04:05-07:00")
	case fmt.Stringer:
		return x.String()
	case bool:
		return nil
	}
	if n := numberValue(v); n != nil {
		return phpval.String(n)
	}
	return nil
}
