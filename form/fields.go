package form

import (
	"strconv"

	"github.com/brume-ui/brume-go/i18n"
)

// defaultMaxSizeKB is the default upload limit (brume-laravel's brume.uploads.max_size).
const defaultMaxSizeKB = 10240

// imageTypes are the types an image field accepts by default.
var imageTypes = []string{"image/jpeg", "image/png", "image/webp", "image/gif"}

// Each constructor declares a field in this scope; an empty label is the name as a headline
// ("first_name" → "First Name").

// Text is a one-line text input.
func (f *Form) Text(name, label string) *Field { return f.add(newField("text", name, label)) }

// Textarea is a multi-line text input.
func (f *Form) Textarea(name, label string) *Field { return f.add(newField("textarea", name, label)) }

// Email is a text input that must hold an email address.
func (f *Form) Email(name, label string) *Field { return f.add(newField("email", name, label)) }

// URL is a text input that must hold an http or https address.
func (f *Form) URL(name, label string) *Field { return f.add(newField("url", name, label)) }

// Password is a password input. It always loads empty, a blank value leaves the stored one
// unchanged, and it needs Hash.
func (f *Form) Password(name, label string) *Field { return f.add(newField("password", name, label)) }

// Hidden is a value the form carries without showing it. It is written like any other field.
func (f *Form) Hidden(name, label string) *Field { return f.add(newField("hidden", name, label)) }

// Display shows a value as text; it is never written.
func (f *Form) Display(name, label string) *Field { return f.add(newField("display", name, label)) }

// IDField shows the record's key on the edit page (name "id" and label "ID" when empty). It is
// left out of the create page.
func (f *Form) IDField(name, label string) *Field {
	if name == "" {
		name = "id"
	}
	if label == "" {
		label = "ID"
	}
	fld := newField("display", name, label)
	fld.idField = true
	return f.add(fld)
}

// Color is a colour picker. A value is "#rgb" or "#rrggbb" ("#rgba" and "#rrggbbaa" too with
// Alpha), stored lowercase and in full ("#ABC" is written "#aabbcc"); it is shown as stored.
func (f *Form) Color(name, label string) *Field { return f.add(newField("color", name, label)) }

// Tel is a telephone number, checked against a Taiwanese pattern (Pattern replaces it) and stored
// trimmed.
func (f *Form) Tel(name, label string) *Field { return f.add(newField("tel", name, label)) }

// Mobile is a Taiwanese mobile number, 09 then eight digits (Pattern replaces the check).
func (f *Form) Mobile(name, label string) *Field { return f.add(newField("mobile", name, label)) }

// Ip is an IPv4 or IPv6 address (see V4 and V6), stored trimmed. As PHP's filter_var, it refuses
// IPv4 octets with a leading zero, zone ids, brackets, ports and prefixes. The address is checked
// on the server only.
func (f *Form) Ip(name, label string) *Field { return f.add(newField("ip", name, label)) }

// Icon is a lucide icon name in kebab-case, at most 64 characters. An unknown name is kept unless
// Icons restricts the choice.
func (f *Form) Icon(name, label string) *Field { return f.add(newField("icon", name, label)) }

// Autocomplete is free text with suggestions: static ones (Suggestions) or a remote source
// (Remote). Suggestions never restrict the value. The label is required.
func (f *Form) Autocomplete(name, label string) *Field {
	if label == "" {
		panic("brume: an autocomplete field needs a label (" + name + ")")
	}
	return f.add(newField("autocomplete", name, label))
}

// Number is a whole-number input.
func (f *Form) Number(name, label string) *Field { return f.add(newField("number", name, label)) }

// Decimal is a decimal input with 2 fraction digits (see Decimals). Its value is a string.
func (f *Form) Decimal(name, label string) *Field {
	fld := newField("decimal", name, label)
	fld.schema.set("decimals", 2)
	return f.add(fld)
}

// Currency is an amount with no fraction digits and the symbol NT$ (see Decimals and Symbol).
func (f *Form) Currency(name, label string) *Field {
	fld := newField("currency", name, label)
	fld.schema.set("decimals", 0).set("symbol", "NT$")
	return f.add(fld)
}

// Rate is a percentage: a decimal string like Decimal, shown with a % suffix, with no fraction
// digits by default (see Decimals, Min and Max).
func (f *Form) Rate(name, label string) *Field {
	fld := newField("rate", name, label)
	fld.schema.set("decimals", 0)
	return f.add(fld)
}

// Slider is a number on the grid min + k×step, from 0 to 100 in steps of 1 unless Min, Max and
// Step say otherwise. A value off the grid is refused, never rounded.
func (f *Form) Slider(name, label string) *Field {
	fld := newField("slider", name, label)
	lo, hi := 0.0, 100.0
	fld.min, fld.max = &lo, &hi
	fld.schema.set("min", 0).set("max", 100).set("step", 1)
	return f.add(fld)
}

// Time is a 24-hour time, "HH:mm" or "HH:mm:ss" whatever Seconds says, stored "HH:mm:ss". It
// reads back "HH:mm" without Seconds only when that loses nothing: a stored "09:05:30" stays so.
func (f *Form) Time(name, label string) *Field { return f.add(newField("time", name, label)) }

// Month is a select of the months "1" to "12", labelled in the page's locale. The month is stored
// as an int (7) and reads back as a string ("7").
func (f *Form) Month(name, label string) *Field {
	fld := newField("select", name, label)
	fld.variant, fld.monthLabels = "month", true
	fld.schema.set("options", monthOptions(""))
	return f.add(fld)
}

// Year is a whole-number input from 1900 to 2100 (Min and Max change the bounds).
func (f *Form) Year(name, label string) *Field { return f.Number(name, label).Min(1900).Max(2100) }

// Timezone is a searchable select of PHP's time-zone identifiers (DateTimeZone::listIdentifiers),
// the identifier itself stored.
func (f *Form) Timezone(name, label string) *Field {
	fld := newField("select", name, label)
	fld.variant = "timezone"
	options := make([]Option, len(timezoneIDs))
	for i, id := range timezoneIDs {
		options[i] = Option{Value: id, Label: id}
	}
	return f.add(fld.Options(options...).Searchable())
}

// monthOptions are a Month's choices, labelled in locale.
func monthOptions(locale string) []any {
	list := make([]any, 12)
	for i := range list {
		n := strconv.Itoa(i + 1)
		list[i] = newObj().set("value", n).set("label", i18n.T(locale, "form.months."+n, nil))
	}
	return list
}

// Date is a date input (Y-m-d).
func (f *Form) Date(name, label string) *Field { return f.add(newField("date", name, label)) }

// Datetime is a date and time input, to the minute (Y-m-dTH:i).
func (f *Form) Datetime(name, label string) *Field { return f.add(newField("datetime", name, label)) }

// DateRange is a pair of dates stored in two columns.
func (f *Form) DateRange(name, label, startColumn, endColumn string) *Field {
	return f.add(rangeField("dateRange", name, label, startColumn, endColumn))
}

// DatetimeRange is a pair of date-times stored in two columns.
func (f *Form) DatetimeRange(name, label, startColumn, endColumn string) *Field {
	return f.add(rangeField("datetimeRange", name, label, startColumn, endColumn))
}

// Range is a pair of decimals stored in two columns, each bound optional, the end never below the
// start. The bounds have no fraction digits by default (see Decimals) and are stored as canonical
// decimal strings ("1.5" with Decimals(2) is "1.50").
func (f *Form) Range(name, label, startColumn, endColumn string) *Field {
	fld := rangeField("range", name, label, startColumn, endColumn)
	fld.schema.set("decimals", 0)
	return f.add(fld)
}

// TimeRange is a pair of 24-hour times stored in two columns as Time stores one ("HH:mm:ss"). The
// end may be before the start: an overnight range such as 22:00–06:00 is allowed.
func (f *Form) TimeRange(name, label, startColumn, endColumn string) *Field {
	return f.add(rangeField("timeRange", name, label, startColumn, endColumn))
}

// rangeField is a two-bound field of type typ: its value is {start, end}, each bound stored in its
// own column.
func rangeField(typ, name, label, start, end string) *Field {
	if label == "" {
		panic("brume: a " + typ + " field needs a label (" + name + ")")
	}
	assertPath(start)
	assertPath(end)
	fld := newField(typ, name, label)
	fld.startColumn, fld.endColumn = start, end
	return fld
}

// Select is a single choice from Options.
func (f *Form) Select(name, label string) *Field { return f.add(choiceField("select", name, label)) }

// MultipleSelect is several choices from Options, stored as a JSON array.
func (f *Form) MultipleSelect(name, label string) *Field {
	return f.add(choiceField("multipleSelect", name, label))
}

// Radio is a single choice from Options, shown as radio buttons.
func (f *Form) Radio(name, label string) *Field { return f.add(choiceField("radio", name, label)) }

// Checkbox is several choices from Options, shown as checkboxes and stored as a JSON array.
func (f *Form) Checkbox(name, label string) *Field {
	return f.add(choiceField("checkbox", name, label))
}

func choiceField(typ, name, label string) *Field {
	fld := newField(typ, name, label)
	fld.schema.set("options", []any{})
	return fld
}

// Switch is an on/off toggle, stored as a bool.
func (f *Form) Switch(name, label string) *Field { return f.add(newField("switch", name, label)) }

// Tags is a list of free-text tags (Options are suggestions), stored as a JSON array.
func (f *Form) Tags(name, label string) *Field { return f.add(newField("tags", name, label)) }

// KeyValue is an ordered list of key and value pairs, the wire value [{"key","value"}...]. Keys
// are JS-trimmed and must be unique and non-empty; a row with neither key nor value is dropped.
// It is stored as one JSON object string with the keys in submitted order ("{}" when empty), so a
// numeric-looking key stays a key. At most 200 pairs (see MaxPairs), keys of 255 characters and
// values of 65535.
func (f *Form) KeyValue(name, label string) *Field { return f.add(newField("keyValue", name, label)) }

// List is an ordered list of free-text items (duplicates allowed), stored as a JSON array string.
// Blank items are dropped; the others are kept as sent. At most 500 items (see MinItems and
// MaxItems) of 255 characters (see MaxLength); the user may reorder them (see Sortable).
func (f *Form) List(name, label string) *Field {
	fld := newField("list", name, label)
	fld.schema.set("sortable", true)
	return f.add(fld)
}

// Listbox is a multiple select shown as two lists (available and chosen), with either static
// Options or a Remote source. MaxSelections limits its JSON array of chosen keys.
func (f *Form) Listbox(name, label string) *Field {
	fld := choiceField("multipleSelect", name, label)
	fld.schema.set("appearance", "listbox")
	return f.add(fld)
}

// Image is one uploaded image (JPEG, PNG, WebP or GIF by default).
func (f *Form) Image(name, label string) *Field {
	return f.add(uploadField(name, label, "image", false))
}

// File is one uploaded file of any safe type.
func (f *Form) File(name, label string) *Field { return f.add(uploadField(name, label, "file", false)) }

// MultipleImage is a list of uploaded images.
func (f *Form) MultipleImage(name, label string) *Field {
	return f.add(uploadField(name, label, "image", true))
}

// MultipleFile is a list of uploaded files.
func (f *Form) MultipleFile(name, label string) *Field {
	return f.add(uploadField(name, label, "file", true))
}

func uploadField(name, label, kind string, multiple bool) *Field {
	fld := newField("upload", name, label)
	accept := []string{}
	if kind == "image" {
		accept = append(accept, imageTypes...)
	}
	fld.schema.set("kind", kind).set("multiple", multiple).set("accept", accept).set("maxSize", defaultMaxSizeKB*1024)
	return fld
}

// Component is a registered custom field with a server-side rule.
// It writes one column. Use Rules for additional checks.
func (f *Form) Component(name, label, component string, props map[string]any, validate Rule) *Field {
	if component == "" || validate == nil {
		panic("brume: a custom field requires a component and validation rule")
	}
	ref := newObj().set("type", "component").set("name", component)
	if props != nil {
		ref.set("props", props)
	}
	fld := newField("custom", name, label)
	fld.schema.set("component", ref)
	return f.add(fld).Rules(validate)
}
