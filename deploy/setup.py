"""Create private local Docker Compose credentials once."""

from pathlib import Path
import os, secrets, sys

root = Path(__file__).resolve().parents[1]
dest = root / ".env"
if dest.exists():
    sys.exit("Keeping existing .env. No changes made.")
with os.fdopen(os.open(dest, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), "w") as f:
    for key in [
        "FORGE_KEY",
        "FORGE_WORKER_KEY",
        "GRAFANA_PASSWORD",
        "POSTGRES_PASSWORD",
        "MINIO_PASSWORD",
    ]:
        print(key + "=" + secrets.token_hex(32), file=f)
    print(
        "OTEL_EXPORTER_OTLP_ENDPOINT="
        + ("http://jaeger:4317" if "--ops" in sys.argv else ""),
        file=f,
    )
print("Created .env. Keep it private. Use FORGE_KEY to sign in to the local dashboard.")
