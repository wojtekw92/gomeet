FROM golang:1.25.12-bookworm AS build

ARG VERSION=development
ARG COMMIT=unknown

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=1 go build -trimpath \
    -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" \
    -o /out/gomeet ./cmd/gomeet

FROM debian:bookworm-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl sqlite3 tzdata \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --system --home /data --shell /usr/sbin/nologin gomeet \
    && install -d -o gomeet -g gomeet /data

COPY --from=build /out/gomeet /usr/local/bin/gomeet

ENV GOMEET_ADDR=:8080
ENV GOMEET_DB_PATH=/data/gomeet.db

VOLUME ["/data"]
EXPOSE 8080

USER gomeet:gomeet

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD curl -fsS http://127.0.0.1:8080/healthz || exit 1

ENTRYPOINT ["/usr/local/bin/gomeet"]
