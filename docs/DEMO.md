# Interview walkthrough

## Three-minute live demonstration

**First minute** — Open sales-insights in the editor. Explain why the validation branch and the numeric profile can run concurrently. Change one number, publish the version and submit it. Inspect the output of publish. Show the YAML representation and the old version still in the list.

**Second minute** — Start recovery-lab and watch the event log record retry attempts. Explain why a downstream payment or email needs a unique idempotency key even when only one completion is accepted. Show a worker being drained and resumed.

**Third minute** — Present the results in VERIFICATION.md. Show tests/benchmark.py killing a separate worker process after its lease is active. Explain why CPU contention, task cost and database round trips change throughput. Show the two SQL paths in scheduler.go and discuss the trade-off between consistency and per-tenant concurrency.

## Questions to prepare for

1. What if a worker completes an external write and dies before reporting? The job may run again. Use the task-level idempotency key at the destination, ideally in the same transaction as the external effect.
2. What if a scheduler dies during a claim? A rolled-back claim leaves the task available. A committed claim expires unless its owner successfully renews it.
3. Why does the queue use SQL? A single transaction can record the run, task states and outbox events. The cost is database load and lock contention.
4. How does a task get skipped? A failed or skipped ancestor or a nonmatching direct-parent condition makes its dependent branch ineligible.
5. What would you improve next? Measure per-workspace lock wait, partition large histories, move to incremental WebSocket deltas and benchmark across physically separate hosts.

## Résumé guidance

Only use metrics you can reproduce and explain. If you extend this code, describe your actual contribution and the tests you personally ran. A suitable bullet after reproducing the experiment is “Benchmarked a Go and PostgreSQL workflow scheduler across four local workers on 10,000 tasks, tested lease recovery by terminating a worker mid-execution, and verified every returned result.” Add the measured throughput, hardware and failure-recovery time from your own test.
