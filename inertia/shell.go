package inertia

import (
	"html"
	"html/template"
	"strings"
)

// Shell holds the values of the HTML document that hosts the Inertia app.
// AssetTags is trusted markup (see assets.Tags); everything else is escaped.
type Shell struct {
	Lang, Accent, Title string
	AssetTags           template.HTML
	Nonce               string
}

// The colour-scheme bootstrap is copied from brume-laravel's app.blade.php.
const schemeScript = `(function(){try{var s=localStorage.getItem('brume.color-scheme');if(s==='light'||s==='dark'){document.documentElement.dataset.theme=s;}}catch(e){}})();`

// render builds the document by hand with html.EscapeString: html/template's
// CSS filter would rewrite a valid accent value inside the style attribute,
// and every dynamic value here sits in an attribute or text context anyway.
func (s Shell) render(pageJSON string) []byte {
	e := html.EscapeString
	var b strings.Builder
	b.WriteString("<!DOCTYPE html>\n")
	b.WriteString(`<html lang="` + e(s.Lang) + `" style="--br-accent-custom: ` + e(s.Accent) + `">` + "\n<head>\n    ")
	b.WriteString("<script")
	if s.Nonce != "" {
		b.WriteString(` nonce="` + e(s.Nonce) + `"`)
	}
	b.WriteString(">" + schemeScript + "</script>\n")
	b.WriteString(`    <meta charset="utf-8">` + "\n")
	b.WriteString(`    <meta name="viewport" content="width=device-width, initial-scale=1">` + "\n")
	b.WriteString("    <title inertia>" + e(s.Title) + "</title>\n")
	b.WriteString("    " + string(s.AssetTags) + "\n</head>\n")
	b.WriteString(`<body style="background-color: var(--br-surface-canvas)">` + "\n")
	b.WriteString(`    <div id="app" data-page="` + e(pageJSON) + `"></div>` + "\n</body>\n</html>\n")
	return []byte(b.String())
}
