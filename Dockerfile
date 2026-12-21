FROM golang:1.26.12-bookworm@sha256:d82c8c8dab5c865232fec0667bc1d1e7796800739ec1cac0c9ba88dd744adeb0 AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ cmd/
COPY internal/ internal/
RUN mkdir -p /out/licenses && cp /usr/local/go/LICENSE /out/licenses/Go \
    && go list -deps -f '{{if .Module}}{{if not .Module.Main}}{{.Module.Dir}}{{end}}{{end}}' ./cmd/gomeet | sort -u | \
    while read -r dir; do \
        [ -n "$dir" ] || continue; \
        cp "$dir/LICENSE" "/out/licenses/$(echo "${dir#/go/pkg/mod/}" | tr / _)" || exit 1; \
    done

ARG VERSION=development
ARG COMMIT=unknown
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
COPY --from=build /out/licenses/ /usr/share/doc/gomeet/licenses/
COPY LICENSE THIRD_PARTY_NOTICES.md /usr/share/doc/gomeet/

ARG VERSION=development
ARG COMMIT=unknown
LABEL org.opencontainers.image.title="GoMeet" \
      org.opencontainers.image.description="Self-hosted scheduling with SQLite, calendar sync, and MCP" \
      org.opencontainers.image.source="https://github.com/wojtekw92/gomeet" \
      org.opencontainers.image.licenses="AGPL-3.0-only" \
      org.opencontainers.image.version="$VERSION" \
      org.opencontainers.image.revision="$COMMIT"

ENV GOMEET_ADDR=:8080
ENV GOMEET_DB_PATH=/data/gomeet.db

VOLUME ["/data"]
EXPOSE 8080

USER gomeet:gomeet

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD curl -fsS http://127.0.0.1:8080/readyz || exit 1

ENTRYPOINT ["/usr/local/bin/gomeet"]
