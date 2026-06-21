package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOptionalValues(t *testing.T) {
	var input struct {
		Assignee optionalInt64 `json:"assignee_id"`
		DueAt    optionalTime  `json:"due_at"`
	}
	if err := json.Unmarshal([]byte(`{"assignee_id":null,"due_at":"2026-06-21T10:00:00Z"}`), &input); err != nil {
		t.Fatal(err)
	}
	if !input.Assignee.Set || input.Assignee.Value != nil || !input.DueAt.Set || input.DueAt.Value == nil {
		t.Fatalf("unexpected optional values: %+v", input)
	}
}

func TestDecodeRejectsTrailingJSON(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("POST", "/", strings.NewReader(`{"name":"first"}{"name":"second"}`))
	var input struct{ Name string }
	if decode(recorder, request, &input) || recorder.Code != 400 {
		t.Fatalf("decode() = true or status = %d, want false and 400", recorder.Code)
	}
}

func TestCreateTaskInputRejectsOutputFields(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("POST", "/", strings.NewReader(`{"team_id":1,"title":"task","created_by":42}`))
	var input struct {
		TeamID int64  `json:"team_id"`
		Title  string `json:"title"`
	}
	if decode(recorder, request, &input) || recorder.Code != 400 {
		t.Fatalf("decode() accepted output-only field; status = %d", recorder.Code)
	}
}

func TestPaginationValue(t *testing.T) {
	if value, err := paginationValue("", 20, 1, 100); err != nil || value != 20 {
		t.Fatalf("default pagination value = %d, %v", value, err)
	}
	for _, raw := range []string{"invalid", "-1", "101"} {
		if _, err := paginationValue(raw, 20, 0, 100); err == nil {
			t.Fatalf("paginationValue(%q) unexpectedly succeeded", raw)
		}
	}
}

func TestMetricRegistrationIsReusable(t *testing.T) {
	first := New(nil, nil, nil, nil)
	second := New(nil, nil, nil, nil)
	if first.requests != second.requests || first.duration != second.duration {
		t.Fatal("API instances did not reuse registered Prometheus collectors")
	}
}
