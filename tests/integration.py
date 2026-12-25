"""Runs an API, Go worker, Python worker and local VestiAI contract fixture."""

import json, os, pathlib, secrets, sys, subprocess, threading, time, tempfile, urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from concurrent.futures import ThreadPoolExecutor

ROOT = pathlib.Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "sdk"))
from forgeflow import ForgeFlow, ForgeError


class VestiAI(BaseHTTPRequestHandler):
    submissions = 0
    polls = 0
    job = "a988e659-8ca7-45ad-bc1e-edc04f71feed"

    def answer(self, obj):
        assert self.headers["Authorization"] == "Bearer test-fixture"
        self.send_response(200)
        self.end_headers()
        self.wfile.write(json.dumps(obj).encode())

    def do_POST(self):
        assert self.path == "/api/v1/tryons"
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        assert body["category"] == "shirt" and "product_id" in body
        VestiAI.submissions += 1
        self.answer({"id": self.job, "status": "queued"})

    def do_GET(self):
        assert self.path == "/api/v1/tryons/" + self.job
        VestiAI.polls += 1
        self.answer(
            {
                "id": self.job,
                "status": "completed" if self.polls > 1 else "processing",
                "result": {"id": "fixture", "generation_time_ms": 123},
            }
        )


def reject(fn):
    try:
        fn()
    except ForgeError:
        return
    raise AssertionError("Request should have failed")


def wait(fn):
    deadline = time.time() + 40
    while time.time() < deadline:
        try:
            if fn():
                return
        except (OSError, ForgeError):
            pass
        time.sleep(0.1)
    raise TimeoutError("Condition was not reached")


if "DATABASE_URL" in os.environ and os.getenv("FF_DISPOSABLE") != "yes":
    sys.exit("Use only a disposable database for this test")
exe = str(pathlib.Path(sys.argv[1]).resolve())
fixture = ThreadingHTTPServer(("127.0.0.1", 0), VestiAI)
threading.Thread(target=fixture.serve_forever, daemon=True).start()
env = dict(
    os.environ,
    FORGE_KEY=secrets.token_hex(24),
    FORGE_HTTP="127.0.0.1:18082",
    FORGE_GRPC="127.0.0.1:19092",
    FORGE_URL="http://127.0.0.1:18082",
    PYTHONPATH=str(ROOT / "sdk"),
    VESTIAI_TOKEN="test-fixture",
    VESTIAI_URL=f"http://127.0.0.1:{fixture.server_port}/api/v1",
)


def client(key=None):
    return ForgeFlow(key or env["FORGE_KEY"], env["FORGE_URL"])


app = client()
with tempfile.TemporaryDirectory() as tmp:
    jobs = []

    def launch(*args, custom=None):
        p = subprocess.Popen(args, cwd=tmp, env=custom or env)
        jobs.append(p)
        return p

    def command(*args):
        return subprocess.check_output(args, cwd=tmp, env=env, text=True, timeout=50)

    try:
        api = launch(exe, "serve")
        wait(lambda: app.request("overview"))
        rejection = lambda: reject(lambda: client("invalid").request("overview"))
        rejection()
        viewer = client(
            app.request("keys", {"role": "viewer", "label": "viewer"})["key"]
        )
        worker = app.request("keys", {"role": "worker", "label": "compute"})
        tenant = client(app.request("tenants", {"label": "analytics"})["key"])
        reject(
            lambda: viewer.submit({"name": "x", "tasks": [{"id": "x", "kind": "echo"}]})
        )
        reject(lambda: client(worker["key"]).request("overview"))
        launch(exe, "worker", custom=dict(env, FORGE_KEY=worker["key"]))
        for script in ["python_worker.py", "vestiai.py"]:
            launch(
                sys.executable,
                str(ROOT / "examples" / script),
                custom=dict(env, FORGE_KEY=worker["key"]),
            )
        simple = {"name": "x", "tasks": [{"id": "a", "kind": "echo", "input": 123}]}
        with ThreadPoolExecutor(8) as pool:
            runs = list(pool.map(lambda i: app.submit(simple, "unique"), range(16)))
        assert len({r.id for r in runs}) == 1
        assert runs[0].result(15) == 123
        reject(lambda: tenant.request("runs/" + runs[0].id))
        reject(lambda: app.submit(dict(simple, name="different"), "unique"))
        assert (
            json.loads(command(exe, "deploy", str(ROOT / "examples/pipeline.yaml")))[
                "version"
            ]
            == 1
        )
        r = app.run("data-quality")
        assert r.result(20)["report"]["units"] == 18
        assert any(t["state"] == "skipped" for t in r.inspect()["tasks"])
        assert "100\n6" in command(
            sys.executable, str(ROOT / "examples/python_worker.py"), "submit"
        )
        out = command(
            sys.executable,
            str(ROOT / "examples/vestiai.py"),
            str(ROOT / "examples/vestiai.json"),
        )
        assert "fixture" in out and VestiAI.submissions == 1 and VestiAI.polls == 2
        fail = app.submit(
            {"name": "dead", "tasks": [{"id": "bad", "kind": "fail", "retries": 1}]}
        )
        wait(lambda: fail.status() == "failed")
        assert fail.inspect()["tasks"][0]["attempt"] == 2
        assert app.request("overview")["dead"]
        fail.control("retry")
        wait(lambda: fail.status() == "failed")
        parked = app.submit(
            {
                "name": "gpu",
                "tasks": [{"id": "test", "kind": "echo", "pool": "unregistered"}],
            }
        )
        parked.control("pause")
        assert parked.status() == "paused"
        api.terminate()
        api.wait(8)
        api = launch(exe, "serve")
        wait(lambda: parked.status() == "paused")
        assert all(p.poll() is None for p in jobs[1:]), "worker failed across restart"
        assert "100\n6" in command(
            sys.executable, str(ROOT / "examples/python_worker.py"), "submit"
        )
        parked.control("resume")
        parked.control("cancel")
        assert parked.status() == "cancelled"
        assert (
            "forgeflow_tasks"
            in urllib.request.urlopen(env["FORGE_URL"] + "/metrics").read().decode()
        )
        print(
            "PASS auth, tenancy, concurrent deduplication, YAML, branches, SDK, checkpoint recovery, VestiAI fixture, dead letters, restart, metrics"
        )
    finally:
        for p in reversed(jobs):
            if p.poll() is None:
                p.terminate()
        for p in jobs:
            try:
                p.wait(4)
            except subprocess.TimeoutExpired:
                p.kill()
                p.wait()
        fixture.shutdown()
