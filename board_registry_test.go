package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBoardRegistryLegacyAndStableIDs(t *testing.T) {
	dir := t.TempDir() + string(os.PathSeparator)
	load := func() *Board {
		t.Helper()
		s, err := loadWorkspace(dir, "")
		if err != nil {
			t.Fatal(err)
		}
		return s.boards[0]
	}
	b := load()
	for _, raw := range []string{"", "0"} {
		got, id, ok := b.boardByPath(raw)
		if !ok || id != 0 || got != b {
			t.Fatalf("not primary for %q", raw)
		}
	}
	for _, raw := range []string{"1", "00", "01", "+1", "-1", " 1", "x"} {
		if _, _, ok := b.boardByPath(raw); ok {
			t.Fatalf("accepted %q", raw)
		}
	}
	create := func(name string) *httptest.ResponseRecorder { return registryCreate(b, name) }
	name := strings.Repeat("я", 70)
	if r := create(name); r.Code != 303 || r.Header().Get("Location") != "/projects/0/boards/1" {
		t.Fatal(r.Code, r.Header())
	}
	if r := create(strings.ToUpper(name)); r.Code != 409 {
		t.Fatal(r.Code)
	}
	if r := create(strings.Repeat("я", 71)); r.Code != 400 {
		t.Fatal(r.Code)
	}
	if r := create("Second"); r.Code != 303 {
		t.Fatal(r.Code)
	}
	b = load()
	for i, n := range []string{name, "Second"} {
		got, id, ok := b.boardByPath([]string{"1", "2"}[i])
		if !ok || id != i+1 || got.name != n {
			t.Fatalf("incorrect board after reload: %d", i+1)
		}
	}
	if _, _, ok := b.boardByPath("01"); ok {
		t.Fatal("accepted padded existing ID")
	}
}
func registryCreate(b *Board, name string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/projects/0/boards", strings.NewReader(url.Values{"name": {name}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("project", "0")
	w := httptest.NewRecorder()
	b.createChild(w, req)
	return w
}
func TestInvalidBoardRegistryFailsClosed(t *testing.T) {
	for _, raw := range []string{"{", "null", `["One","one"]`, `["Main board"]`} {
		t.Run(raw, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, boardPath(0)+".boards.json"), []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := loadWorkspace(dir+string(os.PathSeparator), ""); err == nil {
				t.Fatal("accepted invalid manifest")
			}
		})
	}
}
func TestBoardRegistryWriteFailureLeavesMemoryAlone(t *testing.T) {
	dir := t.TempDir() + string(os.PathSeparator)
	s, err := loadWorkspace(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	b := s.boards[0]
	if err = os.Mkdir(b.path+".boards.json.tmp", 0700); err != nil {
		t.Fatal(err)
	}
	if r := registryCreate(b, "Second"); r.Code != 500 {
		t.Fatalf("create status %d", r.Code)
	}
	if _, _, ok := b.boardByPath("1"); ok {
		t.Fatal("failed board appeared in memory")
	}
	if _, err := os.Stat(b.path + ".boards.json"); !os.IsNotExist(err) {
		t.Fatalf("unexpected manifest state: %v", err)
	}
}
