package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const mcpCreatedTitle = "MCP → Web: проверка общей карточки"
const mcpEditedDescription = "Обновлено инструментом MCP"

type mcpCapture struct {
	http.ResponseWriter
	status int
}

func (m *mcpCapture) WriteHeader(n int) { m.status = n; m.ResponseWriter.WriteHeader(n) }
func testMCPStdio(t *testing.T, ctx context.Context, service *httptest.Server, exe, subject, clientID, secret string, me, shared, foreign *Workspace, fromTelegram bool, checkRoles func(mcpCall)) {
	t.Helper()
	if !filepath.IsAbs(exe) {
		t.Fatal("MCP binary must be explicit absolute path")
	}
	statuses := map[string][]int{}
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &mcpCapture{w, 200}
		service.Config.Handler.ServeHTTP(rec, r)
		mu.Lock()
		key := r.Method + " " + r.URL.Path
		statuses[key] = append(statuses[key], rec.status)
		mu.Unlock()
	}))
	defer srv.Close()
	// A fresh process; child inherits neither DB configuration nor external API credentials.
	cctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, exe)
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "TEMP=" + os.TempDir(), "TMP=" + os.TempDir(), "TASKCLOUD_MCP_AUTH_ORIGIN=" + srv.URL, "TASKCLOUD_MCP_RESOURCE_ORIGIN=" + srv.URL, "TASKCLOUD_MCP_CLIENT_ID=" + clientID, "TASKCLOUD_MCP_CLIENT_SECRET=" + secret, "TASKCLOUD_MCP_SUBJECT_TOKEN=" + subject}
	in, e := cmd.StdinPipe()
	if e != nil {
		t.Fatal("MCP stdin unavailable")
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		t.Fatal("MCP stdout unavailable")
	}
	if e = cmd.Start(); e != nil {
		t.Fatal("MCP could not start")
	}
	defer func() { in.Close(); cancel(); _ = cmd.Wait() }()
	enc := json.NewEncoder(in)
	dec := json.NewDecoder(io.LimitReader(out, 2<<20))
	seq := 0
	rpc := func(method string, params any) map[string]json.RawMessage {
		t.Helper()
		seq++
		if enc.Encode(map[string]any{"jsonrpc": "2.0", "id": seq, "method": method, "params": params}) != nil {
			t.Fatal("MCP transport failed")
		}
		var ret struct {
			ID     int
			Result map[string]json.RawMessage
			Error  json.RawMessage
		}
		if dec.Decode(&ret) != nil || ret.ID != seq || len(ret.Error) != 0 || ret.Result == nil {
			t.Fatalf("MCP %s did not return a result", method)
		}
		return ret.Result
	}
	init := rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "clientInfo": map[string]string{"name": "TaskCloud fixture", "version": "1"}, "capabilities": map[string]any{}})
	if string(init["protocolVersion"]) != "\"2025-11-25\"" {
		t.Fatal("MCP protocol negotiation failed")
	}
	if enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}) != nil {
		t.Fatal("MCP init notification failed")
	}
	tools := rpc("tools/list", map[string]any{})
	var declared []struct{ Name string }
	if json.Unmarshal(tools["tools"], &declared) != nil || len(declared) != 7 {
		t.Fatal("MCP tool discovery failed")
	}
	call := func(name string, args map[string]any, denied bool) map[string]any {
		t.Helper()
		v := rpc("tools/call", map[string]any{"name": name, "arguments": args})
		var iserr bool
		if json.Unmarshal(v["isError"], &iserr) != nil || iserr != denied {
			t.Fatalf("unexpected %s outcome, expected refusal=%t", name, denied)
		}
		if denied {
			return nil
		}
		var content []struct{ Text string }
		var result map[string]any
		if json.Unmarshal(v["content"], &content) != nil || len(content) != 1 || json.Unmarshal([]byte(content[0].Text), &result) != nil {
			t.Fatal("malformed MCP result")
		}
		return result
	}
	create := func(proj string) map[string]any {
		return map[string]any{"project": proj, "board": 0, "title": mcpCreatedTitle, "column": 0, "confirmed": true}
	}
	boardID, taskID, column := 0, 2, 1
	title, description, path := mcpCreatedTitle, mcpEditedDescription, "/tasks/2"
	if fromTelegram {
		boardID, taskID, column = 1, 1, 2
		title, description, path = telegramCardTitle, "Создано Telegram, обновлено MCP, проверено в Web", "/boards/1/tasks/1"
		before := call("get_task", map[string]any{"project": me.key(0), "board": boardID, "task": taskID}, false)
		if before["title"] != telegramCardTitle || before["description"] != "Created by a replayed synthetic Telegram update." || before["column"] != float64(1) {
			t.Fatal("MCP did not read the original Telegram card")
		}
	} else {
		baseline := call("get_task", map[string]any{"project": me.key(0), "board": 0, "task": 1}, false)
		if baseline["title"] != "API-updated card" {
			t.Fatal("MCP read fixture mismatch")
		}
		newCard := call("create_task", create(me.key(0)), false)
		if newCard["id"] != float64(2) {
			t.Fatal("missing creation")
		}
	}
	call("update_task", map[string]any{"project": me.key(0), "board": boardID, "task": taskID, "description": description, "confirmed": true}, false)
	call("move_task", map[string]any{"project": me.key(0), "board": boardID, "task": taskID, "column": column, "confirmed": true}, false)
	row := call("get_task", map[string]any{"project": me.key(0), "board": boardID, "task": taskID}, false)
	if row["title"] != title || row["id"] != float64(taskID) || row["description"] != description || row["column"] != float64(column) || row["position"] != float64(1) {
		t.Fatal("MCP write/read or position mismatch")
	}

	checkRoles(call)
	call("create_task", create(shared.key(0)), true)
	call("create_task", create(foreign.key(0)), true)
	mu.Lock()
	defer mu.Unlock()
	for path, want := range map[string]int{"POST /oauth2/token": 200, "POST /api/v1/projects/" + shared.key(0) + "/boards/0/tasks": 403, "POST /api/v1/projects/" + foreign.key(0) + "/boards/0/tasks": 404} {
		s := statuses[path]
		if len(s) == 0 || s[len(s)-1] != want {
			t.Fatalf("expected HTTP %d for audited operation", want)
		}
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", service.URL+"/projects/"+me.key(0)+path, nil)
	req.AddCookie(&http.Cookie{Name: "session_id", Value: "fixture-web"})
	res, e := service.Client().Do(req)
	if e != nil {
		t.Fatal("Web read failed")
	}
	b, e := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	res.Body.Close()
	if e != nil || res.StatusCode != 200 || !bytes.Contains(b, []byte(title)) || !bytes.Contains(b, []byte(description)) {
		t.Fatal("Web did not show MCP changes")
	}
	disk, e := readWorkspace(me.dir, "Fixture")
	if e != nil {
		t.Fatal("reload failed")
	}
	dest := disk.boards[0]
	if fromTelegram {
		if len(dest.children) != 1 {
			t.Fatal("missing Telegram board")
		}
		dest = dest.children[0]
	}
	if len(dest.tasks) != taskID || dest.tasks[taskID-1].Description != description || strings.TrimSpace(dest.tasks[taskID-1].Title) != title || dest.tasks[taskID-1].Column != column {
		t.Fatal("reloaded fixture mismatch")
	}
	if fromTelegram {
		t.Log("COMBINED E2E PASS: repeated Python Telegram update -> one card -> real MCP stdio read/edit/move -> identical Web and on-disk record.")
	}
	t.Log("MCP E2E PASS: compiled stdio process, AUT-30 PostgreSQL, owner read/create/edit/move, observer 403, nonmember 404, same persistent Web card.")
}
