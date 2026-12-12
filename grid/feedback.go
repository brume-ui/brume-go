package grid

import "github.com/brume-ui/brume-go/page"

// Feedback is what the page does after an action: a toast, a download, then a redirect or a
// refresh. It is page.Feedback, kept here so existing grid code compiles.
type Feedback = page.Feedback

// Toast is feedback showing message as a toast of kind success, error, info or warning; any
// other kind panics. See page.Toast.
func Toast(kind, message string) *Feedback { return page.Toast(kind, message) }

// safeHref reports a URL the page may follow; see page.SafeHref.
func safeHref(href string) bool { return page.SafeHref(href) }
