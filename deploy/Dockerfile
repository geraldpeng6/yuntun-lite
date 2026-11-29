# syntax=docker/dockerfile:1

ARG VERSION=0.1.0

# --- hub ---
FROM golang:1.23 AS hub
ARG VERSION
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY catalog ./catalog
RUN CGO_ENABLED=0 go build -trimpath \
      -ldflags "-s -w -X github.com/geraldpeng6/yuntun-lite/internal/config.Version=${VERSION}" \
      -o /out/hub ./cmd/hub
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/agent ./cmd/agent

# --- web ---
FROM node:22 AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# --- runtime ---
FROM debian:trixie-slim
ENV DEBIAN_FRONTEND=noninteractive

# docker CLI + compose plugin drive the app stacks through the host socket;
# codex is the agent provider when YUNTUN_AGENT_PROVIDER=codex.
RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      ca-certificates curl wget \
      docker-cli docker-compose docker-buildx \
      git nodejs npm ripgrep tzdata \
 && npm install -g --omit=dev @openai/codex \
 && npm cache clean --force \
 && rm -rf /var/lib/apt/lists/* /root/.npm

RUN useradd --uid 10001 --create-home --home-dir /home/app --shell /usr/sbin/nologin app

WORKDIR /app
COPY --from=hub /out/hub /out/agent /usr/local/bin/
COPY catalog /app/catalog
COPY --from=web /src/web/dist /app/web/dist
RUN mkdir -p /srv/yuntun-lite/data /srv/yuntun-lite/apps \
 && chown -R 10001:10001 /srv /home/app \
 && chmod -R a-w /app

ENV YUNTUN_ADDR=127.0.0.1:8096 \
    YUNTUN_PROXY_BASE=9450 \
    YUNTUN_DATA_DIR=/srv/yuntun-lite/data \
    YUNTUN_APPS_DIR=/srv/yuntun-lite/apps \
    YUNTUN_CATALOG_DIR=/app/catalog/apps \
    YUNTUN_WEB_DIR=/app/web/dist \
    YUNTUN_AGENT_PROVIDER=echo \
    HOME=/home/app

USER 10001
EXPOSE 8096 9451-9499

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8096/api/status || exit 1

ENTRYPOINT ["/usr/local/bin/hub"]
