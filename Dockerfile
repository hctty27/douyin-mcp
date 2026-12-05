# syntax=docker/dockerfile:1

FROM debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e AS cli-pin
# Release-owned dependency pin: change only in a tested source revision.
ENV DOUYIN_CLI_VERSION=1.0.7 \
    DOUYIN_CLI_SHA256=b57007fe99b2fb135919bda5f2f340156afb970abde7e4885a0657a541ac7bc1

FROM cli-pin AS douyin-cli
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl tar coreutils \
    && rm -rf /var/lib/apt/lists/*
RUN set -eux; \
    archive="douyin-open-cli-${DOUYIN_CLI_VERSION}-linux-amd64.tar.gz"; \
    curl -fsSL --retry 3 --connect-timeout 15 --max-time 180 --proto "=https" --proto-redir "=https" "https://lf-aihub.douyinpic.com/obj/developer/douyin-open-cli/${archive}" -o "/tmp/${archive}"; \
    echo "${DOUYIN_CLI_SHA256}  /tmp/${archive}" | sha256sum -c -; \
    mkdir -p /out/skills; \
    tar -xzf "/tmp/${archive}" -C /out douyin-open-cli skills/douyin-open-cli; \
    install -m 0755 /out/douyin-open-cli /out/douyin-open-cli.bin; \
    /out/douyin-open-cli.bin --version | grep -Fx "douyin-open-cli version ${DOUYIN_CLI_VERSION}"

FROM node:24-bookworm-slim@sha256:f3690d9da7fcdea20facb2f14f08cbd0f6e442164d8b4bae44f11e850597b48f AS frontend
WORKDIR /src/frontend
COPY frontend/package*.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

FROM golang:1.26.5-bookworm@sha256:53eeac89074db483fdf0ab3be1df32bf6e47562263d2d0d6baa7f26acb4957dd AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY --from=frontend /src/internal/webui/web/app.js /src/internal/webui/web/app.css ./internal/webui/web/
RUN --mount=type=cache,id=douyin-mcp-mod,target=/go/pkg/mod --mount=type=cache,id=douyin-mcp-build,target=/root/.cache/go-build go mod tidy \
    && gofmt -w ./cmd ./internal \
    && go test ./... \
    && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
       -trimpath -buildvcs=false -ldflags="-s -w" \
       -o /out/douyin-mcp ./cmd/server

FROM cli-pin AS wrapper
LABEL io.douyin-mcp.cli.version="${DOUYIN_CLI_VERSION}" io.douyin-mcp.cli.sha256="${DOUYIN_CLI_SHA256}"
ENV TZ=Asia/Shanghai \
    HOME=/data/home \
    DATA_DIR=/data \
    STATE_DB_PATH=/data/state.db \
    DOUYIN_OPEN_CLI=/usr/local/bin/douyin-open-cli \
    DOUYIN_OPEN_CLI_AUTH_DIR=/data/douyin-auth \
    UPLOAD_DIR=/data/uploads \
    HTTP_ADDR=:8080
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tzdata \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --gid 10001 app \
    && useradd --uid 10001 --gid 10001 --home-dir /data/home --no-create-home --shell /usr/sbin/nologin app \
    && mkdir -p /data/home /data/douyin-auth /data/uploads \
    && chown -R 10001:10001 /data
COPY --from=build --chown=10001:10001 /out/douyin-mcp /usr/local/bin/douyin-mcp
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/douyin-mcp"]
CMD ["serve"]

# Local build only: the official CLI is never included in the published wrapper.
FROM wrapper AS runtime
COPY --from=douyin-cli --chown=10001:10001 /out/douyin-open-cli.bin /usr/local/bin/douyin-open-cli
COPY --from=douyin-cli --chown=10001:10001 /out/skills/douyin-open-cli /opt/douyin-open-cli/skills/douyin-open-cli
