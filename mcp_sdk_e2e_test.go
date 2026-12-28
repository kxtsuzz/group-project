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
	"testing"
	"time"
)

const sdkDescription = "Обновлено официальным MCP SDK; проверено в Web"

func testOfficialMCP(t *testing.T, ctx context.Context, srv *httptest.Server, exe, py, adapterPath, subject, client, secret string, me *Workspace) {
	t.Helper()
	if !filepath.IsAbs(py) || !filepath.IsAbs(exe) {
		t.Fatal("absolute fixture executables required")
	}
	env := map[string]string{"SystemRoot": os.Getenv("SystemRoot"), "TEMP": os.TempDir(), "TMP": os.TempDir(), "TASKCLOUD_MCP_AUTH_ORIGIN": srv.URL, "TASKCLOUD_MCP_RESOURCE_ORIGIN": srv.URL, "TASKCLOUD_MCP_CLIENT_ID": client, "TASKCLOUD_MCP_CLIENT_SECRET": secret, "TASKCLOUD_MCP_SUBJECT_TOKEN": subject}
	data, _ := json.Marshal(map[string]any{"env": env, "exe": exe, "project": me.key(0), "title": telegramCardTitle, "before": "Создано Telegram, обновлено MCP, проверено в Web", "after": sdkDescription})
	cctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, py, "-B", filepath.Join(filepath.Dir(filepath.Dir(adapterPath)), "mcp", "sdk_roundtrip.py"))
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "TEMP=" + os.TempDir(), "TMP=" + os.TempDir(), "PYTHONIOENCODING=utf-8"}
	cmd.Stdin = bytes.NewReader(data)
	out, e := cmd.Output()
	if e != nil || string(bytes.TrimSpace(out)) != "OFFICIAL SDK E2E PASS" {
		t.Fatal("independent SDK acceptance failed; diagnostics redacted")
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/projects/"+me.key(0)+"/boards/1/tasks/1", nil)
	req.AddCookie(&http.Cookie{Name: "session_id", Value: "fixture-web"})
	res, e := srv.Client().Do(req)
	if e != nil {
		t.Fatal("SDK Web acceptance failed")
	}
	defer res.Body.Close()
	b, e := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if e != nil || res.StatusCode != 200 || !bytes.Contains(b, []byte(sdkDescription)) || !bytes.Contains(b, []byte(telegramCardTitle)) {
		t.Fatal("SDK edit missing from Web")
	}
	disk, e := readWorkspace(me.dir, "Fixture")
	if e != nil || len(disk.boards[0].children[0].tasks) != 1 || disk.boards[0].children[0].tasks[0].Description != sdkDescription {
		t.Fatal("SDK edit not durable")
	}
	t.Log("OFFICIAL SDK E2E PASS: independent SDK read and updated the Telegram-originated card through compiled C++/AUT-30; same Web and disk.")
}
