package grid

import (
	"encoding/json"
	"regexp"
	"slices"

	"github.com/brume-ui/brume-go/source"
)

// CheckboxEditor stores a list of declared option values as JSON.
func CheckboxEditor(opts ...Option) Editor { return choiceEditor("checkbox", opts) }

// TagsEditor accepts free text. Options are suggestions, not an allowlist.
func TagsEditor(opts ...Option) Editor { return Editor{typ: "tags", options: slices.Clone(opts)} }

// CustomEditor binds a registered component to a scalar database value.
// validate is mandatory because the component cannot enforce server rules.
func CustomEditor(name string, props map[string]any, validate Rule) Editor {
	if name == "" || validate == nil {
		panic("brume: custom editor needs a component and a validation rule")
	}
	component := map[string]any{"type": "component", "name": name}
	if props != nil {
		component["props"] = props
	}
	return Editor{typ: "custom", component: component, validate: validate}
}

type SwitchKey struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

var switchField = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// SwitchGroup writes exactly the declared attributes together, using the column's permission.
func (c *Column) SwitchGroup(keys ...SwitchKey) *Column {
	if len(keys) == 0 {
		panic("brume: switch group needs keys")
	}
	seen := map[string]bool{}
	for _, k := range keys {
		if k.Key == "id" || !switchField.MatchString(k.Key) || seen[k.Key] {
			panic("brume: invalid switch key " + k.Key)
		}
		seen[k.Key] = true
	}
	return c.Editable(Editor{typ: "switchGroup", keys: slices.Clone(keys)})
}

func (e Editor) validGroup(v any) bool {
	m, ok := v.(map[string]any)
	if !ok || len(m) != len(e.keys) {
		return false
	}
	for _, k := range e.keys {
		if !phpBoolean(m[k.Key]) {
			return false
		}
	}
	return true
}

func (e Editor) validItems(v any) bool {
	items, ok := v.([]any)
	if !ok {
		return false
	}
	for _, item := range items {
		if e.typ == "tags" {
			if _, ok := item.(string); !ok {
				return false
			}
		} else if _, ok := e.matchOption(item); !ok {
			return false
		}
	}
	return true
}

func (e Editor) listJSON(v any) string {
	items := v.([]any)
	out := make([]string, len(items))
	for i, item := range items {
		if e.typ == "tags" {
			out[i] = item.(string)
		} else {
			out[i], _ = e.matchOption(item)
		}
	}
	b, _ := json.Marshal(out)
	return string(b)
}

func storedList(v any) any {
	var data []byte
	switch x := v.(type) {
	case string:
		data = []byte(x)
	case []byte:
		data = x
	default:
		return v
	}
	var values []string
	if json.Unmarshal(data, &values) != nil {
		return nil
	}
	return values
}

func (c *Column) cellChanges(v any) source.Record {
	if c.editor.typ != "switchGroup" {
		return source.Record{c.key: c.editor.saved(v)}
	}
	m := v.(map[string]any)
	changes := source.Record{}
	for _, k := range c.editor.keys {
		changes[k.Key] = phpTruthy(m[k.Key])
	}
	return changes
}
