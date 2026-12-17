package form

import (
	"context"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// Steps renders each top-level section as one page step. Pass false to disable drafts.
func (f *Form) Steps(drafts ...bool) *Form {
	if len(drafts) > 1 {
		panic("brume: Steps accepts at most one boolean")
	}
	r := f.root()
	r.steps = true
	r.drafts = len(drafts) == 0 || drafts[0]
	return f
}
func (f *Form) HasDrafts() bool { return f.root().drafts }
func (f *Form) step(key string) *layoutNode {
	r := f.root()
	if !r.steps {
		return nil
	}
	if r.tabs || r.presentation == "modal" || len(r.nodes) == 0 {
		panic("brume: steps require page sections without tabs")
	}
	var match *layoutNode
	for _, n := range r.nodes {
		section, ok := n.(*layoutNode)
		if !ok || section.kind != "section" {
			panic("brume: only sections can be top-level steps")
		}
		if section.key == key {
			match = section
		}
	}
	return match
}

// ValidateStep uses every submitted value as condition input, but limits
// validation and option lookups to fields in the selected section.
func (f *Form) ValidateStep(ctx context.Context, env Env, key string, values map[string]any) error {
	section := f.step(key)
	missing := page.Invalid("step", "Unknown or hidden step.")
	if section == nil {
		return missing
	}
	vd, err := f.root().newValidation(ctx, env, values, true)
	if err != nil {
		return err
	}
	if section.showWhen != nil {
		visible, err := vd.holds(*section.showWhen, true, false)
		if err != nil {
			return err
		}
		if !visible {
			return missing
		}
	}
	vd.stepFields = map[*Field]bool{}
	var visit func([]node)
	visit = func(nodes []node) {
		for _, n := range nodes {
			switch item := n.(type) {
			case *Field:
				vd.stepFields[item] = true
			case *layoutNode:
				visit(item.children)
			}
		}
	}
	visit(section.children)
	clean, err := vd.run()
	if err != nil {
		return err
	}
	return vd.checkEligibility(clean)
}

// DraftValues whitelists declared writable paths. Passwords, challenges and
// temporary uploads are excluded even in nested rows.
func (f *Form) DraftValues(key string, values map[string]any) (map[string]any, error) {
	if !f.HasDrafts() || f.step(key) == nil {
		return nil, page.Invalid("step", "Unknown step.")
	}
	return f.root().draftFields(values, f.Record()), nil
}

func (f *Form) draftFields(values map[string]any, rec source.Record) map[string]any {
	out := map[string]any{}
	for _, fld := range f.fields {
		if fld.typ == "password" || fld.typ == "captcha" || fld.typ == "upload" || fld.typ == "display" || !fld.isEditable(rec) {
			continue
		}
		value, ok := lookup(values, fld.path())
		if !ok {
			continue
		}
		if sub := fld.rowForm(); sub != nil {
			one := func(item any) map[string]any {
				raw, _ := item.(map[string]any)
				row := sub.draftFields(raw, rec)
				if fld.typ == "relation" {
					if id, ok := raw["id"].(string); ok {
						row["id"] = id
					}
				} else if meta, ok := raw["_brume"].(map[string]any); ok {
					identity := map[string]string{}
					for _, k := range []string{"key", "id"} {
						if s, ok := meta[k].(string); ok {
							identity[k] = s
						}
					}
					row["_brume"] = identity
				}
				return row
			}
			if fld.singleSelection() {
				if value != nil {
					value = one(value)
				}
			} else {
				list, _ := value.([]any)
				rows := make([]any, len(list))
				for i, item := range list {
					rows[i] = one(item)
				}
				value = rows
			}
		}
		dataSet(out, fld.path(), value)
	}
	return out
}
