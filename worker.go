package main

import (
	"context"
	"fmt"
	"github.com/darshan-gowda-1/forgeflow/rpc"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"log"
	"os"
	"runtime"
	"strings"
	"time"
)

type rpcServer struct {
	rpc.UnimplementedWorkerServer
	a *Engine
}

func (s *rpcServer) call(ctx context.Context, p *rpc.Envelope, op string) (resp *rpc.Envelope, err error) {
	defer func() {
		if x := recover(); x != nil {
			pr := errInfo(x)
			err = status.Error(codes.FailedPrecondition, pr.Message)
		}
	}()
	keys := metadata.ValueFromIncomingContext(ctx, "authorization")
	check(len(keys) == 1, 401, "Key required")
	s.a.tx(func(t *Tx) {
		key := strings.TrimPrefix(keys[0], "Bearer ")
		t.auth(key)
		s.a.allow(digest(key))
		resp = &rpc.Envelope{Json: []byte(js(t.work(op, p.Json)))}
	})
	return
}
func (s *rpcServer) Poll(c context.Context, p *rpc.Envelope) (*rpc.Envelope, error) {
	return s.call(c, p, "poll")
}
func (s *rpcServer) Finish(c context.Context, p *rpc.Envelope) (*rpc.Envelope, error) {
	return s.call(c, p, "finish")
}
func (s *rpcServer) Heartbeat(c context.Context, p *rpc.Envelope) (*rpc.Envelope, error) {
	return s.call(c, p, "heartbeat")
}
func perform(ctx context.Context, j Job) (p Report) {
	p = Report{Run: j.Run, ID: j.Task.ID, Fence: j.Fence}
	defer func() {
		if x := recover(); x != nil {
			p.Error = fmt.Sprint(x)
		}
	}()
	d := j.Task
	m, _ := d.Input.(M)
	switch d.Kind {
	case "echo":
		p.Result = d.Input
	case "sum":
		var sum float64
		for _, v := range d.Input.([]any) {
			sum += v.(float64)
		}
		p.Result = sum
	case "merge":
		p.Result = j.Parents
	case "sleep", "flaky":
		select {
		case <-ctx.Done():
			p.Error = "Cancelled or deadline exceeded"
			return
		case <-time.After(time.Duration(min(max(0, num(m["ms"])), 86400000)) * time.Millisecond):
		}
		if d.Kind == "flaky" && j.Attempt <= max(1, num(m["failures"])) {
			p.Error = "Injected transient failure"
			return
		}
		p.Result = m["value"]
	case "stats":
		xs := d.Input.([]any)
		var sum float64
		for _, v := range xs {
			sum += v.(float64)
		}
		p.Result = M{"count": len(xs), "sum": sum, "mean": sum / float64(max(1, len(xs)))}
	case "fail":
		p.Error = "Injected permanent failure"
	default:
		p.Error = "Unknown handler"
	}
	return
}

type activeJob struct {
	report Report
	cancel context.CancelFunc
}
type response struct {
	Jobs     []Job    `json:"jobs"`
	Accepted []string `json:"accepted"`
}

func runWorker(ctx context.Context, addr, key, id, pool string, slots int) {
	conn, e := grpc.NewClient(addr, grpc.WithStatsHandler(otelgrpc.NewClientHandler()), grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(32<<20)))
	must(e)
	defer conn.Close()
	c := rpc.NewWorkerClient(conn)
	w := Agent{ID: id, Pool: pool, Kinds: []string{"echo", "sum", "stats", "merge", "sleep", "flaky", "fail"}, Slots: slots, CPU: -1, Memory: -1}
	log.Printf("worker %s listening for %s tasks · %d slots", id, pool, slots)
	active := map[string]activeJob{}
	finished := make(chan Report, slots*2)
	var prevTotal, prevIdle int64
	update := func() {
		if runtime.GOOS != "linux" {
			return
		}
		b, _ := os.ReadFile("/proc/stat")
		var u, n, s, i, io, irq, soft, steal int64
		fmt.Sscanf(string(b), "cpu %d %d %d %d %d %d %d %d", &u, &n, &s, &i, &io, &irq, &soft, &steal)
		total := u + n + s + i + io + irq + soft + steal
		if total > prevTotal {
			w.CPU = int(100 - 100*(i+io-prevIdle)/(total-prevTotal))
		}
		prevTotal = total
		prevIdle = i + io
		b, _ = os.ReadFile("/proc/meminfo")
		var mem, free, avail int64
		fmt.Sscanf(string(b), "MemTotal: %d kB\nMemFree: %d kB\nMemAvailable: %d kB", &mem, &free, &avail)
		if mem > 0 {
			w.Memory = int(100 - 100*avail/mem)
		}
	}
	send := func(op string, batch []Report) (response, bool) {
		reqctx, stop := context.WithTimeout(metadata.AppendToOutgoingContext(context.Background(), "authorization", "Bearer "+key), 3*time.Second)
		defer stop()
		w.Used = len(active)
		req := &rpc.Envelope{Json: []byte(js(Packet{w, batch}))}
		var res *rpc.Envelope
		var err error
		switch op {
		case "poll":
			res, err = c.Poll(reqctx, req)
		case "heartbeat":
			res, err = c.Heartbeat(reqctx, req)
		case "finish":
			res, err = c.Finish(reqctx, req)
		}
		var out response
		if err != nil {
			log.Printf("%s: %v", op, err)
			time.Sleep(500 * time.Millisecond)
			return out, false
		}
		unpack(string(res.Json), &out)
		return out, true
	}
	last := int64(0)
	next := int64(0)
	pending := []Report{}
	for {
		draining := ctx.Err() != nil
		if draining && len(active) == 0 {
			return
		}
		if now()-last >= 1200 {
			update()
			batch := []Report{}
			for _, task := range active {
				batch = append(batch, task.report)
			}
			if r, ok := send("heartbeat", batch); ok {
				accepted := map[string]bool{}
				for _, k := range r.Accepted {
					accepted[k] = true
				}
				for k, task := range active {
					if !accepted[k] {
						task.cancel()
						delete(active, k)
					}
				}
			}
			last = now()
		}
		if len(pending) > 0 {
			if _, ok := send("finish", pending); ok {
				for _, p := range pending {
					if j, yes := active[p.Fence]; yes {
						j.cancel()
						delete(active, p.Fence)
					}
				}
				pending = nil
				next = 0
			}
		}
		if !draining && len(active) < slots && now() >= next {
			r, ok := send("poll", nil)
			next = now() + 180
			if ok {
				for _, j := range r.Jobs {
					taskctx, cancel := context.WithTimeout(context.Background(), time.Duration(j.Task.Timeout)*time.Second)
					active[j.Fence] = activeJob{Report{Run: j.Run, ID: j.Task.ID, Fence: j.Fence}, cancel}
					go func() { finished <- perform(taskctx, j) }()
				}
			}
		}
		select {
		case p := <-finished:
			pending = append(pending, p)
			time.Sleep(time.Millisecond)
			for len(finished) > 0 {
				pending = append(pending, <-finished)
			}
		case <-time.After(30 * time.Millisecond):
		}
	}
}
