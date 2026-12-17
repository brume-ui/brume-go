package main

import (
	"strings"
	"testing"
)

func TestGenerate(t *testing.T) {
	b, err := generate("admin", "Products", []string{"name:text", "price:number"})
	if err != nil || !strings.Contains(string(b), `f.Number("price", "price")`) {
		t.Fatal(err, string(b))
	}
	for _, s := range []string{"name:text", "id:number", "bad-key:bool", "x:unknown", "__proto__:text"} {
		if _, err := generate("admin", "Products", []string{"name:text", s}); err == nil {
			t.Fatal(s)
		}
	}
}
