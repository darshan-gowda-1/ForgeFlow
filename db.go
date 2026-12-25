package main

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/nats-io/nats.go"
	_ "github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/embed"
	"log"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed schema.sql
var schema string

type M = map[string]any

func now() int64             { return time.Now().UnixMilli() }
func uid() string            { b := make([]byte, 16); _, e := rand.Read(b); must(e); return hex.EncodeToString(b) }
func digest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func js(x any) string        { b, e := json.Marshal(x); must(e); return string(b) }
func must(e error) {
	if e != nil {
		panic(e)
	}
}
func unpack(s string, v any) { must(json.Unmarshal([]byte(s), v)) }
func num(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int32:
		return int64(x)
	case int:
		return int64(x)
	case float64:
		return int64(x)
	}
	return 0
}

type problem struct {
	Code    int
	Message string
}

func check(ok bool, code int, msg string) {
	if !ok {
		panic(problem{code, msg})
	}
}

type Engine struct {
	telemetry               telemetry
	db                      *sql.DB
	pg                      bool
	lease                   int64
	bus                     nats.JetStreamContext
	mu                      sync.Mutex
	limits                  map[string]*bucket
	requests, failures, rev atomic.Int64
}
type Tx struct {
	*sql.Tx
	org, actor, role string
	app              *Engine
	dirty            bool
	events           []any
}

func openDB(url, key string) *Engine {
	pg := strings.HasPrefix(url, "postgres")
	driver := "sqlite3"
	if pg {
		driver = "pgx"
	}
	db, err := sql.Open(driver, url)
	must(err)
	if !pg {
		db.SetMaxOpenConns(1)
	} else {
		db.SetMaxOpenConns(24)
	}
	a := &Engine{db: db, pg: pg, lease: 6000, limits: map[string]*bucket{}}
	a.telemetry.configure()
	for _, s := range strings.Split(schema, ";") {
		if strings.TrimSpace(s) != "" {
			_, e := db.Exec(s)
			must(e)
		}
	}
	a.tx(func(t *Tx) {
		t.exec("INSERT INTO tenants(id) VALUES('default') ON CONFLICT DO NOTHING")
		t.exec("INSERT INTO keys(id,org,digest,role,label) VALUES('root','default',?,'root','Bootstrap admin') ON CONFLICT(id) DO UPDATE SET digest=excluded.digest", digest(key))
		if w := os.Getenv("FORGE_WORKER_KEY"); w != "" {
			if len(w) < 16 || w == key {
				panic("use a distinct worker key of at least 16 characters")
			}
			t.exec("INSERT INTO keys(id,org,digest,role,label) VALUES('fleet','default',?,'worker','Managed fleet') ON CONFLICT(id) DO UPDATE SET digest=excluded.digest", digest(w))
		} else {
			t.exec("DELETE FROM keys WHERE id='fleet'")
		}
	})
	if u := os.Getenv("NATS_URL"); u != "" {
		nc, e := nats.Connect(u, nats.MaxReconnects(-1))
		must(e)
		a.bus, e = nc.JetStream()
		must(e)
		if _, e = a.bus.StreamInfo("FORGEFLOW"); e != nil {
			_, e = a.bus.AddStream(&nats.StreamConfig{Name: "FORGEFLOW", Subjects: []string{"forgeflow.events.*"}, MaxAge: 7 * 24 * time.Hour})
			must(e)
		}
	}
	return a
}

// Roll back on every panic, including constraint errors and rejected state transitions.
func (a *Engine) tx(fn func(*Tx)) {
	x, e := a.db.Begin()
	must(e)
	defer x.Rollback()
	t := &Tx{Tx: x, app: a, actor: "system"}
	fn(t)
	for len(t.events) > 0 {
		n := min(len(t.events), 7*100)
		t.exec("INSERT INTO events(id,org,at,run,task,message,actor) VALUES "+strings.TrimSuffix(strings.Repeat("(?,?,?,?,?,?,?),", n/7), ","), t.events[:n]...)
		t.events = t.events[n:]
	}
	must(x.Commit())
	if t.dirty {
		a.rev.Add(1)
	}
}
func (t *Tx) sql(s string) string {
	if !t.app.pg {
		return s
	}
	p := strings.Split(s, "?")
	var b strings.Builder
	b.WriteString(p[0])
	for i, v := range p[1:] {
		fmt.Fprintf(&b, "$%d%s", i+1, v)
	}
	return b.String()
}
func (t *Tx) exec(s string, args ...any) int64 {
	r, e := t.Exec(t.sql(s), args...)
	must(e)
	n, e := r.RowsAffected()
	must(e)
	return n
}
func (t *Tx) rows(s string, args ...any) []M {
	r, e := t.Query(t.sql(s), args...)
	must(e)
	defer r.Close()
	cols, e := r.Columns()
	must(e)
	out := []M{}
	for r.Next() {
		v := make([]any, len(cols))
		dest := make([]any, len(cols))
		for i := range v {
			dest[i] = &v[i]
		}
		must(r.Scan(dest...))
		m := M{}
		for i, k := range cols {
			m[k] = v[i]
		}
		out = append(out, m)
	}
	must(r.Err())
	return out
}
func (t *Tx) one(s string, args ...any) M {
	r := t.rows(s, args...)
	if len(r) == 0 {
		return nil
	}
	return r[0]
}
func (t *Tx) auth(key string) {
	r := t.one("SELECT org,role,label FROM keys WHERE digest=?", digest(key))
	if r == nil && strings.HasPrefix(key, "ffs_") {
		r = t.one("SELECT org,role,label FROM login_sessions WHERE digest=? AND expires>?", digest(key), now())
	}
	check(r != nil, 401, "Invalid or revoked key")
	t.org = r["org"].(string)
	t.actor = r["label"].(string)
	t.role = r["role"].(string)
}
func (t *Tx) lock() {
	if t.app.pg {
		t.one("SELECT id FROM tenants WHERE id=? FOR UPDATE", t.org)
	}
}
func (t *Tx) event(run, id, msg string) {
	t.events = append(t.events, uid(), t.org, now(), run, id, msg, t.actor)
	t.dirty = true
}
func safe(fn func()) {
	defer func() {
		if e := recover(); e != nil {
			log.Printf("background: %v", e)
		}
	}()
	fn()
}

// The SQL outbox and stable NATS message IDs allow replay after a broker outage.
func (a *Engine) relay() {
	for {
		time.Sleep(150 * time.Millisecond)
		safe(func() {
			var rows []M
			a.tx(func(t *Tx) { rows = t.rows("SELECT * FROM events WHERE sent=0 ORDER BY at LIMIT 250") })
			if len(rows) == 0 {
				return
			}
			ids := []any{}
			for _, r := range rows {
				if _, e := a.bus.Publish("forgeflow.events."+r["org"].(string), []byte(js(r)), nats.MsgId(r["id"].(string))); e != nil {
					log.Println(e)
					break
				}
				ids = append(ids, r["id"])
			}
			if len(ids) > 0 {
				a.tx(func(t *Tx) {
					t.exec("UPDATE events SET sent=1 WHERE id IN ("+strings.Repeat("?,", len(ids)-1)+"?)", ids...)
				})
			}
		})
	}
}
