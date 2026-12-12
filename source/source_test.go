package source_test

import (
	"encoding/json"
	"math"
	"strconv"
	"testing"

	"github.com/brume-ui/brume-go/source"
)

func TestNormalizeKey(t *testing.T) {
	intKey := source.Key{Field: "id", Integer: true}
	maxInt := strconv.FormatInt(math.MaxInt64, 10)
	accepted := []struct {
		in   any
		want string
	}{
		{1, "1"},
		{0, "0"},
		{int64(42), "42"},
		{uint8(3), "3"},
		{"1", "1"},
		{"007", "7"},
		{"000", "0"},
		{int64(math.MaxInt64), maxInt},
		{maxInt, maxInt},
		{"000" + maxInt, maxInt},
		{json.Number("12"), "12"},
	}
	for _, c := range accepted {
		got, ok := source.NormalizeKey(intKey, c.in)
		if !ok || got != c.want {
			t.Errorf("NormalizeKey(int, %#v) = %q, %v; want %q, true", c.in, got, ok, c.want)
		}
	}
	refused := []any{
		true, 1.5, 1.0, float32(2), "1abc", "", " ", " 1", "1 ", -1, int64(-5), "-1", "+1", "1.0",
		"9223372036854775808", uint64(math.MaxUint64), nil, json.Number("1.0"), json.Number("-1"), []byte("1"),
	}
	for _, in := range refused {
		if got, ok := source.NormalizeKey(intKey, in); ok {
			t.Errorf("NormalizeKey(int, %#v) = %q, true; want refused", in, got)
		}
	}

	strKey := source.Key{Field: "code"}
	for _, in := range []string{"abc", "ABC", "007", " a ", "a b"} {
		if got, ok := source.NormalizeKey(strKey, in); !ok || got != in {
			t.Errorf("NormalizeKey(string, %q) = %q, %v; want unchanged", in, got, ok)
		}
	}
	if got, ok := source.NormalizeKey(strKey, 7); !ok || got != "7" {
		t.Errorf("NormalizeKey(string, 7) = %q, %v; want \"7\", true", got, ok)
	}
	for _, in := range []any{"", " ", "\t", true, 1.5, nil} {
		if got, ok := source.NormalizeKey(strKey, in); ok {
			t.Errorf("NormalizeKey(string, %#v) = %q, true; want refused", in, got)
		}
	}
}

func TestErrNotFound(t *testing.T) {
	if source.ErrNotFound.Error() != "brume: record not found" {
		t.Fatalf("ErrNotFound = %q", source.ErrNotFound)
	}
}
