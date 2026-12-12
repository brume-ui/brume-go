package form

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
