GO ?= go
NPM ?= npm

.PHONY: all build hub agent web vet test fmt tidy compose dev run clean

all: build

build: hub agent web

hub:
	$(GO) build -trimpath -o bin/hub ./cmd/hub

agent:
	$(GO) build -trimpath -o bin/agent ./cmd/agent

web:
	$(NPM) --prefix web install
	$(NPM) --prefix web run build

vet:
	$(GO) vet ./...

test:
	$(GO) test ./...

fmt:
	gofmt -l -w .

tidy:
	$(GO) mod tidy

compose:
	docker compose -f deploy/compose.yaml config --quiet

dev:
	$(NPM) --prefix web run dev

# Local run: hub only, the agent worker runs separately with `make run-agent`.
run: hub
	YUNTUN_DATA_DIR=./data YUNTUN_APPS_DIR=./apps ./bin/hub

run-agent: agent
	YUNTUN_DATA_DIR=./data ./bin/agent

clean:
	rm -rf bin web/dist
