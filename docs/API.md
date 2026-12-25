# API reference

The HTTP base path is /api. Requests use JSON and an Authorization header with a Bearer token. A rejected request returns an error string in the error field. Use a new Idempotency-Key for each logical submission and repeat it only for retries of the same definition. The reserved timer prefix is internal.

| Method | Path | Request or result |
|---|---|---|
| GET | /overview | Current workspace snapshot, recent runs, task counts, workers and chart history |
| GET | /flows | Published workflow names and versions |
| GET | /flows/{name}?version=2 | Definition and next scheduled time. Omit version for latest. |
| POST | /flows | Workflow object. Publishing disables earlier intervals of the same name. |
| POST | /runs | Supply a flow object under flow, or a name and optional numeric version. Returns id and state. |
| GET | /runs | Latest 500 run summaries |
| GET | /runs/{id} | Definition, per-task output, attempts and up to 500 events |
| POST | /runs/{id}/{action} | pause, resume, cancel or retry with an empty JSON object |
| GET | /events | 300 latest events |
| POST | /workers/{id} | Boolean drain setting |
| POST | /keys | Label and role. Returns a one-time key value. |
| POST | /keys/{id} | Revoke an issued key |
| POST | /tenants | Root only. Supply label to create a workspace and its first admin key. |
| POST | /settings | Integer quota and a scheduling policy |
| POST | /worker/poll | Advertise capacity and claim tasks |
| POST | /worker/heartbeat | Renew valid attempts and optionally checkpoint |
| POST | /worker/finish | Submit a batch. The response lists accepted ownership tokens. |

The console opens /ws and sends the key as its first JSON string. /health and /metrics are outside /api. Keep those endpoints internal. gRPC defaults to 127.0.0.1:9091 with the same worker operations and authorization metadata. See rpc/worker.proto.

## Submit one task

~~~sh
curl -sS http://127.0.0.1:8080/api/runs \
  -H "Authorization: Bearer $FORGE_KEY" \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: cohort-01' \
  -d '{"flow":{"name":"totals","tasks":[{"id":"total","kind":"sum","input":[5,10,20],"retries":2}]}}'
~~~

## Workflow schema

Each definition requires a name and a tasks array. An optional every_seconds value of 10–31,536,000 enables a published interval. Zero disables it. Ad hoc runs never create a schedule.

| Task field | Meaning |
|---|---|
| id, kind | Unique task identifier and registered handler name |
| pool | Exact worker pool, default cpu |
| input | JSON value, up to 64 KiB serialized |
| depends_on | Up to 32 unique direct parents |
| when | Object containing task and equals. The parent must be a direct dependency. |
| priority | 0 through 100. Higher is earlier. |
| retries | 0 through 20 retries in addition to the first attempt |
| timeout | Seconds per attempt, default 60, maximum 86,400 |
| x, y | Optional saved graph coordinates |

Use 1–63 alphanumeric characters, underscores and hyphens in names, without a leading hyphen. A definition allows 1–500 tasks and up to 900,000 serialized bytes. Task output and checkpoint limits are 64 KiB each. Transport large files separately. Use object references as inputs and outputs. The UI shows the latest 100 runs and 200 workers. HTTP request limit is 10 MiB. The default active task quota is 20,000. The rate limit is 250 authenticated requests per key per second.

| Go handler | Input and result |
|---|---|
| echo | Returns any JSON input unchanged |
| sum | Returns the sum of a numeric array |
| stats | Returns count, mean and sum of a numeric array |
| merge | Returns a mapping from parent IDs to outputs |
| sleep | Object with ms and value. Returns value after the delay. |
| flaky | Same as sleep with failures set to the desired initial failures. Defaults to one. |
| fail | Always fails to exercise dead-letter handling |

Use a Python worker to register additional handlers. The application never evaluates arbitrary source code supplied in a workflow.
