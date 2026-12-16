package brume

import widgets "github.com/brume-ui/brume-go/page"

// CustomPage builds a page of widgets from the page package.
func CustomPage(title string, body ...widgets.Node) PageNode {
	if body == nil {
		body = []widgets.Node{}
	}
	return PageNode{"type": "page", "title": title, "body": body}
}
