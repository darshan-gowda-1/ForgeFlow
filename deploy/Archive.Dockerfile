FROM python:3.12-alpine
RUN pip install --no-cache-dir minio==7.2.18 nats-py==2.11.0
COPY archive.py /app/archive.py
USER 10001
CMD ["python","-u","/app/archive.py"]
