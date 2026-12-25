# Architecture and design trade-offs

~~~mermaid
flowchart TD
  UI[React console] <-->|REST and WebSocket| API[Go API]
  SDK[Python client and CLI] --> API
  API --> DB[(PostgreSQL or SQLite)]
  PY[Python processes] <-->|HTTP claims and reports| API
  GO[Go workers] <-->|gRPC claims and reports| API
  DB --> OUT[Transactional event outbox]
  OUT --> JS[NATS JetStream]
  JS --> CON[Archive consumer]
  CON --> OBJ[MinIO]
  CON --> LOG[Loki]
  API --> PROM[Prometheus]
  API --> OTLP[Jaeger]
  PROM --> G[Grafana]
  LOG --> G
  OTLP --> G
~~~

## Why the queue lives in SQL

A single transaction stores run definitions, task transitions and events. This avoids a gap between accepting a job and publishing a broker message. The broker carries an optional stream of resulting events. An unavailable JetStream after startup delays event delivery while scheduling continues. The relay publishes stable event IDs and marks rows delivered after acknowledgment. Expect at-least-once delivery to subscribers. The archive uses stable object names. Loki can contain repeated entries after a retry.

The PostgreSQL path serializes mutations on a workspace row. Different tenants can proceed concurrently. Within one workspace, batch claims and completions amortize transaction overhead. This trades single-tenant throughput for a tractable ownership model. SQLite uses one connection and is intended for local development. The control plane is one Go executable, split by process role. There is no requirement to operate a fleet of independent microservices.

## Scheduler

1. Validate task identifiers, parents, conditions, numeric ranges and input sizes. A depth-first traversal rejects cycles and produces a parent-before-child order in O(V + E).
2. Create a run snapshot and materialize root tasks as queued, others as blocked. A workspace-specific idempotency key binds the workflow and version. A conflicting reuse returns HTTP 409.
3. A worker advertises its pool, local handlers, slots and optional host CPU and memory readings. A pull is limited to compatible, due tasks and 32 claims per batch. The service tracks capacity using both reported use and unexpired ownership. Drained workers finish existing work.
4. Each claim commits a fresh random ownership token, attempt number and lease. The token is checked on each heartbeat, checkpoint and completion. A stale token cannot overwrite a newer result in SQL. It is an ownership nonce, not an ordered fencing number understood by external resources.
5. Every scheduler replica may attempt maintenance. A workspace row lock and a conditional tick elect one maintenance writer per period. The periodic scheduler locks the same tenant, creates the scheduled run and moves its due time in one transaction. Missed periods coalesce. It provides interval scheduling without a persistent leader.
6. The first retry waits 500 ms. Subsequent waits double to a maximum of 64 seconds. When the budget is exhausted the task is marked failed. Dependents of failed or skipped tasks skip, independent branches finish. A failed run can be manually retried, keeping completed ancestors intact. Manual retry resets attempt counters and preserves the prior history in events.
7. The console subscribes to live snapshots. A change triggers a refresh in roughly half a second. Periodic refreshes also detect changes made by another instance. For a large fleet, switch to per-tenant invalidation and paginated deltas before increasing dashboard fan-out.

## Dispatch policies

| Policy | Selection rule |
|---|---|
| resource | Prefer a lower score from 60% slot utilization, 25% host CPU and 15% host RAM. Missing host metrics contribute zero. |
| least-loaded | Prefer fewer occupied slots. |
| round-robin | Prefer fewer historical dispatches. This approximates rotation in a pull model. |
| weighted | Prefer fewer historical dispatches per configured slot. |
| priority | Highest priority first, then earliest due time. |
| fair | Interleave eligible tasks from different runs using a SQL window function. |

Except in fair mode the queue is sorted by priority, then due time. Worker preferences apply for 350 ms after a task becomes eligible. After that any compatible free worker can claim it. Busy workers do not own additional private queues. A worker cannot take a live lease. GPU routing is by an explicitly configured pool and handler. This is not automatic GPU discovery. Linux Go workers sample /proc. An unavailable metric appears as a dash.

## Failure boundaries

- The default lease lasts six seconds and is renewed about every 1.2 seconds by Go workers. The application also enforces a non-renewable attempt timeout. Expiration is checked during maintenance and at completion. Keep machine clocks synchronized.
- Execution is at least once within a finite retry budget. Use a unique downstream constraint on run ID and task ID for external effects. The SDK exposes this pair as ctx.idempotency_key. Checkpoints store application progress, not a running process image.
- Cancellation invalidates leases. A handler may continue briefly until it detects lost ownership. External writes already committed are not reversed. The Python SDK stops pulling for 20 seconds after five consecutive handler failures and then probes with another task. This circuit breaker is local to that Python worker.
- Redis backs an optional per-key limit. With Redis configured and unavailable, rate-limited API requests fail closed. Without Redis each process uses its own clock-based counter.
- Retained event and task history grows with use. Add an application-specific archival and retention policy before sustained high-volume use. The sample stack has no automated database backup service or disaster recovery guarantee.

## Code map

| File | Responsibility |
|---|---|
| main.go | Process startup, demo and CLI |
| graph.go | Validation, versions, flow execution and transitions |
| scheduler.go | Worker registration, claiming, reports and lease recovery |
| db.go, schema.sql | Transactions, storage, outbox and database setup |
| api.go, identity.go | REST, WebSockets, keys and optional SSO |
| worker.go, rpc/ | gRPC transport, built-in handlers and concurrency |
| telemetry.go | Tracing, rate limiting and request histogram |
| web/src | React dashboard, editor and charts |
| sdk/forgeflow | Python SDK, handler process and checkpoint protocol |
| deploy/ | Optional archive, monitoring and Kubernetes examples |
