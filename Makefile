.PHONY: all web build demo test benchmark
all: build
web:
	cd web && npm ci && npm run build
build: web
	go build -o forgeflow .
demo: build
	./forgeflow demo
test: build
	go test -race ./...
	go vet ./...
	python3 tests/integration.py ./forgeflow
benchmark: build
	python3 tests/benchmark.py --binary ./forgeflow
