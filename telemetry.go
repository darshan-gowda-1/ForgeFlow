package main

import (
	"context"
	"fmt"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"io"
	"os"
	"sync/atomic"
	"time"
)

func traces(name string) func() {
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "" {
		return func() {}
	}
	ctx := context.Background()
	ex, err := otlptracegrpc.New(ctx)
	must(err)
	p := sdk.NewTracerProvider(sdk.WithBatcher(ex), sdk.WithResource(resource.NewSchemaless(attribute.String("service.name", "forgeflow-"+name))))
	otel.SetTracerProvider(p)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	return func() {
		ctx, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		p.Shutdown(ctx)
	}
}

type telemetry struct {
	redis  *redis.Client
	lat    [10]atomic.Int64
	micros atomic.Int64
}

func (m *telemetry) configure() {
	if url := os.Getenv("REDIS_URL"); url != "" {
		opt, e := redis.ParseURL(url)
		must(e)
		m.redis = redis.NewClient(opt)
		must(m.redis.Ping(context.Background()).Err())
	}
}
func (m *telemetry) limited(key string) bool {
	ctx, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	k := fmt.Sprintf("ff:rate:%s:%d", key, now()/1000)
	pipe := m.redis.TxPipeline()
	v := pipe.Incr(ctx, k)
	pipe.Expire(ctx, k, 3*time.Second)
	_, e := pipe.Exec(ctx)
	check(e == nil, 503, "Rate limiter unavailable")
	return v.Val() > 250
}

var bounds = []int64{1000, 5000, 10000, 25000, 50000, 100000, 250000, 500000, 1000000}

func (m *telemetry) observe(start time.Time) {
	v := time.Since(start).Microseconds()
	m.micros.Add(v)
	for i, b := range bounds {
		if v <= b {
			m.lat[i].Add(1)
		}
	}
	m.lat[9].Add(1)
}
func (m *telemetry) write(w io.Writer) {
	fmt.Fprintln(w, "# TYPE forgeflow_http_seconds histogram")
	for i, b := range bounds {
		fmt.Fprintf(w, "forgeflow_http_seconds_bucket{le=\"%g\"} %d\n", float64(b)/1e6, m.lat[i].Load())
	}
	fmt.Fprintf(w, "forgeflow_http_seconds_bucket{le=\"+Inf\"} %d\nforgeflow_http_seconds_sum %g\nforgeflow_http_seconds_count %d\n", m.lat[9].Load(), float64(m.micros.Load())/1e6, m.lat[9].Load())
}
