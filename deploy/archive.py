"""Archive durable JetStream events. Redelivery overwrites the same object key."""

import asyncio, io, json, os, urllib.request, time
from minio import Minio
import nats


def store(client, payload):
    row = json.loads(payload)
    obj = f"{row['org']}/{row['run'] or 'admin'}/{row['id']}.json"
    client.put_object(
        "forgeflow",
        obj,
        io.BytesIO(payload),
        len(payload),
        content_type="application/json",
    )
    stream = {
        "stream": {"service": "forgeflow", "workspace": row["org"]},
        "values": [[str(time.time_ns()), payload.decode()]],
    }
    req = urllib.request.Request(
        "http://loki:3100/loki/api/v1/push",
        json.dumps({"streams": [stream]}).encode(),
        headers={"Content-Type": "application/json"},
    )
    with urllib.request.urlopen(req, timeout=5) as response:
        response.read()


async def main():
    client = Minio(
        "minio:9000",
        access_key="forgeflow",
        secret_key=os.environ["MINIO_PASSWORD"],
        secure=False,
    )
    if not client.bucket_exists("forgeflow"):
        client.make_bucket("forgeflow")
    nc = await nats.connect(os.environ["NATS_URL"])
    js = nc.jetstream()
    sub = await js.pull_subscribe(
        "forgeflow.events.*", durable="archive", stream="FORGEFLOW"
    )
    while True:
        try:
            batch = await sub.fetch(8, timeout=2)
        except nats.errors.TimeoutError:
            continue
        for msg in batch:
            try:
                await asyncio.to_thread(store, client, msg.data)
                await msg.ack()
            except Exception as exc:
                print(type(exc).__name__)
                await msg.nak(delay=5)


if __name__ == "__main__":
    asyncio.run(main())
