"""ForgeFlow Python SDK. Only handlers registered on the worker are executable."""

from __future__ import annotations
import json
import multiprocessing as mp
import os
import secrets
import time
import urllib.error
import urllib.request
from dataclasses import dataclass


class ForgeError(RuntimeError):
    pass


@dataclass
class Run:
    app: ForgeFlow
    id: str

    def inspect(self):
        return self.app.request("runs/" + self.id)

    def status(self):
        return self.inspect()["state"]

    def control(self, action):
        return self.app.request(f"runs/{self.id}/{action}", {})

    def result(self, timeout=120):
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            run = self.inspect()
            if run["state"] == "succeeded":
                results = {x["id"]: x["result"] for x in run["tasks"]}
                return next(iter(results.values())) if len(results) == 1 else results
            if run["state"] in ("failed", "cancelled"):
                raise ForgeError(
                    [t["error"] for t in run["tasks"] if t["error"]] or run["state"]
                )
            time.sleep(0.25)
        raise TimeoutError(self.id)


class Context:
    def __init__(self, app, agent, job):
        self.app, self.agent, self.job = app, agent, job
        self.parents = job["parents"]
        self.previous = job["checkpoint"]
        self.attempt = job["attempt"]
        self.idempotency_key = job["run"] + "/" + job["task"]["id"]
        self.report = {
            "id": job["task"]["id"],
            "run": job["run"],
            "fence": job["fence"],
        }

    def checkpoint(self, value, log=""):
        if len(json.dumps(value).encode()) > 65536:
            raise ValueError("Checkpoint exceeds 64 KiB")
        r = self.app.request(
            "worker/heartbeat",
            {
                "agent": self.agent,
                "reports": [dict(self.report, checkpoint=value, log=log)],
            },
        )
        if self.report["fence"] not in r["accepted"]:
            raise ForgeError("Lost lease")


def _execute(pipe, fn, ctx, with_context):
    try:
        args = [ctx.job["task"].get("input")]
        if with_context:
            args.append(ctx)
        result = fn(*args)
        if len(json.dumps(result, allow_nan=False).encode()) > 65536:
            raise ValueError("Result exceeds 64 KiB")
        pipe.send({"result": result})
    except Exception as exc:
        pipe.send({"error": f"{type(exc).__name__}: {exc}"[:1200]})
    finally:
        pipe.close()


class ForgeFlow:
    def __init__(self, api_key=None, url=None):
        self.url = (url or os.getenv("FORGE_URL", "http://127.0.0.1:8080")).rstrip("/")
        self.key = api_key or os.environ["FORGE_KEY"]
        self.handlers = {}

    def request(self, path, body=None, idem=None):
        headers = {
            "Authorization": "Bearer " + self.key,
            "Content-Type": "application/json",
        }
        if idem:
            headers["Idempotency-Key"] = idem
        req = urllib.request.Request(
            self.url + "/api/" + path,
            None if body is None else json.dumps(body, allow_nan=False).encode(),
            headers,
        )
        try:
            with urllib.request.urlopen(req, timeout=10) as r:
                return json.load(r)
        except urllib.error.HTTPError as e:
            raise ForgeError(e.read().decode()) from e

    def deploy(self, flow):
        return self.request("flows", flow)

    def run(self, name, version=0, idem=None):
        r = self.request("runs", {"name": name, "version": version}, idem)
        return Run(self, r["id"])

    def submit(self, flow, idem=None):
        r = self.request("runs", {"flow": flow}, idem)
        return Run(self, r["id"])

    def task(self, *, retries=0, timeout=60, priority=0, pool="python", context=False):
        priority = {"low": 10, "normal": 50, "high": 90}.get(priority, priority)

        def register(fn):
            name = fn.__name__
            self.handlers[name] = fn, context, pool

            def submit(value, idem=None):
                return self.submit(
                    {
                        "name": name,
                        "tasks": [
                            {
                                "id": name,
                                "kind": name,
                                "input": value,
                                "retries": retries,
                                "priority": priority,
                                "pool": pool,
                                "timeout": timeout,
                            }
                        ],
                    },
                    idem,
                )

            fn.submit = submit
            return fn

        return register

    def worker(
        self,
        pool="python",
        worker_id=None,
        once=False,
        breaker_threshold=5,
        cooldown=20,
    ):
        """One slot per process. Run additional workers for parallelism."""
        kinds = [k for k, h in self.handlers.items() if h[2] == pool]
        if not kinds:
            raise ValueError(f"No registered handlers for {pool}")
        agent = dict(
            id=worker_id or "py-" + secrets.token_hex(4),
            pool=pool,
            slots=1,
            kinds=kinds,
            used=0,
            cpu=-1,
            memory=-1,
        )
        child = ForgeFlow(self.key, self.url)
        proc_ctx = mp.get_context("spawn")
        failures = 0
        while True:
            try:
                jobs = self.request("worker/poll", {"agent": agent})["jobs"]
            except OSError:
                time.sleep(1)
                continue
            if not jobs:
                time.sleep(0.35)
                continue
            job = jobs[0]
            fn, with_context, _ = self.handlers[job["task"]["kind"]]
            agent["used"] = 1
            ctx = Context(child, agent, job)
            recv, send = proc_ctx.Pipe(duplex=False)
            proc = proc_ctx.Process(target=_execute, args=(send, fn, ctx, with_context))
            proc.start()
            send.close()
            result = {"error": "Handler exited unexpectedly"}
            try:
                deadline = time.monotonic() + job["task"]["timeout"]
                while True:
                    if recv.poll(1):
                        try:
                            result = recv.recv()
                        except EOFError:
                            pass
                        break
                    if time.monotonic() >= deadline:
                        result = {"error": "Handler timed out"}
                        break
                    ack = self.request(
                        "worker/heartbeat", {"agent": agent, "reports": [ctx.report]}
                    )
                    if job["fence"] not in ack["accepted"]:
                        result = None
                        break
            except OSError:
                # A lost lease is recovered by the server. Stop the old process.
                result = None
            finally:
                recv.close()
                proc.join(0.1)
                if proc.is_alive():
                    proc.kill()
                proc.join()
                agent["used"] = 0
            if result is not None:
                for delay in (0.25, 0.5, 1, 2):
                    try:
                        self.request(
                            "worker/finish",
                            {"agent": agent, "reports": [dict(ctx.report, **result)]},
                        )
                        break
                    except OSError:
                        time.sleep(delay)
            if once:
                return
            if result is not None:
                failures = failures + 1 if result.get("error") else 0
            if breaker_threshold > 0 and failures >= breaker_threshold:
                # Stop pulling from this integration until the next probe.
                time.sleep(cooldown)
                failures = breaker_threshold - 1
