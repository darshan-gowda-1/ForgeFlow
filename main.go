package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/darshan-gowda-1/forgeflow/rpc"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"google.golang.org/grpc"
	"gopkg.in/yaml.v3"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func env(k, d string) string {
	if s := os.Getenv(k); s != "" {
		return s
	}
	return d
}
func main() {
	log.SetFlags(log.Ltime)
	mode := "demo"
	if len(os.Args) > 1 {
		mode = os.Args[1]
	}
	key := os.Getenv("FORGE_KEY")
	addr := env("FORGE_GRPC", "127.0.0.1:9091")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if mode == "demo" && key == "" {
		b, err := os.ReadFile(".forge-key")
		if os.IsNotExist(err) {
			key = "ff_" + uid() + uid()
			must(os.WriteFile(".forge-key", []byte(key), 0600))
		} else {
			must(err)
			key = strings.TrimSpace(string(b))
		}
	}
	if key == "" {
		b, _ := os.ReadFile(".forge-key")
		key = strings.TrimSpace(string(b))
	}
	if mode == "help" || mode == "--help" {
		usage()
		return
	}
	if len(key) < 16 {
		log.Fatal("Set FORGE_KEY to a private token of at least 16 characters. Run demo for local setup.")
	}
	defer traces(mode)()
	if mode == "worker" {
		slots, e := strconv.Atoi(env("FORGE_SLOTS", "8"))
		must(e)
		if slots < 1 || slots > 128 {
			log.Fatal("FORGE_SLOTS: 1..128")
		}
		runWorker(ctx, addr, key, env("FORGE_ID", "node-"+uid()[:6]), env("FORGE_POOL", "cpu"), slots)
		return
	}
	if mode != "serve" && mode != "demo" {
		cli(key, os.Args[1:])
		return
	}
	url := env("DATABASE_URL", "file:forgeflow.db?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	a := openDB(url, key)
	if a.bus != nil {
		go a.relay()
	}
	go a.loop()
	ln, e := net.Listen("tcp", addr)
	must(e)
	g := grpc.NewServer(grpc.StatsHandler(otelgrpc.NewServerHandler()), grpc.MaxRecvMsgSize(12<<20), grpc.MaxSendMsgSize(32<<20))
	rpc.RegisterWorkerServer(g, &rpcServer{a: a})
	go g.Serve(ln)
	h := &http.Server{Addr: env("FORGE_HTTP", "127.0.0.1:8080"), Handler: otelhttp.NewHandler(a.handler(), "forgeflow.http"), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second}
	if mode == "demo" {
		for _, name := range []string{"atlas-01", "atlas-02", "orion-01"} {
			go runWorker(ctx, addr, key, name, "cpu", 8)
		}
		seed(a, key)
		fmt.Printf("\n  ForgeFlow local console\n  http://%s/#key=%s\n\n  Private sign-in link. Do not share. Ctrl+C to stop.\n\n", h.Addr, key)
	} else {
		log.Println("API listening on", h.Addr)
	}
	go func() {
		if e := h.ListenAndServe(); e != http.ErrServerClosed {
			log.Fatal(e)
		}
	}()
	<-ctx.Done()
	g.GracefulStop()
	timeout, end := context.WithTimeout(context.Background(), 5*time.Second)
	defer end()
	h.Shutdown(timeout)
}
func seed(a *Engine, key string) {
	a.tx(func(t *Tx) {
		t.auth(key)
		if t.one("SELECT name FROM flows WHERE org=? LIMIT 1", t.org) != nil {
			return
		}
		for _, f := range []Flow{
			{Name: "sales-insights", Tasks: []Task{
				{ID: "ingest", Kind: "sleep", Input: M{"ms": 1300, "value": "orders.csv"}, Retries: 2},
				{ID: "profile", Kind: "stats", Input: []int{340, 790, 510, 975}, Depends: []string{"ingest"}, Retries: 2},
				{ID: "validate", Kind: "sleep", Input: M{"ms": 1800, "value": true}, Depends: []string{"ingest"}, Retries: 2},
				{ID: "publish", Kind: "merge", Depends: []string{"profile", "validate"}, Retries: 2}}},
			{Name: "recovery-lab", Tasks: []Task{{ID: "download", Kind: "flaky", Retries: 3, Input: M{"ms": 1200, "failures": 2}}, {ID: "complete", Kind: "echo", Depends: []string{"download"}, Input: "recovered"}}},
			{Name: "parallel-batch", Tasks: []Task{{ID: "east", Kind: "sleep", Input: M{"ms": 6000}, Retries: 2}, {ID: "west", Kind: "sleep", Input: M{"ms": 4000}, Retries: 2}, {ID: "collect", Kind: "merge", Depends: []string{"east", "west"}}}},
		} {
			t.deploy(f)
			t.start(f, 1, "")
		}
	})
}
func usage() {
	fmt.Println(`forgeflow demo | serve | worker
forgeflow deploy workflow.yaml | run NAME | submit workflow.yaml
forgeflow flows | runs | workers | logs [RUN_ID] | inspect RUN_ID
forgeflow pause|resume|cancel|retry RUN_ID
Set FORGE_URL and FORGE_KEY for remote HTTP calls. See README for worker settings.`)
}
func cli(key string, args []string) {
	cmd := args[0]
	path := ""
	var payload any
	arg := func() string {
		if len(args) < 2 {
			usage()
			os.Exit(2)
		}
		return args[1]
	}
	switch cmd {
	case "deploy", "submit":
		b, e := os.ReadFile(arg())
		must(e)
		var doc any
		must(yaml.Unmarshal(b, &doc))
		path = "flows"
		payload = doc
		if cmd == "submit" {
			path = "runs"
			payload = M{"flow": doc}
		}
	case "run":
		path = "runs"
		payload = M{"name": arg()}
	case "inspect":
		path = "runs/" + arg()
	case "pause", "resume", "cancel", "retry":
		path = "runs/" + arg() + "/" + cmd
		payload = M{}
	case "logs":
		path = "events"
		if len(args) > 1 {
			path = "runs/" + arg()
		}
	case "workers":
		path = "overview"
	case "flows", "runs":
		path = cmd
	default:
		usage()
		os.Exit(2)
	}
	method := "GET"
	if payload != nil {
		method = "POST"
	}
	req, e := http.NewRequest(method, env("FORGE_URL", "http://127.0.0.1:8080")+"/api/"+path, strings.NewReader(js(payload)))
	must(e)
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	if s := os.Getenv("FORGE_IDEMPOTENCY"); s != "" {
		req.Header.Set("Idempotency-Key", s)
	}
	c := http.Client{Timeout: 30 * time.Second}
	res, e := c.Do(req)
	must(e)
	defer res.Body.Close()
	b, e := io.ReadAll(res.Body)
	must(e)
	if res.StatusCode >= 400 {
		log.Fatal(string(b))
	}
	if cmd == "workers" || cmd == "logs" && len(args) > 1 {
		var item M
		unpack(string(b), &item)
		k := "workers"
		if cmd == "logs" {
			k = "events"
		}
		b = []byte(js(item[k]))
	}
	var buf bytes.Buffer
	must(json.Indent(&buf, b, "", "  "))
	fmt.Println(buf.String())
}
