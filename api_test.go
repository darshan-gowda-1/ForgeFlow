package main

import (
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestWorkspaceHTTP(t *testing.T) {
	t.Setenv("OIDC_ISSUER", "")
	t.Setenv("FORGE_WORKER_KEY", "test-managed-worker-456")
	a := testEngine(t)
	h := a.handler()
	call := func(path, body, key string, status int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s status %d: %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	call("/health", "", "", 200)
	call("/auth/config", "", "", 200)
	call("/api/overview", "", os.Getenv("FORGE_WORKER_KEY"), 403)
	call("/api/flows", "", testKey, 200)
	call("/api/events", "", testKey, 200)
	call("/api/runs/absent", "", testKey, 404)
	call("/api/keys/fleet", "{}", testKey, 400)
	call("/api/runs", `{"extra":1}`, testKey, 400)
	call("/api/flows", `{}{}`, testKey, 400)
	call("/api/worker/unknown", `{}`, testKey, 404)
	call("/api/unknown", `{}`, testKey, 404)
	call("/api/workers/absent", `{"drain":true}`, testKey, 404)
	call("/api/tenants", `{"label":"default"}`, testKey, 409)
	call("/api/settings", `{"quota":-1,"policy":"fair"}`, testKey, 400)
	var k M
	unpack(call("/api/keys", `{"label":"jan","role":"operator"}`, testKey, 200), &k)
	call("/api/keys", `{"label":"admin","role":"admin"}`, k["key"].(string), 403)
	call("/api/keys/"+k["id"].(string), "{}", testKey, 200)
	call("/api/overview", "", k["key"].(string), 401)
	a.asRoot(func(tx *Tx) {
		tx.exec("INSERT INTO login_sessions(digest,org,role,label,expires) VALUES(?,'default','viewer','test',?)", digest("ffs_test"), now()+10000)
	})
	call("/api/overview", "", "ffs_test", 200)
	call("/auth/logout", "{}", "ffs_test", 204)
	call("/api/overview", "", "ffs_test", 401)
	for _, policy := range []string{"resource", "priority", "least-loaded", "weighted", "round-robin", "fair"} {
		call("/api/settings", fmt.Sprintf(`{"quota":100,"policy":"%s"}`, policy), testKey, 200)
		a.submit(wf(echo("one")))
		a.asRoot(func(t *Tx) { t.exec("UPDATE tasks SET due=1") })
		jobs := a.claim("test")
		if len(jobs) != 1 || !a.send("test", finish(jobs[0])) {
			t.Fatal(policy)
		}
	}
}
func TestRateWindow(t *testing.T) {
	a := testEngine(t)
	a.limits["k"] = &bucket{ts: now() / 1000, n: 250}
	if now()%1000 < 950 {
		expect(t, 429, func() { a.allow("k") })
	}
	a.limits["k"].ts--
	a.allow("k")
}
func TestStableWorkerScore(t *testing.T) {
	x := M{"slots": 4, "used": 2, "cpu": 40, "memory": 60, "dispatched": 100}
	for policy, want := range map[string]float64{"resource": 49, "least-loaded": 2, "round-robin": 100, "weighted": 25, "priority": 0} {
		if got := score(policy, x); got != want {
			t.Fatalf("%s got %v want %v", policy, got, want)
		}
	}
}
