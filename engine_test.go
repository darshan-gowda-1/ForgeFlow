package main

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"testing"
)

const testKey = "123456789012345678901234567890"

func testEngine(t *testing.T) *Engine {
	t.Helper()
	t.Setenv("NATS_URL", "")
	t.Setenv("REDIS_URL", "")
	a := openDB(":memory:", testKey)
	t.Cleanup(func() { a.db.Close() })
	return a
}
func (a *Engine) asRoot(fn func(*Tx)) { a.tx(func(t *Tx) { t.auth(testKey); t.lock(); fn(t) }) }
func expect(t *testing.T, n int, f func()) {
	t.Helper()
	defer func() {
		p, ok := recover().(problem)
		if !ok || p.Code != n {
			t.Fatalf("expected %d, got %v", n, p)
		}
	}()
	f()
}
func wf(tasks ...Task) Flow { return Flow{Name: "test", Tasks: tasks} }
func echo(id string, parents ...string) Task {
	return Task{ID: id, Kind: "echo", Retries: 1, Depends: parents}
}
func agent(id string) Agent { return Agent{ID: id, Pool: "cpu", Kinds: []string{"echo"}, Slots: 8} }
func (a *Engine) claim(id string) []Job {
	var got []Job
	a.asRoot(func(t *Tx) { got = t.poll(agent(id))["jobs"].([]Job) })
	return got
}
func (a *Engine) send(id string, p Report) bool {
	var ok bool
	a.asRoot(func(t *Tx) { ok = len(t.report(agent(id), []Report{p}, false)["accepted"].([]string)) == 1 })
	return ok
}
func (a *Engine) submit(f Flow) string {
	var run string
	a.asRoot(func(t *Tx) { run = t.start(f, 0, "")["id"].(string) })
	return run
}
func (a *Engine) state(run string) string {
	var s string
	a.asRoot(func(t *Tx) { s = t.one("SELECT state FROM runs WHERE id=?", run)["state"].(string) })
	return s
}
func finish(j Job) Report { return Report{Run: j.Run, ID: j.Task.ID, Fence: j.Fence, Result: true} }
func TestRandomDAG(t *testing.T) {
	// Deterministic property tests include disconnected roots, diamonds and long chains.
	for seed := int64(1); seed <= 100; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			rng := rand.New(rand.NewSource(seed))
			f := wf()
			for i := 0; i < 40; i++ {
				d := echo(fmt.Sprint(i))
				for j := 0; j < i; j++ {
					if rng.Intn(8) == 0 {
						d.Depends = append(d.Depends, fmt.Sprint(j))
					}
				}
				f.Tasks = append(f.Tasks, d)
			}
			rng.Shuffle(len(f.Tasks), func(i, j int) { f.Tasks[i], f.Tasks[j] = f.Tasks[j], f.Tasks[i] })
			seen := map[string]bool{}
			for _, k := range validate(&f) {
				d := f.Tasks[k]
				for _, p := range d.Depends {
					if !seen[p] {
						t.Fatal("parent after child")
					}
				}
				seen[d.ID] = true
			}
			if len(seen) != 40 {
				t.Fatal("missing nodes")
			}
		})
	}
}
func TestCycleLengths(t *testing.T) {
	for n := 1; n <= 100; n++ {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			f := wf()
			for i := 0; i < n; i++ {
				f.Tasks = append(f.Tasks, echo(fmt.Sprint(i), fmt.Sprint((i+1)%n)))
			}
			expect(t, 400, func() { validate(&f) })
		})
	}
}
func TestValidation(t *testing.T) {
	for _, bad := range []Flow{wf(), wf(echo("a"), echo("a")), wf(echo("a", "b")), wf(echo("!")), wf(echo("a"), echo("b", "a", "a")), wf(Task{ID: "a", Kind: "echo", Input: strings.Repeat("a", 65537)}), wf(Task{ID: "a", Kind: "echo", Retries: 21}), wf(Task{ID: "a", Kind: "echo", When: &Condition{Task: "b"}})} {
		expect(t, 400, func() { validate(&bad) })
	}
}
func TestLeaseFencing(t *testing.T) {
	a := testEngine(t)
	id := a.submit(wf(echo("a")))
	j := a.claim("lost")[0]
	a.asRoot(func(t *Tx) { t.exec("UPDATE tasks SET lease=1") })
	if a.send("lost", finish(j)) {
		t.Fatal("accepted expired attempt")
	}
	a.maintain("default")
	a.asRoot(func(t *Tx) { t.exec("UPDATE tasks SET due=1") })
	fresh := a.claim("new")[0]
	if fresh.Attempt != 2 || a.send("lost", finish(j)) || a.send("other", finish(fresh)) {
		t.Fatal("wrong ownership")
	}
	if !a.send("new", finish(fresh)) || a.send("new", finish(fresh)) || a.state(id) != "succeeded" {
		t.Fatal("completion was not fenced")
	}
}
func TestCompetingClaims(t *testing.T) {
	a := testEngine(t)
	a.submit(wf(echo("single")))
	var wg sync.WaitGroup
	counts := make(chan int, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); counts <- len(a.claim(fmt.Sprint("w", i))) }()
	}
	wg.Wait()
	close(counts)
	n := 0
	for c := range counts {
		n += c
	}
	if n != 1 {
		t.Fatal(n)
	}
}
func TestPauseCancel(t *testing.T) {
	a := testEngine(t)
	id := a.submit(wf(echo("a"), echo("b", "a")))
	j := a.claim("w")[0]
	a.asRoot(func(t *Tx) { t.control(id, "pause") })
	a.send("w", finish(j))
	if len(a.claim("w")) != 0 {
		t.Fatal("dispatched while paused")
	}
	a.asRoot(func(t *Tx) { t.control(id, "resume") })
	next := a.claim("w")[0]
	a.asRoot(func(t *Tx) { t.control(id, "cancel") })
	if a.send("w", finish(next)) || a.state(id) != "cancelled" {
		t.Fatal("cancelled run accepted late report")
	}
}
func TestBranchesAndRetries(t *testing.T) {
	a := testEngine(t)
	b := echo("b", "a")
	b.When = &Condition{"a", false}
	c := echo("c", "a")
	c.Retries = 0
	id := a.submit(wf(echo("a"), b, c, echo("d", "b")))
	a.send("w", finish(a.claim("w")[0]))
	jobs := a.claim("w")
	if len(jobs) != 1 || jobs[0].Task.ID != "c" {
		t.Fatal(jobs)
	}
	p := finish(jobs[0])
	p.Error = "expected"
	a.send("w", p)
	if a.state(id) != "failed" {
		t.Fatal("not terminal")
	}
	a.asRoot(func(t *Tx) { t.control(id, "retry") })
	j := a.claim("w")
	if len(j) != 1 || j[0].Task.ID != "c" {
		t.Fatal("replayed successful ancestor")
	}
	a.send("w", finish(j[0]))
	if a.state(id) != "succeeded" {
		t.Fatal("retry failed")
	}
}
func TestVersionsAndTimer(t *testing.T) {
	a := testEngine(t)
	f := wf(echo("x"))
	f.Every = 10
	a.asRoot(func(t *Tx) { t.deploy(f); t.deploy(f); t.exec("UPDATE flows SET next_at=1 WHERE version=2") })
	a.maintain("default")
	a.maintain("default")
	a.asRoot(func(x *Tx) {
		rows := x.rows("SELECT version FROM runs")
		if len(rows) != 1 || num(rows[0]["version"]) != 2 {
			t.Fatal(rows)
		}
	})
}
func TestPriorityPoolAndAdmission(t *testing.T) {
	a := testEngine(t)
	high := echo("high")
	high.Priority = 100
	gpu := echo("gpu")
	gpu.Pool = "gpu"
	a.asRoot(func(t *Tx) { t.exec("UPDATE tenants SET quota=3") })
	a.submit(wf(echo("low"), high, gpu))
	expect(t, 429, func() { a.submit(wf(echo("overflow"))) })
	j := a.claim("w")
	if len(j) != 2 || j[0].Task.ID != "high" {
		t.Fatal(j)
	}
}
func TestRollback(t *testing.T) {
	a := testEngine(t)
	expect(t, 409, func() { a.asRoot(func(x *Tx) { x.start(wf(echo("x")), 0, "same"); x.start(wf(echo("y")), 0, "same") }) })
	if len(a.claim("w")) != 0 {
		t.Fatal("partial transaction")
	}
}
func TestHandlerError(t *testing.T) {
	r := perform(context.Background(), Job{Task: Task{Kind: "sum", Input: "bad"}})
	if r.Error == "" {
		t.Fatal("expected invalid input error")
	}
}
