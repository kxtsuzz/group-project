package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestCatalogUsesVerifiedProviderIdentityOnly(t *testing.T) {
	t.Chdir(t.TempDir())
	id := "123"
	uid := legacyWorkspaceID("github", id)
	s, e := loadWorkspace("data/users/"+uid+"/", "Same Name")
	if e != nil {
		t.Fatal(e)
	}
	s.boards[0].name = "GitHub project"
	if e = save(s.dir+"projects.json", s.names()); e != nil {
		t.Fatal(e)
	}
	yid := legacyWorkspaceID("yandex", id)
	if yid == uid {
		t.Fatal("provider collision")
	}
	a := auth{spaces: map[string]*Workspace{}, teams: map[string]team{}}
	list, e := a.resourceProjects(context.Background(), "yandex", id)
	if e != nil || len(list) != 0 {
		t.Fatal("foreign project or error")
	}
	if _, e = os.Stat("data/users/" + yid); !os.IsNotExist(e) {
		t.Fatal("read created workspace")
	}
	list, e = a.resourceProjects(context.Background(), "github", id)
	if e != nil || len(list) != 1 || list[0].ID != uid+"-0" || list[0].Name != "GitHub project" || list[0].Role != owner {
		t.Fatal("missing correct project")
	}
	a.teams[uid+"-0"] = team{Members: map[string]member{uid: {"Owner", owner}, yid: {"Other user", viewer}}}
	shared, e := a.resourceProjects(context.Background(), "yandex", id)
	if e != nil || len(shared) != 1 || shared[0].ID != uid+"-0" || shared[0].Role != viewer {
		t.Fatal("shared-only member omitted")
	}
	if _, e = os.Stat("data/users/" + yid); !os.IsNotExist(e) {
		t.Fatal("member workspace provisioned")
	}
	if _, ok := a.spaces[yid]; ok {
		t.Fatal("read replaced web session identity")
	}
}
func TestCatalogConfigurationIsExplicit(t *testing.T) {
	for _, k := range []string{"TASKCLOUD_RESOURCE_ISSUER", "TASKCLOUD_RESOURCE_AUTH_DSN"} {
		t.Setenv(k, "")
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	db, e := registerResourceCatalog(mux, &auth{})
	if db != nil || e != nil {
		t.Fatal("not disabled")
	}
	r := httptest.NewRequest("GET", "/api/v1/projects", nil)
	if _, pattern := mux.Handler(r); pattern != "" {
		t.Fatal("unexpected route")
	}
	t.Setenv("TASKCLOUD_RESOURCE_ISSUER", "https://issuer.example")
	if _, e = registerResourceCatalog(mux, &auth{}); e == nil {
		t.Fatal("missing database accepted")
	}
	t.Setenv("TASKCLOUD_RESOURCE_AUTH_DSN", "postgresql://fixture.invalid/synthetic")
	db, e = registerResourceCatalog(mux, &auth{})
	if db == nil || e != nil {
		t.Fatal("configured route missing")
	}
	defer db.Close()
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("expected bearer challenge", w.Code)
	}
}

func TestResourceCatalogRejectsNonOriginIssuer(t *testing.T) {
	t.Setenv("TASKCLOUD_RESOURCE_AUTH_DSN", "postgresql://fixture.invalid/synthetic")
	for _, issuer := range []string{"https://issuer.example/path", "https://issuer.example#fragment"} {
		t.Setenv("TASKCLOUD_RESOURCE_ISSUER", issuer)
		mux := http.NewServeMux()
		db, err := registerResourceCatalog(mux, &auth{})
		if err == nil || db != nil {
			t.Fatalf("accepted invalid issuer %q", issuer)
		}
	}
}
