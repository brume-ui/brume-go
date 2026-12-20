package form

import (
	"context"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/upload"
	"strconv"
	"time"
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
	return f.root().draftFields(values, f.Record(), false), nil
}

func (f *Form) draftFields(values map[string]any, rec source.Record, attachments bool) map[string]any {
	out := map[string]any{}
	for _, fld := range f.fields {
		if fld.typ == "password" || fld.typ == "captcha" || fld.typ == "upload" && !attachments || fld.typ == "display" || !fld.isEditable(rec) {
			continue
		}
		value, ok := lookup(values, fld.path())
		if !ok {
			continue
		}
		if sub := fld.rowForm(); sub != nil {
			one := func(item any) map[string]any {
				raw, _ := item.(map[string]any)
				row := sub.draftFields(raw, rec, attachments)
				if fld.typ == "relation" {
					if id, ok := raw["id"].(string); ok {
						row["id"] = id
					}
				} else if meta, ok := raw["_brume"].(map[string]any); ok {
					identity := map[string]any{}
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

func (f *Form) DraftWithUploads(key string, values map[string]any, env Env, until time.Time, preview func(string) string) (map[string]any, map[string]any, error) {
	if !f.HasDrafts() || f.step(key) == nil {
		return nil, nil, page.Invalid("step", "Unknown step.")
	}
	filtered := f.root().draftFields(values, f.Record(), true)
	uploads, err := f.DraftAttachments(env, filtered, until, preview)
	return filtered, uploads, err
}

// DraftAttachments revalidates field, row chain, owner and record before renewing
// any token. Missing or expired uploads are discarded when restoring a draft.
func (f *Form) DraftAttachments(env Env, values map[string]any, until time.Time, preview func(string) string) (map[string]any, error) {
	uploads := map[string]any{}
	var walk func(*Form, map[string]any, string, string, []rowRef) error
	walk = func(form *Form, raw map[string]any, prefix, template string, chain []rowRef) error {
		for _, field := range form.root().fields {
			value, ok := lookup(raw, field.path())
			if !ok {
				continue
			}
			path := prefix + field.path()
			name := template + field.path()
			if field.typ == "upload" {
				items, _ := value.([]any)
				if !field.multiple() {
					items = []any{value}
				}
				var kept []any
				for _, v := range items {
					item, ok := v.(map[string]any)
					if !ok {
						continue
					}
					if p, ok := item["path"].(string); ok && p != "" {
						if len(chain) == 0 {
							stored, err := field.uploadValue(f.Record(), env)
							if err != nil {
								return err
							}
							choices, ok := stored.([]any)
							if !ok {
								choices = []any{stored}
							}
							for _, entry := range choices {
								if file, ok := entry.(map[string]any); ok && file["path"] == p {
									kept = append(kept, file)
									break
								}
							}
						} else if upload.SafePath(p) {
							// Nested ownership is checked against the scoped row when archiving.
							kept = append(kept, map[string]any{"path": p})
						}
						continue
					}
					u := env.Uploads
					if u == nil || u.Tokens == nil || env.User == nil {
						continue
					}
					slot := uploadSlotAt{template: name, chain: chain}
					c, valid := slot.claims(env, item["token"], nil)
					if !valid {
						continue
					}
					if u.Verify {
						f, err := u.Temp.Open(c.Temp)
						if err != nil {
							continue
						}
						ok := c.Matches(f)
						f.Close()
						if !ok {
							continue
						}
					}
					token := item["token"].(string)
					if !until.IsZero() && until.After(c.Expires) {
						c.Expires = until
						if err := u.Temp.Retain(c.Temp, until, u.TTL); err != nil {
							return err
						}
						var err error
						token, err = u.Tokens.Seal(c)
						if err != nil {
							return err
						}
					}
					key := path
					if field.multiple() {
						key += "." + strconv.Itoa(len(kept))
					}
					meta := map[string]any{"name": c.Name, "token": token, "size": c.Size, "mime": c.Mime, "expiresAt": c.Expires}
					if upload.Raster(c.Mime) && preview != nil {
						meta["previewUrl"] = preview(token)
					}
					uploads[key] = meta
					kept = append(kept, map[string]any{"token": token})
				}
				var result any
				if field.multiple() {
					if kept == nil {
						kept = []any{}
					}
					result = kept
				} else if len(kept) > 0 {
					result = kept[0]
				}
				dataSet(raw, field.path(), result)
			} else if sub := field.rowForm(); sub != nil {
				list, _ := value.([]any)
				if field.singleSelection() && value != nil {
					list = []any{value}
				}
				for index, v := range list {
					row, _ := v.(map[string]any)
					meta, _ := row["_brume"].(map[string]any)
					key, _ := meta["key"].(string)
					id, _ := meta["id"].(string)
					if field.typ == "relation" {
						id, _ = row["id"].(string)
						key = id
					}
					child := path + "." + strconv.Itoa(index) + "."
					if field.singleSelection() {
						child = path + "."
					}
					if err := walk(sub, row, child, field.rowPrefix(name), append(chain, rowRef{Path: name, Key: key, ID: id})); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}
	return uploads, walk(f, values, "", "", nil)
}
