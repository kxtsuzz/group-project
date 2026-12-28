package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestTaskEditorErrorUsesBoardLanguage(t *testing.T) {
	s, e := loadWorkspace(t.TempDir()+string(os.PathSeparator), "")
	if e != nil {
		t.Fatal(e)
	}
	a := auth{spaces: map[string]*Workspace{"local": s}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /projects/{project}/tasks", a.board)
	for _, tc := range []struct {
		lang, cookie, header string
		early                bool
		want                 string
	}{
		{"en", "", "", false, "Check the title and description"}, {"en", "ru", "ru", false, "Check the title and description"}, {"ru", "en", "en", false, "Проверь название и описание"}, {"en", "", "en", true, "Invalid form"},
	} {
		s.prefs.Language = tc.lang
		r := httptest.NewRequest("POST", "/projects/0/tasks", strings.NewReader("column=0&title="+strings.Repeat("x", 121)))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Accept", "application/json")
		if tc.early {
			r.Header.Set("Content-Type", "multipart/form-data; boundary=absent")
		}
		if tc.header != "" {
			r.Header.Set("X-TaskCloud-UI-Language", tc.header)
		}
		if tc.cookie != "" {
			r.AddCookie(&http.Cookie{Name: "language", Value: tc.cookie})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var got map[string]string
		if w.Code != 400 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got["error"] != tc.want {
			t.Fatalf("locale=%s early=%t: status=%d body=%s", tc.lang, tc.early, w.Code, w.Body.String())
		}
	}
}
