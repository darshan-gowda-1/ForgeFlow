"""Destructive only to this test's own worker. Uses a fresh temporary workspace by default."""

import argparse, json, os, pathlib, secrets, subprocess, time, tempfile, urllib.request, platform, sys

ap = argparse.ArgumentParser()
ap.add_argument("--binary", required=True)
ap.add_argument("--tasks", type=int, default=10000)
ap.add_argument("--workers", type=int, default=4)
ap.add_argument("--slots", type=int, default=24)
args = ap.parse_args()
exe = str(pathlib.Path(args.binary).resolve())
base = "http://127.0.0.1:18081"
env = dict(
    os.environ,
    FORGE_HTTP="127.0.0.1:18081",
    FORGE_GRPC="127.0.0.1:19091",
    FORGE_ID="test",
    FORGE_KEY=secrets.token_hex(24),
    FORGE_SLOTS=str(args.slots),
)
if "DATABASE_URL" in env and os.getenv("FF_DISPOSABLE") != "yes":
    sys.exit("Use a disposable database only. Set FF_DISPOSABLE=yes to confirm.")


def call(path, obj=None):
    req = urllib.request.Request(
        base + "/api/" + path,
        None if obj is None else json.dumps(obj).encode(),
        headers={
            "Authorization": "Bearer " + env["FORGE_KEY"],
            "Content-Type": "application/json",
        },
    )
    with urllib.request.urlopen(req, timeout=90) as response:
        return json.load(response)


def wait(fn, timeout=90):
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        value = fn()
        if value:
            return value
        time.sleep(0.1)
    raise TimeoutError("Condition timed out")


with tempfile.TemporaryDirectory() as tmp:
    procs = []

    def launch(mode, name):
        p = subprocess.Popen(
            [exe, mode], cwd=tmp, env=dict(env, FORGE_ID=name), stdout=sys.stderr
        )
        procs.append(p)
        return p

    try:
        api = launch("serve", "api")

        def ready():
            try:
                return urllib.request.urlopen(base + "/health", timeout=1).read()
            except OSError:
                return None

        wait(ready)
        victim = launch("worker", "victim")
        rid = call(
            "runs",
            {
                "flow": {
                    "name": "crash-recovery",
                    "tasks": [
                        {
                            "id": "process",
                            "kind": "sleep",
                            "input": {"ms": 1500, "value": "recovered"},
                            "retries": 2,
                        }
                    ],
                }
            },
        )["id"]
        wait(lambda: call("runs/" + rid)["tasks"][0]["state"] == "running")
        victim.kill()
        victim.wait()
        t = time.monotonic()
        for i in range(args.workers):
            launch("worker", "fleet-" + str(i))
        wait(lambda: call("runs/" + rid)["state"] == "succeeded")
        recovery = round(time.monotonic() - t, 3)
        task = call("runs/" + rid)["tasks"][0]
        assert (
            task["attempt"] == 2
            and task["result"] == "recovered"
            and task["owner"] != "victim"
        )
        print("Recovered after hard kill", recovery, file=sys.stderr, flush=True)
        t = time.monotonic()
        ids = []
        submit = []
        for offset in range(0, args.tasks, 200):
            spec = {
                "name": "batch-" + str(offset),
                "tasks": [
                    {"id": "item_" + str(i), "kind": "echo", "input": i, "retries": 2}
                    for i in range(offset, min(offset + 200, args.tasks))
                ],
            }
            ts = time.monotonic()
            ids.append(call("runs", {"flow": spec})["id"])
            submit.append(time.monotonic() - ts)

        def done():
            states = {x["id"]: x["state"] for x in call("runs")}
            if any(states.get(k) == "failed" for k in ids):
                raise AssertionError("Failed benchmark run")
            return all(states.get(k) == "succeeded" for k in ids)

        wait(done, 600)
        elapsed = time.monotonic() - t
        results = [x for k in ids for x in call("runs/" + k)["tasks"]]
        assert len(results) == args.tasks and all(
            x["state"] == "succeeded" and x["result"] == int(x["id"][5:])
            for x in results
        )
        print(
            json.dumps(
                dict(
                    database="PostgreSQL" if "DATABASE_URL" in env else "SQLite",
                    os=platform.system(),
                    workers=args.workers,
                    slots=args.slots,
                    tasks=len(results),
                    runs=len(ids),
                    seconds=round(elapsed, 3),
                    tasks_per_second=round(len(results) / elapsed, 2),
                    batch_submit_p95_ms=round(
                        sorted(submit)[int(0.95 * len(submit))] * 1000, 2
                    ),
                    extra_attempts=sum(x["attempt"] - 1 for x in results),
                    crash_to_completion_seconds=recovery,
                    recovery_attempts=task["attempt"],
                ),
                indent=2,
            ),
            flush=True,
        )
    finally:
        for p in reversed(procs):
            if p.poll() is None:
                p.terminate()
        for p in procs:
            try:
                p.wait(5)
            except subprocess.TimeoutExpired:
                p.kill()
                p.wait()
