package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

type Agent struct {
	ID     string   `json:"id"`
	Pool   string   `json:"pool"`
	Kinds  []string `json:"kinds"`
	Slots  int      `json:"slots"`
	Used   int      `json:"used"`
	CPU    int      `json:"cpu"`
	Memory int      `json:"memory"`
}
type Job struct {
	Task       Task   `json:"task"`
	Run        string `json:"run"`
	Fence      string `json:"fence"`
	Attempt    int64  `json:"attempt"`
	Parents    M      `json:"parents"`
	Checkpoint any    `json:"checkpoint"`
}
type Report struct {
	Run        string `json:"run"`
	ID         string `json:"id"`
	Fence      string `json:"fence"`
	Error      string `json:"error"`
	Result     any    `json:"result"`
	Checkpoint any    `json:"checkpoint"`
	Log        string `json:"log"`
}
type Packet struct {
	Agent   Agent    `json:"agent"`
	Reports []Report `json:"reports"`
}

func (t *Tx) register(w Agent) bool {
	check(valid.MatchString(w.ID) && valid.MatchString(w.Pool) && w.Slots >= 1 && w.Slots <= 128 && w.Used >= 0 && w.Used <= w.Slots && len(w.Kinds) > 0 && len(w.Kinds) <= 128, 400, "Invalid worker registration")
	for _, k := range w.Kinds {
		check(valid.MatchString(k), 400, "Invalid kind")
	}
	t.actor = w.ID
	t.exec(`INSERT INTO workers(org,id,pool,kinds,slots,used,cpu,memory,seen) VALUES(?,?,?,?,?,?,?,?,?)
 ON CONFLICT(org,id) DO UPDATE SET pool=excluded.pool,kinds=excluded.kinds,slots=excluded.slots,used=excluded.used,cpu=excluded.cpu,memory=excluded.memory,seen=excluded.seen`, t.org, w.ID, w.Pool, strings.Join(w.Kinds, ","), w.Slots, w.Used, w.CPU, w.Memory, now())
	return num(t.one("SELECT drain FROM workers WHERE org=? AND id=?", t.org, w.ID)["drain"]) == 0
}
func score(policy string, r M) float64 {
	slots := float64(num(r["slots"]))
	used := float64(num(r["used"]))
	n := float64(num(r["dispatched"]))
	switch policy {
	case "round-robin":
		return n
	case "weighted":
		return n / slots
	case "least-loaded":
		return used
	case "resource":
		return 60*used/slots + 0.25*float64(max(0, num(r["cpu"]))) + 0.15*float64(max(0, num(r["memory"])))
	}
	return 0
}
func (t *Tx) poll(w Agent) M {
	jobs := []Job{}
	out := M{"jobs": jobs, "lease_ms": t.app.lease}
	if !t.register(w) || w.Used == w.Slots {
		return out
	}
	count := num(t.one("SELECT count(*) AS n FROM tasks WHERE org=? AND owner=? AND state='running'", t.org, w.ID)["n"])
	free := min(32, w.Slots-max(int(count), w.Used))
	if free < 1 {
		return out
	}
	args := []any{t.org, w.Pool, now()}
	for _, k := range w.Kinds {
		args = append(args, k)
	}
	policy := t.one("SELECT policy FROM tenants WHERE id=?", t.org)["policy"].(string)
	order := "t.priority DESC,t.due,t.run,t.id"
	if policy == "fair" {
		order = "row_number() OVER (PARTITION BY t.run ORDER BY t.priority DESC,t.due,t.id),t.priority DESC,t.due,t.run"
	}
	rows := t.rows(`SELECT t.run,t.id,t.attempt,t.kind,t.due,t.checkpoint FROM tasks t JOIN runs r ON t.run=r.id
 WHERE t.org=? AND t.pool=? AND t.state IN ('queued','retry') AND t.due<=? AND r.state='running'
 AND t.kind IN (`+strings.Repeat("?,", len(w.Kinds)-1)+`?) ORDER BY `+order+` LIMIT 64`, args...)
	if len(rows) == 0 {
		return out
	}

	peers := t.rows("SELECT * FROM workers WHERE org=? AND pool=? AND drain=0 AND seen>? AND used<slots", t.org, w.Pool, now()-1800)
	scores := map[string]float64{}
	for _, p := range peers {
		scores[p["id"].(string)] = score(policy, p)
	}
	flows := map[string]map[string]Task{}
	claims := []M{}
	payloadBytes := 0
	for _, r := range rows {
		if len(jobs) >= free {
			break
		}
		// After a short preference window any capable worker may steal pending work.
		if now()-num(r["due"]) < 350 {
			best := math.Inf(1)
			for _, p := range peers {
				if slices.Contains(strings.Split(p["kinds"].(string), ","), r["kind"].(string)) {
					best = min(best, scores[p["id"].(string)])
				}
			}
			if scores[w.ID] > best {
				continue
			}
		}
		run := r["run"].(string)
		id := r["id"].(string)
		if flows[run] == nil {
			flows[run] = map[string]Task{}
			for _, d := range decodeFlow(t.one("SELECT spec FROM runs WHERE id=?", run)["spec"].(string)).Tasks {
				flows[run][d.ID] = d
			}
		}
		d := flows[run][id]
		fence := uid()
		ts := now()
		parents := M{}
		for _, dep := range d.Depends {
			parents[dep] = raw(t.one("SELECT result FROM tasks WHERE run=? AND id=?", run, dep)["result"])
		}
		cp := raw(r["checkpoint"])
		payloadBytes += len(js(parents)) + len(cp) + len(js(d))
		if payloadBytes > 8<<20 {
			break
		}
		if t.app.pg {
			claims = append(claims, M{"run": run, "id": id, "fence": fence, "lease": ts + min(t.app.lease, int64(d.Timeout)*1000), "started": ts})
		} else {
			t.exec("UPDATE tasks SET state='running',owner=?,fence=?,lease=?,started=?,attempt=attempt+1 WHERE run=? AND id=?", w.ID, fence, ts+min(t.app.lease, int64(d.Timeout)*1000), ts, run, id)
		}
		jobs = append(jobs, Job{d, run, fence, num(r["attempt"]) + 1, parents, cp})
		if policy == "round-robin" || policy == "weighted" {
			scores[w.ID] += score(policy, M{"slots": w.Slots, "dispatched": 1})
		}
		t.event(run, id, fmt.Sprintf("Claimed by %s · attempt %d", w.ID, num(r["attempt"])+1))
	}
	if len(claims) > 0 {
		t.exec(`UPDATE tasks AS t SET state='running',owner=?,fence=c.fence,lease=c.lease,started=c.started,attempt=t.attempt+1
 FROM jsonb_to_recordset(?::jsonb) c(run text,id text,fence text,lease bigint,started bigint)
 WHERE t.run=c.run AND t.id=c.id AND t.org=?`, w.ID, js(claims), t.org)
	}
	t.exec("UPDATE workers SET used=?,dispatched=dispatched+? WHERE org=? AND id=?", w.Used+len(jobs), len(jobs), t.org, w.ID)
	out["jobs"] = jobs
	return out
}
func (t *Tx) report(w Agent, reps []Report, heartbeat bool) M {
	check(len(reps) <= 128, 400, "Report batch too large")
	if heartbeat {
		t.register(w)
	} else {
		t.actor = w.ID
	}
	accepted := []string{}
	flows := map[string]Flow{}
	changed := map[string]bool{}
	// The common PostgreSQL completion path verifies every fence in one atomic update.
	if t.app.pg && !heartbeat && len(reps) > 0 {
		batch := []M{}
		for _, p := range reps {
			if p.Error != "" || len(js(p.Result)) > 65536 {
				break
			}
			batch = append(batch, M{"run": p.Run, "id": p.ID, "fence": p.Fence, "output": js(p.Result)})
		}
		if len(batch) == len(reps) {
			ts := now()
			for _, r := range t.rows(`UPDATE tasks AS t SET state='succeeded',ended=?,result=c.output,error='',lease=0,fence=''
 FROM jsonb_to_recordset(?::jsonb) c(run text,id text,fence text,output text)
 WHERE t.org=? AND t.owner=? AND t.run=c.run AND t.id=c.id AND t.fence=c.fence AND t.state='running' AND t.lease>?
 RETURNING t.run,t.id,c.fence`, ts, js(batch), t.org, w.ID, ts) {
				run := r["run"].(string)
				accepted = append(accepted, r["fence"].(string))
				changed[run] = true
				t.event(run, r["id"].(string), "Succeeded")
			}
			for run := range changed {
				f := decodeFlow(t.one("SELECT spec FROM runs WHERE id=?", run)["spec"].(string))
				t.advance(run, f)
			}
			return M{"accepted": accepted}
		}
	}
	for _, p := range reps {
		r := t.one("SELECT attempt,started,lease FROM tasks WHERE org=? AND run=? AND id=? AND owner=? AND fence=? AND state='running'", t.org, p.Run, p.ID, w.ID, p.Fence)
		if r == nil || num(r["lease"]) <= now() {
			continue
		}
		f, ok := flows[p.Run]
		if !ok {
			f = decodeFlow(t.one("SELECT spec FROM runs WHERE id=?", p.Run)["spec"].(string))
			flows[p.Run] = f
		}
		var d Task
		for _, task := range f.Tasks {
			if task.ID == p.ID {
				d = task
				break
			}
		}
		accepted = append(accepted, p.Fence)
		if heartbeat {
			until := min(now()+t.app.lease, num(r["started"])+int64(d.Timeout)*1000)
			t.exec("UPDATE tasks SET lease=? WHERE run=? AND id=?", until, p.Run, p.ID)
			if p.Checkpoint != nil && len(js(p.Checkpoint)) <= 65536 {
				t.exec("UPDATE tasks SET checkpoint=? WHERE run=? AND id=?", js(p.Checkpoint), p.Run, p.ID)
			}
			if p.Log != "" && len(p.Log) < 2000 {
				t.event(p.Run, p.ID, p.Log)
			}
			continue
		}
		if len(js(p.Result)) > 65536 {
			p.Error = "Result exceeds 64 KiB"
			p.Result = nil
		}
		if p.Error != "" {
			t.failure(p.Run, d, num(r["attempt"]), p.Error)
		} else {
			t.exec("UPDATE tasks SET state='succeeded',ended=?,result=?,error='',lease=0,fence='' WHERE run=? AND id=?", now(), js(p.Result), p.Run, p.ID)
			t.event(p.Run, p.ID, "Succeeded")
		}
		changed[p.Run] = true
	}
	for run := range changed {
		t.advance(run, flows[run])
	}
	return M{"accepted": accepted}
}
func (t *Tx) failure(run string, d Task, attempt int64, msg string) {
	state := "failed"
	due := now()
	if attempt <= int64(d.Retries) {
		state = "retry"
		due += 500 << min(attempt-1, 7)
	}
	if len(msg) > 1500 {
		msg = string([]rune(msg)[:min(1000, len([]rune(msg)))])
	}
	t.exec("UPDATE tasks SET state=?,due=?,ended=?,error=?,lease=0,fence='' WHERE run=? AND id=?", state, due, now(), msg, run, d.ID)
	t.event(run, d.ID, state+" · "+msg)
}
func (a *Engine) maintain(org string) {
	a.tx(func(t *Tx) {
		t.org = org
		t.lock()
		// One tick owner per tenant across all API replicas.
		if t.exec("UPDATE tenants SET tick=? WHERE id=? AND tick<?", now(), org, now()-300) == 0 {
			return
		}
		expired := t.rows("SELECT run,id,attempt FROM tasks WHERE org=? AND state='running' AND lease<=? LIMIT 500", org, now())
		flows := map[string]Flow{}
		for _, r := range expired {
			run := r["run"].(string)
			f, ok := flows[run]
			if !ok {
				f = decodeFlow(t.one("SELECT spec FROM runs WHERE id=?", run)["spec"].(string))
				flows[run] = f
			}
			for _, d := range f.Tasks {
				if d.ID == r["id"] {
					t.failure(run, d, num(r["attempt"]), "Lease expired or task timed out")
					break
				}
			}
		}
		for id, f := range flows {
			t.advance(id, f)
		}
	})
	a.tx(func(t *Tx) {
		t.org = org
		t.lock()
		for _, r := range t.rows("SELECT * FROM flows WHERE org=? AND next_at>0 AND next_at<=?", org, now()) {
			f := decodeFlow(r["spec"].(string))
			v := num(r["version"])
			t.start(f, v, fmt.Sprintf("timer:%s:%d:%d", f.Name, v, num(r["next_at"])))
			t.exec("UPDATE flows SET next_at=? WHERE org=? AND name=? AND version=?", now()+1000*int64(f.Every), org, f.Name, v)
		}
	})
}
func (a *Engine) loop() {
	for range time.Tick(400 * time.Millisecond) {
		safe(func() {
			var orgs []M
			a.tx(func(t *Tx) { orgs = t.rows("SELECT id FROM tenants") })
			for _, o := range orgs {
				safe(func() { a.maintain(o["id"].(string)) })
			}
		})
	}
}
