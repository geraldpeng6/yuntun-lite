# syntax=docker/dockerfile:1

# --- web ---
FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# --- hub ---
FROM golang:1.23-alpine AS hub
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/geraldpeng6/yuntun-lite/internal/config.Version=0.1.0" -o /out/hub ./cmd/hub
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/agent ./cmd/agent

# --- runtime ---
FROM docker:27-cli
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=hub /out/hub /out/agent /usr/local/bin/
COPY catalog ./catalog
COPY web/dist ./web/dist
ENV YUNTUN_ADDR=0.0.0.0:8096 \
    YUNTUN_DATA_DIR=/srv/yuntun-lite/data \
    YUNTUN_APPS_DIR=/srv/yuntun-lite/apps \
    YUNTUN_CATALOG_DIR=/app/catalog/apps \
    YUNTUN_WEB_DIR=/app/web/dist
EXPOSE 8096
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8096/api/status || exit 1
ENTRYPOINT ["/usr/local/bin/hub"]
