# Multi-stage production container image for Sauti Coordinator Console API
# and static SPA bundle (ADR-0051).
# P0 release builds pin every base image by digest (spec §9 / ADR-0015).

FROM docker.io/library/node:24-slim AS web-build
WORKDIR /src/web/console
RUN npm install -g pnpm@12.29.0
COPY web/console/package.json web/console/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile --ignore-scripts
COPY web/console/ ./
RUN ./node_modules/.bin/vite build

FROM docker.io/library/golang:1.27.5 AS go-build
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-trimpath
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN mkdir -p /out && go build -ldflags="-s -w" -o /out/console-api ./cmd/console-api

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=go-build /out/console-api /app/console-api
COPY --from=web-build /src/web/console/dist /app/web
COPY config/ /app/config/

ENV SAUTI_CONFIG_DIR=/app/config \
    SAUTI_CONSOLE_WEB_DIR=/app/web \
    SAUTI_HTTP_ADDR=:8081 \
    SAUTI_ADMIN_ADDR=127.0.0.1:9104

USER 65532:65532
EXPOSE 8081 9104
STOPSIGNAL SIGTERM
ENTRYPOINT ["/app/console-api"]
