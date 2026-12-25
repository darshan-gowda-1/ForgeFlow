import sys
from forgeflow import ForgeFlow

app = ForgeFlow()


@app.task(retries=2, timeout=30, priority="high")
def process_data(values):
    return sum(values)


@app.task(retries=1, timeout=60, context=True)
def resumable(values, ctx):
    saved = ctx.previous or {"total": 0, "index": 0}
    for i in range(saved["index"], len(values)):
        saved = {"total": saved["total"] + values[i], "index": i + 1}
        ctx.checkpoint(saved, f"Saved item {i + 1}")
        if i == 0 and ctx.attempt == 1:
            raise RuntimeError("Simulated interruption after first checkpoint")
    return saved["total"]


if __name__ == "__main__":
    if "submit" in sys.argv:
        print(process_data.submit([10, 20, 30, 40]).result())
        print(resumable.submit([1, 2, 3]).result())
    else:
        app.worker()
