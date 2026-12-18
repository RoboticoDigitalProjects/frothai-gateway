# PostgreSQL stays on major 16; run directly as postgres and omit the unused root helper.
FROM postgres:16-alpine@sha256:0cefaabd882e42bcb2a2f3dc56d3ce4770560ba62fd7f197f1a2e008fd5731ab
RUN apk upgrade --no-cache && rm -f /usr/local/bin/gosu
USER postgres
HEALTHCHECK --interval=10s --timeout=3s CMD pg_isready -U "$POSTGRES_USER"
