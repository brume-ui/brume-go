package page

import (
	"maps"
	"slices"
)

func notice(kind, tone, title, text string) Node {
	if tone == "" {
		tone = "info"
	}
	if !slices.Contains([]string{"info", "success", "warning", "danger", "neutral", "accent"}, tone) {
		panic("brume: unknown notice tone")
	}
	n := Node{"type": kind, "tone": tone, "text": text}
	if title != "" {
		n["title"] = title
	}
	return n
}

func Alert(tone, title, text string) Node   { return notice("alert", tone, title, text) }
func Callout(tone, title, text string) Node { return notice("callout", tone, title, text) }
func Markdown(text string) Node             { return Node{"type": "markdown", "text": text} }
func Code(code, language string) Node {
	n := Node{"type": "code", "code": code}
	if language != "" {
		n["language"] = language
	}
	return n
}
func Text(text string) Node { return Node{"type": "text", "text": text} }
func Divider() Node         { return Node{"type": "divider"} }
func Card(title string, children ...Node) Node {
	if children == nil {
		children = []Node{}
	}
	return Node{"type": "card", "title": title, "children": children}
}

type Tab struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Children []Node `json:"children"`
}

func Tabs(key string, tabs ...Tab) Node {
	if key == "" || len(tabs) == 0 {
		panic("brume: tabs need a key and at least one tab")
	}
	seen := map[string]bool{}
	tabs = slices.Clone(tabs)
	for i, t := range tabs {
		if t.Key == "" || seen[t.Key] {
			panic("brume: missing or duplicate tab key")
		}
		seen[t.Key] = true
		if t.Children == nil {
			tabs[i].Children = []Node{}
		}
	}
	return Node{"type": "tabs", "key": key, "tabs": tabs}
}

func Modal(label, title string, children ...Node) Node {
	if children == nil {
		children = []Node{}
	}
	return Node{"type": "modal", "trigger": Node{"label": label}, "title": title, "children": children}
}
func DialogForm(label, url string) Node {
	return Node{"type": "dialogForm", "trigger": Node{"label": label}, "url": url}
}
func DialogTable(label, title, url string) Node {
	return Node{"type": "dialogTable", "trigger": Node{"label": label}, "title": title, "url": url}
}

// Grid marks the one list on a GridLayout page.
func Grid() Node { return Node{"type": "grid"} }

// Form embeds an existing resource's form envelope, preserving its submit URL.
func Form(envelope map[string]any, followAfter bool) Node {
	form := maps.Clone(envelope)
	if form["type"] != "form" {
		panic("brume: expected a form envelope")
	}

	return Node{"type": "form", "form": form, "followAfter": followAfter}
}
func LazyModal(label, title, url string) Node {
	return Node{"type": "modal", "trigger": Node{"label": label}, "title": title, "lazyUrl": url}
}

// GridCount counts grid positions, including nested cards, tabs and columns.
func GridCount(body []Node) int {
	count := 0
	for _, n := range body {
		switch n["type"] {
		case "grid":
			count++
		case "card":
			children, _ := n["children"].([]Node)
			count += GridCount(children)
		case "tabs":
			tabs, _ := n["tabs"].([]Tab)
			for _, tab := range tabs {
				count += GridCount(tab.Children)
			}
		case "row":
			cols, _ := n["columns"].([]LayoutColumn)
			for _, col := range cols {
				count += GridCount(col.Children)
			}
		}
	}
	return count
}
