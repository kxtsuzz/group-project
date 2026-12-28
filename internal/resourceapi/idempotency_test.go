package resourceapi

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCreateIdempotencyKeyHeader(t *testing.T) {
	for _, tc := range []struct {
		vals []string
		op   string
		ok   bool
	}{{nil, "create", true}, {[]string{"tg-42"}, "create", true}, {[]string{"a", "b"}, "create", false}, {[]string{""}, "create", false}, {[]string{strings.Repeat("x", 129)}, "create", false}, {[]string{"a,b"}, "create", false}, {[]string{"a b"}, "create", false}, {[]string{"tg-42"}, "edit", false}} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(`{"column":0,"title":"sample"}`))
		r.Header.Set("Content-Type", "application/json")
		for _, s := range tc.vals {
			r.Header.Add("Idempotency-Key", s)
		}
		v, err := parseTask(r, httptest.NewRecorder(), tc.op)
		if (err == nil) != tc.ok {
			t.Errorf("unexpected outcome, op=%s", tc.op)
		}
		if tc.ok && len(tc.vals) == 1 && v.IdempotencyKey != tc.vals[0] {
			t.Error("missing validated header")
		}
	}
}
