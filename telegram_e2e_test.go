package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const telegramCardTitle = "Telegram transport acceptance"

func testTelegramRepeat(t *testing.T, ctx context.Context, srv *httptest.Server, adapterPath, python, token, subject string, me *Workspace) {
	t.Helper()
	const boardName = "Telegram QA board"
	r := httptest.NewRequest("POST", "/projects/"+me.key(0)+"/boards", strings.NewReader(url.Values{"name": {boardName}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.SetPathValue("project", me.key(0))
	w := httptest.NewRecorder()
	me.boards[0].createChild(w, r)
	if w.Code != 303 || len(me.boards[0].children) != 1 {
		t.Fatal("new synthetic board not created")
	}
	file := filepath.Join(t.TempDir(), "updates.sqlite")
	msg := map[string]any{"update_id": 72001, "message": map[string]any{"from": map[string]int{"id": 123}, "chat": map[string]any{"id": 123, "type": "private"}, "text": "/create " + me.key(0) + " 1 1 " + telegramCardTitle + "\nCreated by a replayed synthetic Telegram update."}}
	b, err := json.Marshal(map[string]any{"update": msg, "session": map[string]any{"telegram_user_id": 123, "resource_subject": subject, "access_token": token}})
	if err != nil {
		t.Fatal("synthetic envelope failed")
	}
	// Two independent adapter processes; the SQLite delivery state survives the first.
	for i := 0; i < 2; i++ {
		cmd := exec.CommandContext(ctx, python, "-B", filepath.Join(filepath.Dir(adapterPath), "update_adapter.py"), srv.URL, file, "fixture-bot")
		cmd.Stdin = bytes.NewReader(b)
		cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "PYTHONIOENCODING=utf-8"}
		reply, e := cmd.Output()
		if e != nil || strings.TrimSpace(string(reply)) != "Карточка №1 создана." {
			t.Fatalf("adapter delivery %d failed; sensitive output omitted", i+1)
		}
	}
	apiPath := "/api/v1/projects/" + me.key(0) + "/boards/1/tasks"
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+apiPath, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res, e := srv.Client().Do(req)
	if e != nil {
		t.Fatal("resource read failed")
	}
	var out struct {
		Tasks []struct {
			ID     int
			Title  string
			Column int
		}
	}
	e = json.NewDecoder(res.Body).Decode(&out)
	res.Body.Close()
	if e != nil || res.StatusCode != 200 || len(out.Tasks) != 1 || out.Tasks[0].ID != 1 || out.Tasks[0].Title != telegramCardTitle || out.Tasks[0].Column != 1 {
		t.Fatal("two deliveries must create exactly one resource card")
	}
	page := "/projects/" + me.key(0) + "/boards/1/tasks/1"
	req, _ = http.NewRequestWithContext(ctx, "GET", srv.URL+page, nil)
	req.AddCookie(&http.Cookie{Name: "session_id", Value: "fixture-web"})
	res, e = srv.Client().Do(req)
	if e != nil {
		t.Fatal("Web read failed")
	}
	html, e := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	res.Body.Close()
	if e != nil || res.StatusCode != 200 || !bytes.Contains(html, []byte(telegramCardTitle)) {
		t.Fatal("same Web card unavailable")
	}
	disk, e := readWorkspace(me.dir, "Fixture")
	if e != nil || len(disk.boards[0].children) != 1 || len(disk.boards[0].children[0].tasks) != 1 || disk.boards[0].children[0].tasks[0].Title != telegramCardTitle {
		t.Fatal("card must survive a workspace reload")
	}
	t.Log("TELEGRAM E2E PASS: two synthetic updates via separate Python processes; one PostgreSQL-authenticated resource card, one stable Web URL and one on-disk task.")
}
