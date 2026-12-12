package page

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
)

// ValidationError is a refusal with field errors: the 422 ErrorResponse's errors, in the order
// the rules found them. Status 0 means 422. Message, when set, is the answer's message in place
// of the summary of Errors: a refusal without field errors, such as a 403 or 404 a handler
// answers from inside a transaction it rolls back.
type ValidationError struct {
	Errors  map[string][]string
	Status  int
	Message string
	order   []string
}

// Invalid is a ValidationError with one message on field.
func Invalid(field, message string) *ValidationError {
	return (&ValidationError{}).Add(field, message)
}

// Add appends message to field's errors and returns v.
func (v *ValidationError) Add(field, message string) *ValidationError {
	if v.Errors == nil {
		v.Errors = map[string][]string{}
	}
	if _, ok := v.Errors[field]; !ok {
		v.order = append(v.order, field)
	}
	v.Errors[field] = append(v.Errors[field], message)
	return v
}

// Order is the field keys in the order they were first added, then any others sorted.
func (v *ValidationError) Order() []string {
	out := slices.Clone(v.order)
	var rest []string
	for k := range v.Errors {
		if !slices.Contains(out, k) {
			rest = append(rest, k)
		}
	}
	slices.Sort(rest)
	return append(out, rest...)
}

// Error is Message when set, else the Laravel-style summary, see Summary.
func (v *ValidationError) Error() string {
	if v.Message != "" {
		return v.Message
	}
	return Summary(v.Errors, v.Order())
}

// Summary is Laravel's ValidationException message: the first error of the first field in order
// and a count of the rest, " (and 1 more error)" or " (and N more errors)". Keys of errs not in
// order are counted after it, sorted.
func Summary(errs map[string][]string, order []string) string {
	n := 0
	first := ""
	seen := map[string]bool{}
	keys := slices.Clone(order)
	var rest []string
	for k := range errs {
		if !slices.Contains(order, k) {
			rest = append(rest, k)
		}
	}
	slices.Sort(rest)
	for _, k := range append(keys, rest...) {
		if seen[k] {
			continue
		}
		seen[k] = true
		for _, m := range errs[k] {
			if n == 0 {
				first = m
			}
			n++
		}
	}
	switch more := n - 1; {
	case more == 1:
		first += " (and 1 more error)"
	case more > 1:
		first += fmt.Sprintf(" (and %d more errors)", more)
	}
	return first
}

// WriteError writes the protocol's ErrorResponse, {message, errors?}; errors (field to
// messages) is left out when empty.
func WriteError(w http.ResponseWriter, status int, message string, errors map[string][]string) {
	body := map[string]any{"message": message}
	if len(errors) > 0 {
		body["errors"] = errors
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// Write answers v as an ErrorResponse: status 422 unless v.Status is set.
func (v *ValidationError) Write(w http.ResponseWriter) {
	status := v.Status
	if status == 0 {
		status = http.StatusUnprocessableEntity
	}
	WriteError(w, status, v.Error(), v.Errors)
}
