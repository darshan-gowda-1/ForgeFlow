# Deployment handbook

## Process settings

| Name | Purpose |
|---|---|
| FORGE_KEY | API bootstrap key for serve, scoped credential for a worker or CLI. Minimum length 16. |
| FORGE_WORKER_KEY | Optional dedicated fleet token installed on the API. Pass this value as FORGE_KEY on worker processes. |
| DATABASE_URL | PostgreSQL DSN on the API. Without it the process opens local SQLite. |
| FORGE_HTTP | HTTP listener, default 127.0.0.1:8080 |
| FORGE_GRPC | gRPC listener for the API, dial address for a Go worker, default 127.0.0.1:9091 |
| FORGE_SLOTS | Go worker concurrency, 1–128, default 8 |
| FORGE_ID | Unique worker name. If omitted the process generates one. |
| FORGE_POOL | Worker pool, default cpu |
| FORGE_URL | SDK and CLI HTTP base URL, default http://127.0.0.1:8080 |
| NATS_URL | Optional internal JetStream server |
| REDIS_URL | Optional Redis URL for shared rate limits |
| OTEL_EXPORTER_OTLP_ENDPOINT | Optional OTLP/gRPC endpoint for Jaeger or an OpenTelemetry collector |

The demo starts a private localhost API. For production planning, put the API behind an authenticated TLS gateway, enforce network policies, protect gRPC with a private encrypted network or mTLS proxy, restrict /metrics, and keep storage, Redis and NATS private. The sample stack uses plaintext traffic inside its own network. Treat all execution workers as trusted processes. The child process of a Python handler is a fault boundary, not a sandbox. Never register untrusted code or commit credentials, local databases, personal photos or signed links. Avoid command-line secrets that become shell history.

## Roles

- **Root** controls the default workspace, issues keys and creates new tenants. Use the bootstrap key for administration only.
- **Admin** manages its own workspace, keys, settings, worker drain state and workflows.
- **Operator** can submit, publish and control workflows. Operators cannot change keys or settings.
- **Viewer** reads workspace runs and results.
- **Worker** can claim compatible tasks and heartbeat or report valid leases in its own workspace.

Each workspace requires its own worker credentials. To bring a worker to a new tenant, create a worker key from that tenant and set FORGE_KEY on a worker process. Widening network access requires transport protection. Root and managed fleet keys come from environment variables on the server. Rotate them by coordinating server replicas and fleet credentials. Never let independent replicas use different bootstrap keys. Use issued, revocable keys for routine work. Signing out removes the tab's stored key. A reusable API key must be explicitly revoked in Access.

## Optional single sign-on

Configure an OpenID Connect confidential client using an HTTPS issuer and the callback path /auth/callback on your public HTTPS origin. Set OIDC_ISSUER, OIDC_CLIENT_ID, OIDC_CLIENT_SECRET and FORGE_PUBLIC_URL on the API only. Pass OIDC_USERS as a JSON mapping between provider subject IDs and already-created workspace roles.

~~~json
{"issuer-subject-123":{"org":"default","role":"operator","label":"analyst"}}
~~~

The login flow uses the authorization code grant with PKCE, state and nonce. The server verifies the provider ID token with the OIDC library and issues a local session limited to one hour or the provider token expiry, whichever occurs first. The console offers the SSO button when the issuer is configured. User mapping changes require restarting the service. End existing sessions separately if immediate revocation is necessary. Keep callback codes out of proxy and tracing logs. No external provider account was used during local testing.

## Kubernetes example

Build the Docker image as forgeflow:local and load it into a private test cluster, or replace both image references with your own registry digest. Use a dedicated namespace. Supply an existing PostgreSQL database and a Secret named forge-api-settings with DATABASE_URL, FORGE_KEY and FORGE_WORKER_KEY. Optional services are configured with the same environment variables. Put only the matching FORGE_WORKER_KEY into a second Secret called forge-worker-settings. Never put the admin key in that worker Secret.

~~~sh
kubectl apply -f deploy/kubernetes.yaml
kubectl rollout status deployment/forge-api
kubectl rollout status deployment/forge-worker
kubectl port-forward service/forge-api 8080:8080
~~~

The example has one API replica and three worker pods. Bootstrap the schema with one instance before adding replicas. It assumes an internal network and external persistence. There is no public ingress, storage provisioning or autoscaler. Drain long-running workers before eviction. The example gives pods 60 seconds to terminate, after which lease recovery can repeat work.

## Troubleshooting

| Symptom | Check |
|---|---|
| Login rejected | Verify the key belongs to the running database. Demo and Compose use separate credentials. |
| Job remains queued | Check pool, handler name, workspace, drain status, slots and due time. |
| Worker has no CPU value | Linux /proc counters are not available on all systems. |
| WebSocket disconnects | Forward HTTP upgrades and preserve the original Host through the reverse proxy. |
| Frequent lease expiration | Check CPU saturation, database transaction latency, worker overload and clock drift. Reduce slots or isolate the API from resource-heavy tasks. |
| Monitoring panels empty | Verify the ops profile, scrape targets and the export endpoint. Send a few requests and wait for two scrapes. |
| Postgres fails after changing .env | The initialized volume retains its original database password. Rotate in PostgreSQL and synchronize the connection string. |
| API starts with old UI | Rebuild web/dist, then rebuild the Go binary. |
