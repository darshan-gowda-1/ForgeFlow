"""Trusted VestiAI adapter for a private workspace. Only the worker needs the VestiAI token."""

import json
import os
import sys
import time
import urllib.request
import uuid
from forgeflow import ForgeFlow

app = ForgeFlow()


def api(path, data=None):
    root = os.getenv("VESTIAI_URL", "http://127.0.0.1:8000/api/v1").rstrip("/")
    headers = {
        "Authorization": "Bearer " + os.environ["VESTIAI_TOKEN"],
        "Content-Type": "application/json",
    }
    req = urllib.request.Request(
        root + path, None if data is None else json.dumps(data).encode(), headers
    )
    with urllib.request.urlopen(req, timeout=20) as r:
        return json.load(r)


@app.task(pool="vestiai", retries=1, timeout=600, context=True)
def try_on(payload, ctx):
    previous = ctx.previous or {}
    if "id" in previous:
        job = previous["id"]
    else:
        permitted = {
            "person_image_id",
            "garment_image_id",
            "product_id",
            "category",
            "resolution",
            "mask_image_id",
            "steps",
            "scale",
            "seed",
            "garment_note",
            "leffa_model_type",
        }
        if not isinstance(payload, dict) or set(payload) - permitted:
            raise ValueError("Unsupported VestiAI request fields")
        if not payload.get("person_image_id") or not (
            payload.get("product_id") or payload.get("garment_image_id")
        ):
            raise ValueError("Provide a person image and garment image or product")
        job = str(uuid.UUID(api("/tryons", payload)["id"]))
        ctx.checkpoint({"id": job}, "VestiAI accepted job " + job)
    while True:
        row = api("/tryons/" + str(uuid.UUID(job)))
        if row["status"] == "completed":
            # Keep signed URLs and photos out of ForgeFlow history.
            result = row.get("result") or {}
            return {
                "job": job,
                "status": "completed",
                "result_id": result.get("id"),
                "generation_time_ms": result.get("generation_time_ms"),
            }
        if row["status"] not in ("processing", "queued"):
            raise RuntimeError("VestiAI status " + row["status"])
        time.sleep(2)


if __name__ == "__main__":
    if len(sys.argv) == 1:
        app.worker(pool="vestiai")
    else:
        with open(sys.argv[1], encoding="utf-8") as f:
            payload = json.load(f)
        result = try_on.submit(payload, idem=os.getenv("FORGE_IDEMPOTENCY"))
        print("Run", result.id, flush=True)
        print(result.result(timeout=1300))
