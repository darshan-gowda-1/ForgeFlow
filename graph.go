package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type Flow struct {
	Name  string `json:"name"`
	Every int    `json:"every_seconds,omitempty"`
	Tasks []Task `json:"tasks"`
}
type Task struct {
	ID       string     `json:"id"`
	Kind     string     `json:"kind"`
	Pool     string     `json:"pool,omitempty"`
	Depends  []string   `json:"depends_on,omitempty"`
	Input    any        `json:"input,omitempty"`
	Retries  int        `json:"retries,omitempty"`
	Timeout  int        `json:"timeout,omitempty"`
	Priority int        `json:"priority,omitempty"`
	When     *Condition `json:"when,omitempty"`
	X        float64    `json:"x,omitempty"`
	Y        float64    `json:"y,omitempty"`
}
type Condition struct {
	Task   string `json:"task"`
	Equals any    `json:"equals"`
}

var valid = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_-]{0,62}$")

func validate(f *Flow) []int {
	check(valid.MatchString(f.Name), 400, "Use 1–63 letters, digits, underscores or hyphens for the workflow name")
	check(f.Every == 0 || f.Every >= 10 && f.Every <= 31536000, 400, "Interval must be 10 seconds to one year")
	check(len(f.Tasks) > 0 && len(f.Tasks) <= 500, 400, "Expected 1–500 tasks")
	index := map[string]int{}
	for i := range f.Tasks {
		d := &f.Tasks[i]
		if d.Pool == "" {
			d.Pool = "cpu"
		}
		if d.Timeout == 0 {
			d.Timeout = 60
		}
		check(valid.MatchString(d.ID) && valid.MatchString(d.Kind) && valid.MatchString(d.Pool), 400, "Invalid task id, kind or pool: "+d.ID)
		_, dup := index[d.ID]
		check(!dup, 400, "Duplicate task: "+d.ID)
		index[d.ID] = i
		check(d.Timeout > 0 && d.Timeout <= 86400 && d.Retries >= 0 && d.Retries <= 20 && d.Priority >= 0 && d.Priority <= 100, 400, "Invalid timeout, retries or priority for "+d.ID)
		check(len(js(d.Input)) <= 65536 && len(d.Depends) <= 32, 400, "Input or dependency limit exceeded")
	}
	order := []int{}
	marks := make([]int, len(f.Tasks))
	var visit func(int)
	visit = func(i int) {
		if marks[i] == 2 {
			return
		}
		d := f.Tasks[i]
		check(marks[i] != 1, 400, "Cycle at "+d.ID)
		marks[i] = 1
		seen := map[string]bool{}
		for _, parent := range d.Depends {
			j, ok := index[parent]
			check(ok && !seen[parent], 400, "Missing or repeated dependency: "+parent)
			seen[parent] = true
			visit(j)
		}
		check(d.When == nil || seen[d.When.Task], 400, "Condition must reference a direct dependency")
		marks[i] = 2
		order = append(order, i)
	}
	for i := range f.Tasks {
		visit(i)
	}
	check(len(js(f)) <= 900000, 400, "Workflow exceeds 900 KB")
	return order
}
func decodeFlow(s string) Flow { var f Flow; unpack(s, &f); return f }
func (t *Tx) deploy(f Flow) M {
	validate(&f)
	t.lock()
	v := num(t.one("SELECT COALESCE(MAX(version),0) AS v FROM flows WHERE org=? AND name=?", t.org, f.Name)["v"]) + 1
	t.exec("UPDATE flows SET next_at=0 WHERE org=? AND name=?", t.org, f.Name)
	next := int64(0)
	if f.Every > 0 {
		next = now() + int64(f.Every)*1000
	}
	t.exec("INSERT INTO flows(org,name,version,spec,next_at) VALUES(?,?,?,?,?)", t.org, f.Name, v, js(f), next)
	t.event("", "", fmt.Sprintf("Published %s · v%d", f.Name, v))
	return M{"name": f.Name, "version": v}
}
func (t *Tx) start(f Flow, v int64, key string) M {
	validate(&f)
	t.lock()
	spec := js(f)
	fp := digest(spec + fmt.Sprint(v))
	if key == "" {
		key = uid()
	}
	check(len(key) <= 150, 400, "Idempotency key too long")
	if r := t.one("SELECT id,state,fingerprint FROM runs WHERE org=? AND idem=?", t.org, key); r != nil {
		check(r["fingerprint"] == fp, 409, "Key reused with a different workflow")
		delete(r, "fingerprint")
		return r
	}
	n := num(t.one("SELECT count(*) AS n FROM tasks WHERE org=? AND state IN ('queued','blocked','running','retry')", t.org)["n"])
	check(n+int64(len(f.Tasks)) <= num(t.one("SELECT quota FROM tenants WHERE id=?", t.org)["quota"]), 429, "Workspace task quota reached")
	id := uid()
	ts := now()
	t.exec("INSERT INTO runs(id,org,name,version,state,created,idem,fingerprint,spec) VALUES(?,?,?,?,'running',?,?,?,?)", id, t.org, f.Name, v, ts, key, fp, spec)
	values := []string{}
	args := []any{}
	for _, d := range f.Tasks {
		s := "queued"
		if len(d.Depends) > 0 {
			s = "blocked"
		}
		values = append(values, "(?,?,?,?,?,?,?,?)")
		args = append(args, t.org, id, d.ID, d.Kind, d.Pool, d.Priority, s, ts)
	}
	t.exec("INSERT INTO tasks(org,run,id,kind,pool,priority,state,due) VALUES"+strings.Join(values, ","), args...)
	t.event(id, "", "Started "+f.Name)
	return M{"id": id, "state": "running"}
}

// Reconcile in topological order so skipped branches propagate in one pass.
func (t *Tx) advance(run string, f Flow) {
	// Independent batches only need a terminal check until the final completion.
	if len(f.Tasks) > 1 && !slices.ContainsFunc(f.Tasks, func(d Task) bool { return len(d.Depends) > 0 }) {
		if t.one("SELECT id FROM tasks WHERE run=? AND state IN ('queued','retry','running') LIMIT 1", run) != nil {
			return
		}
	}
	rows := t.rows("SELECT id,state,result FROM tasks WHERE run=?", run)
	states := map[string]string{}
	results := map[string]string{}
	for _, r := range rows {
		id := r["id"].(string)
		states[id] = r["state"].(string)
		results[id] = r["result"].(string)
	}
	done, failed := true, false
	for _, i := range validate(&f) {
		d := f.Tasks[i]
		s := states[d.ID]
		if s == "blocked" {
			wait, skip := false, false
			for _, p := range d.Depends {
				switch states[p] {
				case "failed", "skipped":
					skip = true
				case "succeeded":
				default:
					wait = true
				}
			}
			if skip || !wait {
				s = "queued"
				if skip || d.When != nil && results[d.When.Task] != js(d.When.Equals) {
					s = "skipped"
					t.event(run, d.ID, "Branch skipped")
				}
				t.exec("UPDATE tasks SET state=?,due=? WHERE run=? AND id=?", s, now(), run, d.ID)
				states[d.ID] = s
			}
		}
		switch s {
		case "failed":
			failed = true
		case "skipped", "succeeded":
		default:
			done = false
		}
	}
	if done {
		s := "succeeded"
		if failed {
			s = "failed"
		}
		t.exec("UPDATE runs SET state=?,ended=? WHERE id=?", s, now(), run)
		t.event(run, "", "Run "+s)
	}
}
func (t *Tx) control(id, op string) M {
	t.lock()
	r := t.one("SELECT * FROM runs WHERE org=? AND id=?", t.org, id)
	check(r != nil, 404, "Run not found")
	state := r["state"]
	next := ""
	end := int64(0)
	switch op {
	case "pause":
		check(state == "running", 409, "Run is not running")
		next = "paused"
	case "resume":
		check(state == "paused", 409, "Run is not paused")
		next = "running"
	case "cancel":
		check(state == "paused" || state == "running", 409, "Run already finished")
		next = "cancelled"
		end = now()
		t.exec("UPDATE tasks SET state='cancelled',ended=?,fence='',lease=0 WHERE run=? AND state IN ('queued','retry','running','blocked')", end, id)
	case "retry":
		check(state == "failed", 409, "Only failed runs can be retried")
		next = "running"
		t.exec("UPDATE tasks SET state='blocked',attempt=0,ended=0,started=0,error='',owner='',fence='',lease=0 WHERE run=? AND state IN ('failed','skipped')", id)
	default:
		panic(problem{400, "Unknown action"})
	}
	t.exec("UPDATE runs SET state=?,ended=? WHERE id=?", next, end, id)
	t.event(id, "", "Run action: "+op)
	if op == "retry" {
		t.advance(id, decodeFlow(r["spec"].(string)))
	}
	return M{"id": id, "state": next}
}
func raw(x any) json.RawMessage { return json.RawMessage(x.(string)) }
