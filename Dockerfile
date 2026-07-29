FROM golang:1.25.12-bookworm@sha256:ea341baa9bd5ba6784f6d7161ace70544349a6242d54d34a0fbfd2c4d51c9d58 AS build

ARG VERSION=development
ARG COMMIT=unknown

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=1 go build -trimpath \
    -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" \
    -o /out/gomeet ./cmd/gomeet

FROM debian:bookworm-slim@sha256:74d56e3931e0d5a1dd51f8c8a2466d21de84a271cd3b5a733b803aa91abf4421

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl sqlite3 tzdata \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --system --gid 999 gomeet \
    && useradd --system --uid 999 --gid 999 --home /data --shell /usr/sbin/nologin gomeet \
    && install -d -m 0700 -o gomeet -g gomeet /data

COPY --from=build /out/gomeet /usr/local/bin/gomeet

ENV GOMEET_ADDR=:8080
ENV GOMEET_DB_PATH=/data/gomeet.db

VOLUME ["/data"]
EXPOSE 8080

USER gomeet:gomeet

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD curl -fsS http://127.0.0.1:8080/readyz || exit 1

ENTRYPOINT ["/usr/local/bin/gomeet"]
