package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
)

type mcpCall func(string, map[string]any, bool) map[string]any

func testClientRoles(t *testing.T, ctx context.Context, srv *httptest.Server, a *auth, me, host *Workspace, python, adapter, token string, call mcpCall) {
	client := *srv.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for _, role := range []string{owner, admin, editor, viewer} {
		pid, title := host.key(0), "Role probe"
		if role == owner {
			pid, title = me.key(0), "API-updated card"
		} else {
			a.mu.Lock()
			a.teams[pid].Members[me.user()] = member{Name: "Guest", Role: role}
			a.mu.Unlock()
		}
		web := func(method, path, body string, want int) {
			t.Helper()
			req, err := http.NewRequestWithContext(ctx, method, srv.URL+"/projects/"+pid+path, strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.AddCookie(&http.Cookie{Name: "session_id", Value: "fixture-web"})
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			data, err := io.ReadAll(resp.Body)
			if err != nil || resp.StatusCode != want || method == "GET" && !strings.Contains(string(data), title) {
				t.Fatalf("%s web %s got %d want %d", role, path, resp.StatusCode, want)
			}
		}
		tg := func(cmd, want string, args ...string) {
			t.Helper()
			proc := exec.CommandContext(ctx, python, append([]string{"-B", adapter, srv.URL, cmd, pid, "0", "1"}, args...)...)
			proc.Env = []string{"PYTHONIOENCODING=utf-8", "SystemRoot=" + os.Getenv("SystemRoot")}
			proc.Stdin = strings.NewReader(token + "\n")
			data, err := proc.Output()
			if err != nil || !strings.Contains(string(data), want) {
				t.Fatalf("%s Telegram %s failed", role, cmd)
			}
		}
		if role == admin {
			call("create_task", map[string]any{"project": pid, "board": 0, "column": 0, "title": title, "assignees": []string{host.user()}, "confirmed": true}, false)
		}
		web("GET", "/tasks/1", "", 200)
		tg("/task", title)
		if role != owner {
			tg("/task", "• Owner")
			row := call("get_task", map[string]any{"project": pid, "board": 0, "task": 1}, false)
			names, ok := row["assignee_names"].(map[string]any)
			if !ok || len(names) != 1 || names[host.user()] != "Owner" {
				t.Fatalf("%s unexpected assignee details", role)
			}
		}
		write, manage, want := 303, 403, "в колонке 2"
		if role == owner || role == admin {
			manage = 303
		}
		if role == viewer {
			write, want = 403, "Нет доступа"
		}
		web("POST", "/columns", "name=Probe", manage)
		tg("/move", want, "2")
		read := func(col float64) {
			r := call("get_task", map[string]any{"project": pid, "board": 0, "task": 1}, false)
			if r["title"] != title || r["column"] != col {
				t.Fatalf("%s inconsistent card", role)
			}
		}
		if role == viewer {
			read(0)
		} else {
			read(2)
		}
		call("move_task", map[string]any{"project": pid, "board": 0, "task": 1, "column": 1, "confirmed": true}, role == viewer)
		if role == viewer {
			read(0)
		} else {
			tg("/task", "Колонка: 1")
		}
		dest := "0"
		if role == viewer {
			dest = "2"
		}
		web("POST", "/tasks/1/move", "column="+dest, write)
		read(0)
		t.Logf("Web + Telegram + MCP: %s OK", role)
	}
}
