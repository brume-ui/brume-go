package page

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
)

func TestSummaryCountsMessages(t *testing.T) {
	errs := map[string][]string{"a": {"a", "b"}, "c": {"c"}}
	if got := Summary(errs, []string{"a", "c"}); got != "a (and 2 more errors)" {
		t.Errorf("3 messages: %q", got)
	}
	if got := Summary(map[string][]string{"a": {"a"}, "c": {"c"}}, []string{"a", "c"}); got != "a (and 1 more error)" {
		t.Errorf("2 messages: %q", got)
	}
	if got := Summary(map[string][]string{"a": {"a"}}, []string{"a"}); got != "a" {
		t.Errorf("1 message: %q", got)
	}
}

func TestValidationErrorJSON(t *testing.T) {
	v := Invalid("title", "The title field is required.").Add("period.end", "bad").Add("title", "again")
	if v.Error() != "The title field is required. (and 2 more errors)" {
		t.Errorf("Error: %q", v.Error())
	}
	w := httptest.NewRecorder()
	v.Write(w)
	if w.Code != 422 {
		t.Errorf("status %d", w.Code)
	}
	contract.Assert(t, json.RawMessage(w.Body.Bytes()), "ErrorResponse")
	var out struct {
		Message string              `json:"message"`
		Errors  map[string][]string `json:"errors"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Errors["title"]) != 2 || out.Errors["period.end"][0] != "bad" {
		t.Errorf("%s %v", w.Body, err)
	}
	w = httptest.NewRecorder()
	(&ValidationError{Status: 400}).Add("x", "y").Write(w)
	if w.Code != 400 {
		t.Errorf("custom status %d", w.Code)
	}
	w = httptest.NewRecorder()
	refusal := &ValidationError{Status: 403, Message: "no"}
	refusal.Write(w)
	if w.Code != 403 || strings.TrimSpace(w.Body.String()) != `{"message":"no"}` || refusal.Error() != "no" {
		t.Errorf("message-only refusal %d %s %q", w.Code, w.Body, refusal.Error())
	}
}

func TestFeedbackJSON(t *testing.T) {
	b, _ := json.Marshal(Toast("success", "ok").Refresh().Redirect("/x").Download("javascript:1", ""))
	if string(b) != `{"toast":{"type":"success","message":"ok"},"refresh":true,"redirect":"/x"}` {
		t.Errorf("%s", b)
	}
}
