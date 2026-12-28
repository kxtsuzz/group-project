package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAccessibleColumnCardOrder(t *testing.T) {
	s, e := loadWorkspace(t.TempDir()+"/", "")
	if e != nil {
		t.Fatal(e)
	}
	s.boards[0].tasks = []Task{{ID: 1, Position: 2, Title: "Moved older card"}, {ID: 2, Position: 1, Title: "Already present"}}
	for _, v := range []struct{ lang, label string }{{"ru", "Порядок карточек"}, {"en", "Card order"}} {
		req := httptest.NewRequest("GET", "/projects/0", nil)
		req.SetPathValue("project", "0")
		w := httptest.NewRecorder()
		s.handle(w, req, 0, profileUI{Language: v.lang}, map[string]string{"0": "Example"}, access{}, nil, nil)
		_, rest, ok := strings.Cut(w.Body.String(), `<ol class="column-cards" aria-label="`+v.label)
		if !ok {
			t.Fatal("missing labelled ordered list")
		}
		list, _, ok := strings.Cut(rest, "</ol>")
		a, b := strings.Index(list, `id="task-2"`), strings.Index(list, `id="task-1"`)
		if !ok || a < 0 || b <= a || strings.Count(list, "<li>") != 2 {
			t.Fatal("expected two cards in position order, not ID order")
		}
	}
}
