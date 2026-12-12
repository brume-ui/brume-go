// Package contract validates Go values against the vendored brume-ui JSON schema.
package contract

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/brume-ui/brume-go/schema"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// URI is the fixed address the schema (which has no $id) is registered under.
const URI = "https://brume.local/schema/v0.json"

var (
	once     sync.Once
	compiler *jsonschema.Compiler
	initErr  error

	mu    sync.Mutex
	cache = map[string]*jsonschema.Schema{}
)

func load() (*jsonschema.Compiler, error) {
	once.Do(func() {
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schema.V0))
		if err != nil {
			initErr = err
			return
		}
		c := jsonschema.NewCompiler()
		c.UseRegexpEngine(compileECMA)
		if err := c.AddResource(URI, doc); err != nil {
			initErr = err
			return
		}
		compiler = c
	})
	return compiler, initErr
}

func compileDef(name string) (*jsonschema.Schema, error) {
	c, err := load()
	if err != nil {
		return nil, err
	}
	mu.Lock()
	defer mu.Unlock()
	if s, ok := cache[name]; ok {
		return s, nil
	}
	s, err := c.Compile(URI + "#/$defs/" + name)
	if err != nil {
		return nil, err
	}
	cache[name] = s
	return s, nil
}

// Errors validates data against #/$defs/<definition> and returns one message per
// violation, or nil when valid. data is round-tripped through encoding/json so Go
// structs validate exactly as the frontend would receive them.
func Errors(t testing.TB, data any, def string) []string {
	t.Helper()
	s, err := compileDef(def)
	if err != nil {
		t.Fatalf("contract: compile %s: %v", def, err)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("contract: marshal: %v", err)
	}
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("contract: unmarshal: %v", err)
	}
	err = s.Validate(v)
	if err == nil {
		return nil
	}
	verr, ok := err.(*jsonschema.ValidationError)
	if !ok {
		t.Fatalf("contract: validate: %v", err)
	}
	var out []string
	for _, u := range verr.BasicOutput().Errors {
		if u.Error != nil {
			out = append(out, u.InstanceLocation+": "+u.Error.String())
		}
	}
	if len(out) == 0 {
		out = append(out, verr.Error())
	}
	sort.Strings(out)
	return out
}

// Assert fails the test, listing every violation, unless data matches the definition.
func Assert(t testing.TB, data any, definition string) {
	t.Helper()
	if errs := Errors(t, data, definition); len(errs) > 0 {
		t.Fatalf("contract: %s violates #/$defs/%s:\n  %s", "value", definition, strings.Join(errs, "\n  "))
	}
}
