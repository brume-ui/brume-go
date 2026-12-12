package upload

import (
	"archive/zip"
	"bytes"
	"io"
	"mime"
	"net/http"
	"strings"
)

// safeTypes is the safe list (ruling G3-R10): the sniffed types a file may be stored as, and the
// extension it gets. brume-laravel's safe_extensions are jpg jpeg png webp gif pdf txt csv zip gz
// tar 7z rar doc docx xls xlsx ppt pptx odt ods odp rtf mp3 mp4 wav ogg webm; Go's sniffing
// (http.DetectContentType plus the OOXML/ODF check below) cannot recognise 7z, tar, rtf or the
// pre-2007 Office formats, so those are refused, and CSV and RTF sniff as text/plain (.txt).
var safeTypes = map[string]string{
	"image/jpeg":         "jpg",
	"image/png":          "png",
	"image/webp":         "webp",
	"image/gif":          "gif",
	"application/pdf":    "pdf",
	"text/plain":         "txt",
	"application/zip":    "zip",
	"application/x-gzip": "gz",

	"application/x-rar-compressed": "rar",
	"audio/mpeg":                   "mp3",
	"video/mp4":                    "mp4",
	"audio/wave":                   "wav",
	"application/ogg":              "ogg",
	"video/webm":                   "webm",

	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   "docx",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         "xlsx",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": "pptx",
	"application/vnd.oasis.opendocument.text":                                   "odt",
	"application/vnd.oasis.opendocument.spreadsheet":                            "ods",
	"application/vnd.oasis.opendocument.presentation":                           "odp",
}

// ooxmlParts are the top-level folders that make a zip an Office Open XML document.
var ooxmlParts = map[string]string{
	"word/": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	"xl/":   "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	"ppt/":  "application/vnd.openxmlformats-officedocument.presentationml.presentation",
}

// Sniff reads the content of a file of size bytes and returns its type, judged from the bytes
// only (never the client's name or Content-Type), and the extension it is stored with: "" when
// the type is not on the safe list.
//
// The type is http.DetectContentType's, without parameters, with three changes: a zip holding
// word/, xl/ or ppt/ is the matching OOXML type, a zip whose mimetype entry names an
// OpenDocument type is that type, and text starting with "<" (markup DetectContentType does not
// name, such as SVG) is "text/markup", which is never safe.
func Sniff(r io.ReaderAt, size int64) (mimeType, ext string) {
	head := make([]byte, 512)
	n, _ := r.ReadAt(head, 0)
	head = head[:n]
	mimeType, _, _ = mime.ParseMediaType(http.DetectContentType(head))
	switch mimeType {
	case "application/zip":
		mimeType = zipType(r, size)
	case "text/plain":
		if t := bytes.TrimLeft(head, "\t\n\x0c\r \xef\xbb\xbf"); len(t) > 0 && t[0] == '<' {
			mimeType = "text/markup"
		}
	}
	return mimeType, safeTypes[mimeType]
}

// zipType is the OOXML or OpenDocument type of a zip, else application/zip.
func zipType(r io.ReaderAt, size int64) string {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return "application/zip"
	}
	for _, f := range zr.File {
		for prefix, t := range ooxmlParts {
			if strings.HasPrefix(f.Name, prefix) {
				return t
			}
		}
		if f.Name == "mimetype" {
			rc, err := f.Open()
			if err != nil {
				continue
			}
			b, _ := io.ReadAll(io.LimitReader(rc, 128))
			rc.Close()
			if t := string(bytes.TrimSpace(b)); strings.HasPrefix(t, "application/vnd.oasis.opendocument.") && safeTypes[t] != "" {
				return t
			}
		}
	}
	return "application/zip"
}
