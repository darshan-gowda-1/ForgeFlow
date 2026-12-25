# ForgeFlow

A self-hosted workflow scheduler with a Go control plane, durable SQL state, gRPC workers, Python handlers and a React console. Deploy a graph, disconnect a worker and observe which task the scheduler recovers.

## Start locally

**Windows x64 with the prebuilt package** — Extract the entire Windows ZIP into a writable folder. Open `Start-ForgeFlow.cmd`. Keep the console open and open the private localhost URL it prints. If you visit http://127.0.0.1:8080 directly, paste the contents of the local `.forge-key` file. This is a locally built unsigned executable. The source package provides a reproducible build path if your computer restricts unsigned programs.

**From source** — Install Go 1.25.5 or newer. The compiled console is bundled, so the following commands work without Node. The first build downloads Go modules.

~~~powershell
go build -o forgeflow.exe .
.\forgeflow.exe demo
~~~

On Linux or macOS use the following commands.

~~~sh
go build -o forgeflow .
./forgeflow demo
~~~

Run from an empty writable data directory or the extracted project root. Use Ctrl+C to stop. The first demo creates a private key and a SQLite database in the current directory. Keep the key private and keep the database and its WAL files together. Reopening from the same folder preserves your workflows and run history. Use a new directory for a fresh demonstration. Clear any shared deployment environment variables before starting a standalone demo.

The default mode starts three concurrent Go workers in the same process, each with eight slots. The benchmark and Compose deployments use separate processes. Only the first launch in a workspace without published workflows seeds three example workflows and executes them. The graph, chart, metrics and event log are generated from actual tasks.

### Try it in five minutes

1. Open **Workflows**, edit **sales-insights**, click **profile**, and change the JSON array of numbers. Click **Test run** and select **publish** to see the merged result. Click **Publish** in the editor to save a version.
2. Run **recovery-lab**. Its first two calls fail intentionally. Inspect the event log and retry delays. It succeeds on attempt three.
3. Run **parallel-batch**, click **Pause** while the two tasks run and then **Resume** to release the final task. Pause prevents new assignments and lets running tasks finish.
4. Open **Workers**, drain a worker and check that its current leases can finish. Resume it before the next test.
5. In **Access**, create an operator key and a separate worker key. Sign in with a viewer key in another browser session to inspect read-only access. Save newly issued keys when shown. They cannot be retrieved later.
6. To observe a permanent failure, create a workflow with one `fail` handler and one retry. Open **Failures**, inspect its history, then change the definition to `echo` and submit a new run. Retrying the old run preserves its original definition.

## Run a distributed stack

Install Docker with Compose v2 and Python 3.10+. Run from this directory.

~~~sh
python deploy/setup.py --ops
docker compose --profile ops up --build -d --scale worker=3
docker compose ps
~~~

For a smaller setup omit `--ops` and `--profile ops` on first setup. Generated credentials are stored in `.env`. The API uses PostgreSQL, Redis for rate limits and NATS JetStream for event delivery. Workers have a separate managed key. This deployment starts empty. Sign in using FORGE_KEY from .env. To import the included pipeline, paste examples/pipeline.yaml into **New workflow → YAML** and publish it, or use the CLI with the same key.

| Service | Address | Access |
|---|---|---|
| Console and API | http://127.0.0.1:8080 | FORGE_KEY |
| Prometheus | http://127.0.0.1:9090 | Local ops profile |
| Grafana | http://127.0.0.1:3000 | admin and GRAFANA_PASSWORD |
| Jaeger | http://127.0.0.1:16686 | Local ops profile |
| MinIO console | http://127.0.0.1:9001 | forgeflow and MINIO_PASSWORD |

Use `docker compose --profile ops down` to stop the stack while preserving named volumes. Do not publish internal service ports. The ops profile includes an event consumer for MinIO and Loki. Under Grafana Explore, select Loki and use the query `{service="forgeflow"}`. The provisioned dashboard includes task counts, error rates, request throughput and HTTP p95. The OTLP exporter is enabled by deploy/setup.py --ops. If you enable ops later, add OTEL_EXPORTER_OTLP_ENDPOINT=http://jaeger:4317 to the existing private environment file.

## CLI

In local demo mode, commands in the same directory automatically use the key file. On Windows replace ./forgeflow with .\forgeflow.exe. For a remote console set FORGE_URL and FORGE_KEY in the process environment. Do not commit credentials.

~~~sh
./forgeflow deploy examples/pipeline.yaml
./forgeflow flows
./forgeflow run data-quality
./forgeflow runs
./forgeflow workers
./forgeflow logs
./forgeflow submit examples/recovery.yaml
~~~

Use `inspect RUN_ID`, `logs RUN_ID`, `pause RUN_ID`, `resume RUN_ID`, `cancel RUN_ID` or `retry RUN_ID`. The logs command returns a snapshot. The browser streams updates. Use FORGE_IDEMPOTENCY for a stable submission key on retries. Clear it before a different request.

## Python SDK and handler execution

The SDK uses the Python standard library. The following example requires Python 3.10+ and a running demo.

~~~powershell
python -m pip install ./sdk
$env:FORGE_KEY = (Get-Content .forge-key -Raw).Trim()
python examples/python_worker.py
~~~

Open a second PowerShell window in the same folder.

~~~powershell
$env:FORGE_KEY = (Get-Content .forge-key -Raw).Trim()
python examples/python_worker.py submit
~~~

On Linux or macOS export the key with `export FORGE_KEY="$(cat .forge-key)"` in both terminals. The example returns 100 and 6. The second result uses a checkpoint saved before a simulated interruption. For a shared deployment use separate operator and worker keys instead of the demo key. See examples/python_worker.py for decorator syntax. Only preinstalled top-level handlers can run. Keep worker startup under the Python main guard because the SDK starts a child process per invocation.

## VestiAI

[Integration guide](docs/VESTIAI.md) explains the standalone adapter, credentials, request IDs, checkpoints and the local contract fixture. No changes to your VestiAI repository or uploads of real photos are required to run the included tests.

## Development

To rebuild the UI, install Node 24, run `npm ci` and `npm run build` inside web, then rebuild Go from the root. Go embeds web/dist at compile time. The React app uses TypeScript, Vite, React Flow, locally bundled Inter and IBM Plex Mono. Generated protobuf bindings are included.

~~~sh
go test ./...
go test -race ./...
go vet ./...
python tests/integration.py ./forgeflow
python tests/benchmark.py --binary ./forgeflow
~~~

The integration and load scripts create disposable local databases by default. Unset DATABASE_URL, NATS_URL, REDIS_URL, OIDC_* and FORGE_WORKER_KEY before running them. A PostgreSQL test requires a fresh disposable database and FF_DISPOSABLE=yes. Never point these scripts at persistent user data. The browser test modifies a fresh demo on port 8080. Install Playwright and Chromium with `python -m pip install playwright` and `python -m playwright install chromium`, launch a fresh demo, then run `python tests/browser.py` from its data directory. CI exercises both SQL paths.

## Engineering notes

- [Architecture, scheduling and limits](docs/ARCHITECTURE.md)
- [API and workflow reference](docs/API.md)
- [Reproducible benchmarks and verification](docs/VERIFICATION.md)
- [Deployment and operational safeguards](docs/DEPLOYMENT.md)
- [Project walkthrough and interview prompts](docs/DEMO.md)

This is a portfolio implementation designed for trusted environments. Review the deployment notes before putting workloads or credentials on a network.
