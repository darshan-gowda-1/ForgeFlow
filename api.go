package main

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"io"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"time"
)

//go:embed web/dist
var assets embed.FS

type bucket struct {
	ts int64
	n  int
}

func (a *Engine) allow(key string) {
	if a.telemetry.redis != nil {
		check(!a.telemetry.limited(key), 429, "Rate limit: 250 requests per second")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	ts := now() / 1000
	b := a.limits[key]
	if b == nil || b.ts != ts {
		b = &bucket{ts, 0}
		a.limits[key] = b
	}
	b.n++
	check(b.n <= 250, 429, "Rate limit: 250 requests per second")
}
func decode(body []byte, to any) {
	d := json.NewDecoder(strings.NewReader(string(body)))
	d.DisallowUnknownFields()
	if err := d.Decode(to); err != nil {
		panic(problem{400, err.Error()})
	}
	check(d.Decode(new(any)) == io.EOF, 400, "Trailing JSON data")
}
func (t *Tx) work(op string, body []byte) M {
	check(t.role == "root" || t.role == "worker" || t.role == "admin", 403, "Worker key required")
	var p Packet
	decode(body, &p)
	t.lock()
	switch op {
	case "poll":
		return t.poll(p.Agent)
	case "heartbeat", "finish":
		return t.report(p.Agent, p.Reports, op == "heartbeat")
	}
	panic(problem{404, "Unknown worker operation"})
}
func (t *Tx) snapshot() M {
	org := t.org
	data := M{"org": org, "role": t.role, "label": t.actor, "now": now(), "lease_ms": t.app.lease,
		"config":  t.one("SELECT quota,policy FROM tenants WHERE id=?", org),
		"tasks":   t.rows("SELECT state,count(*) AS n FROM tasks WHERE org=? GROUP BY state", org),
		"totals":  t.rows("SELECT state,count(*) AS n FROM runs WHERE org=? GROUP BY state", org),
		"workers": t.rows("SELECT * FROM workers WHERE org=? ORDER BY seen DESC LIMIT 200", org),
		"runs":    t.rows("SELECT id,name,version,state,created,ended FROM runs WHERE org=? ORDER BY created DESC LIMIT 100", org),
		"flows":   t.rows("SELECT name,version,next_at FROM flows WHERE org=? ORDER BY name,version DESC", org),
		"events":  t.rows("SELECT * FROM events WHERE org=? ORDER BY at DESC LIMIT 100", org),
		"trend":   t.rows("SELECT CAST(ended/60000 AS BIGINT) AS minute,state,count(*) AS n FROM tasks WHERE org=? AND ended>? AND state IN ('failed','succeeded') GROUP BY 1,2", org, now()-3600000),
		"queue":   t.rows("SELECT run,id,kind,pool,state,priority,attempt,owner,error,due FROM tasks WHERE org=? AND state IN ('queued','running','retry','blocked') ORDER BY priority DESC,due LIMIT 100", org),
		"dead":    t.rows("SELECT run,id,error,attempt,ended FROM tasks WHERE org=? AND state='failed' ORDER BY ended DESC LIMIT 100", org)}
	if t.role == "admin" || t.role == "root" {
		data["keys"] = t.rows("SELECT id,label,role FROM keys WHERE org=?", org)
	}
	return data
}
func (t *Tx) handle(r *http.Request, path []string, body []byte) any {
	resource := path[0]
	id := ""
	if len(path) > 1 {
		id = path[1]
	}
	if resource == "worker" && r.Method == "POST" {
		return t.work(id, body)
	}
	check(t.role != "worker", 403, "Worker token cannot access console")
	admin := t.role == "root" || t.role == "admin"
	if r.Method == "GET" {
		switch resource {
		case "overview":
			return t.snapshot()
		case "events":
			return t.rows("SELECT * FROM events WHERE org=? ORDER BY at DESC LIMIT 300", t.org)
		case "runs":
			if id == "" {
				return t.rows("SELECT id,name,state,created,ended,version FROM runs WHERE org=? ORDER BY created DESC LIMIT 500", t.org)
			}
			item := t.one("SELECT id,name,state,created,ended,spec,version FROM runs WHERE org=? AND id=?", t.org, id)
			check(item != nil, 404, "Run not found")
			item["spec"] = raw(item["spec"])
			tasks := t.rows("SELECT id,kind,pool,priority,state,attempt,owner,started,ended,error,result FROM tasks WHERE run=? ORDER BY id", id)
			for _, d := range tasks {
				d["result"] = raw(d["result"])
			}
			item["tasks"] = tasks
			item["events"] = t.rows("SELECT * FROM events WHERE run=? ORDER BY at DESC LIMIT 500", id)
			return item
		case "flows":
			if id == "" {
				return t.rows("SELECT name,version,next_at FROM flows WHERE org=? ORDER BY name,version DESC", t.org)
			}
			return t.flow(id, r.URL.Query().Get("version"))
		}
	}
	check(r.Method == "POST", 405, "Expected POST")
	check(t.role != "viewer", 403, "Read-only access")
	switch resource {
	case "flows":
		var f Flow
		decode(body, &f)
		return t.deploy(f)
	case "runs":
		if id != "" {
			check(len(path) == 3, 400, "Missing action")
			return t.control(id, path[2])
		}
		var q struct {
			Flow    *Flow  `json:"flow"`
			Name    string `json:"name"`
			Version int    `json:"version"`
		}
		decode(body, &q)
		key := r.Header.Get("Idempotency-Key")
		check(!strings.HasPrefix(key, "timer:"), 400, "Reserved key prefix")
		if q.Flow != nil {
			return t.start(*q.Flow, 0, key)
		}
		v := ""
		if q.Version > 0 {
			v = fmt.Sprint(q.Version)
		}
		row := t.flow(q.Name, v)
		return t.start(decodeFlow(string(row["spec"].(json.RawMessage))), num(row["version"]), key)
	}
	check(admin, 403, "Administrator required")
	t.lock()
	switch resource {
	case "workers":
		var x struct {
			Drain bool `json:"drain"`
		}
		decode(body, &x)
		d := 0
		if x.Drain {
			d = 1
		}
		check(t.exec("UPDATE workers SET drain=? WHERE id=? AND org=?", d, id, t.org) > 0, 404, "Unknown worker")
		t.event("", "", fmt.Sprintf("Worker %s drain=%v", id, x.Drain))
	case "settings":
		var x struct {
			Quota  int    `json:"quota"`
			Policy string `json:"policy"`
		}
		decode(body, &x)
		check(x.Quota >= 1 && x.Quota <= 1000000 && map[string]bool{"resource": true, "round-robin": true, "weighted": true, "least-loaded": true, "fair": true, "priority": true}[x.Policy], 400, "Invalid policy or quota")
		t.exec("UPDATE tenants SET policy=?,quota=? WHERE id=?", x.Policy, x.Quota, t.org)
		t.event("", "", "Updated workspace: "+x.Policy)
	case "keys", "tenants":
		if id != "" && resource == "keys" {
			check(id != "root" && id != "fleet" && t.exec("DELETE FROM keys WHERE id=? AND org=?", id, t.org) == 1, 400, "Key cannot be revoked")
			t.event("", "", "Revoked key "+id)
			return M{"ok": true}
		}
		var x struct {
			Label string `json:"label"`
			Role  string `json:"role"`
		}
		decode(body, &x)
		check(valid.MatchString(x.Label), 400, "Use a short name without spaces")
		org := t.org
		if resource == "tenants" {
			check(t.role == "root", 403, "Root key required")
			org = x.Label
			x.Role = "admin"
			check(t.exec("INSERT INTO tenants(id) VALUES(?) ON CONFLICT DO NOTHING", org) == 1, 409, "Workspace exists")
		}
		check(map[string]bool{"admin": true, "operator": true, "viewer": true, "worker": true}[x.Role], 400, "Invalid role")
		token := "ff_" + uid() + uid()
		kid := uid()
		t.exec("INSERT INTO keys(id,org,digest,role,label) VALUES(?,?,?,?,?)", kid, org, digest(token), x.Role, x.Label)
		t.event("", "", "Issued "+x.Role+" key for "+x.Label)
		return M{"key": token, "id": kid, "org": org}
	default:
		panic(problem{404, "Unknown endpoint"})
	}
	return M{"ok": true}
}
func (t *Tx) flow(name, v string) M {
	q := "SELECT version,spec,next_at FROM flows WHERE org=? AND name=?"
	args := []any{t.org, name}
	if v != "" {
		q += " AND CAST(version AS TEXT)=?"
		args = append(args, v)
	}
	item := t.one(q+" ORDER BY version DESC LIMIT 1", args...)
	check(item != nil, 404, "Unknown workflow or version")
	item["spec"] = raw(item["spec"])
	return item
}
func errInfo(x any) problem {
	if p, ok := x.(problem); ok {
		return p
	}
	log.Printf("request: %v", x)
	return problem{500, "Internal error; check server logs"}
}
func (a *Engine) handler() http.Handler {
	mux := http.NewServeMux()
	a.identityRoutes(mux)
	dist, e := fs.Sub(assets, "web/dist")
	must(e)
	mux.Handle("/", http.FileServer(http.FS(dist)))
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if a.db.Ping() != nil {
			http.Error(w, "database unavailable", 503)
			return
		}
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		a.telemetry.write(w)
		var counts []M
		a.tx(func(t *Tx) { counts = t.rows("SELECT state,count(*) AS n FROM tasks GROUP BY state") })
		fmt.Fprintf(w, "forgeflow_requests_total %d\nforgeflow_errors_total %d\n", a.requests.Load(), a.failures.Load())
		for _, v := range counts {
			fmt.Fprintf(w, "forgeflow_tasks{state=%q} %d\n", v["state"], num(v["n"]))
		}
	})
	mux.HandleFunc("/ws", a.stream)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		defer a.telemetry.observe(time.Now())
		a.requests.Add(1)
		defer func() {
			if x := recover(); x != nil {
				a.failures.Add(1)
				p := errInfo(x)
				w.WriteHeader(p.Code)
				fmt.Fprintln(w, js(M{"error": p.Message}))
			}
		}()
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 10<<20))
		check(e == nil, 413, "Body too large")
		var out any
		a.tx(func(t *Tx) {
			t.auth(key)
			a.allow(digest(key))
			out = t.handle(r, strings.Split(strings.TrimPrefix(r.URL.Path, "/api/"), "/"), body)
		})
		must(json.NewEncoder(w).Encode(out))
	})
	return mux
}
func (a *Engine) stream(w http.ResponseWriter, r *http.Request) {
	c, e := websocket.Accept(w, r, nil)
	if e != nil {
		return
	}
	defer c.CloseNow()
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var token string
	if wsjson.Read(ctx, c, &token) != nil {
		return
	}
	ctx = c.CloseRead(r.Context())
	defer func() {
		if recover() != nil {
			c.Close(websocket.StatusPolicyViolation, "Key expired")
		}
	}()
	var prev int64 = -1
	for i := 0; ; i++ {
		v := a.rev.Load()
		if v != prev || i%5 == 0 {
			var view M
			a.tx(func(t *Tx) { t.auth(token); check(t.role != "worker", 403, "Denied"); view = t.snapshot() })
			timeout, stop := context.WithTimeout(ctx, 4*time.Second)
			e := wsjson.Write(timeout, c, view)
			stop()
			if e != nil {
				return
			}
			prev = v
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}
