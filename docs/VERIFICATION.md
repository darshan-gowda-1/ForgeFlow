# Verification and benchmark notes

Tests ran on a shared Linux x86-64 sandbox. The Go compiler was 1.25.5. The console was built with Node 24, TypeScript and Vite, then served by the Go API. Automated browser checks used Chromium. The databases were PostgreSQL 17.5 and embedded SQLite. NATS JetStream and Redis were launched as native local processes.

## What was checked

| Check | Observation |
|---|---|
| Go tests | 14 top-level tests and 200 generated graph subtests passed. The graph checks cover 100 shuffled DAGs and cycles of lengths 1 to 100. |
| Go race detector and vet | Both passed. A passing test does not rule out all races. |
| Statement coverage | 87.0% in the main Go package across instrumented tests, local integration and browser exercises. This excludes generated RPC bindings, Python, external libraries and TypeScript. |
| API and SDK | Verified same-key concurrent submissions converged on one run, conflicting keys were rejected, and a second tenant could not read that run. |
| Scheduling | Verified priority, worker pool filtering, timer ownership, retries, skipped branches, stale reports, cancellation and quota checks. |
| Persistence | Restarted the server while a job was paused. The same run resumed and cancelled. A Python worker handled more submissions after restart. |
| Integrations | A local VestiAI contract fixture accepted a POST and two polls. Redis-backed limiting ran during PostgreSQL integration and JetStream received over 60 events. |
| Browser | Checked live overview, workflow editing, publishing, executing, worker drain/resume and mobile layout. |
| Packaging | Built an unsigned Windows amd64 binary on Linux. It has not been executed on Windows. |

## Measurement protocol

Run the following from an extracted source directory after building the executable. For PostgreSQL create an empty, disposable database first. The script changes the bootstrap key of the database it starts against. Never use a live database.

~~~sh
python tests/benchmark.py --binary ./forgeflow --workers 4 --slots 24 --tasks 10000
~~~

For a disposable PostgreSQL test set DATABASE_URL and FF_DISPOSABLE=yes. For JetStream also set NATS_URL. The script binds its API and gRPC listener on loopback ports 18081 and 19091. It performs two separate experiments.

1. A worker claims a 1.5-second task. The harness checks its running state and kills the OS process. It starts four replacement workers, waits for successful recovery and verifies a new owner, a correct result and exactly two attempts. The reported time includes lease expiry, backoff, dispatch, execution and polling.
2. The harness submits 50 workflows of 200 independent echo tasks. Each task returns an integer. Four native Go processes each provide 24 slots. Elapsed time runs from the first submission through detection of the final successful run. Verification then fetches all outputs and compares each with the integer in its task ID. The latency column is the 95th percentile of the 50 batch submission times, measured at the HTTP client. It is not a single-task latency measurement.

All measurements use local loopback networking. A GPU, multiple physical hosts and realistic external compute costs were outside the experiment. The workloads ran at different times on shared hardware. Treat these as measurements of these particular runs, not service-level guarantees or controlled estimates of the speedup.

## Recorded results

| Build and host conditions | Elapsed | Tasks per second | Batch submit p95 | Extra attempts | Crash to completion |
|---|---:|---:|---:|---:|---:|
| Early baseline | 131.883 s | 75.82 | 2079.21 ms | 0 | 8.881 s |
| Batched SQL development build | 58.354 s | 171.37 | 558.02 ms | 0 | 8.75 s |
| Release code during concurrent compilation | 216.347 s | 46.22 | 1478.04 ms | 216 | 9.289 s |
| Release verification | 76.145 s | 131.33 | 1531.59 ms | 0 | 8.768 s |

Every run returned all 10,000 expected outputs. Under contention the service logged RPC deadlines, and 216 extra attempts were needed. A correct final result does not prove that an external side effect ran only once. The release verification completed without extra attempts in the batch workload. The earlier target of 1,000 tasks per second was not met. A million-task soak, 24-hour endurance run, 50-worker test and cross-host deployment were not measured.

## Rebuild the coverage report

Use an absolute coverage directory. The commands below capture Go test and integration coverage. Run browser automation and the disposable PostgreSQL integration with the same instrumented binary and coverage directory for the broader report. Stop the process gracefully to flush each profile.

~~~sh
mkdir -p coverage
export GOCOVERDIR="$PWD/coverage"
go build -cover -coverpkg=. -o forgeflow .
go test -coverpkg=. -cover . -args -test.gocoverdir="$GOCOVERDIR"
python tests/integration.py ./forgeflow
go tool covdata percent -i="$GOCOVERDIR"
~~~

## Remaining validation

Docker and Kubernetes were unavailable in the build environment. Compose, CI, Kubernetes manifests, the optional archive consumer, Grafana, Loki, MinIO, Jaeger and external OIDC were not exercised as a deployed stack. The live VestiAI GPU path needs a running service, real image IDs and authorization. The included CI workflow, deployment files and k6 script are provided for reproducibility. They do not establish cloud availability, production security or performance on other machines.
