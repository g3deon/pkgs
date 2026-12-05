#!/usr/bin/env bash
# Run from the repository root by `just integration`.
set -euo pipefail
for mod in $(find tests/integration -name go.mod -exec dirname {} \; | sort); do
    echo "== $mod"
    case "$mod" in
        tests/integration/postgres)
            if [ -z "${POSTGRES_TEST_URL:-}" ]; then
                echo "   skipped: needs PostgreSQL (just integration-postgres starts one)"
                continue
            fi ;;
        tests/integration/libsql)
            if [ -z "${LIBSQL_TEST_URL:-}" ]; then
                echo "   skipped: needs sqld (just integration-libsql starts one)"
                continue
            fi ;;
        tests/integration/redis)
            if [ -z "${REDIS_TEST_URL:-}" ] && [ -z "${VALKEY_TEST_URL:-}" ]; then
                echo "   skipped: needs Redis or Valkey (just integration-redis starts both)"
                continue
            fi ;;
        tests/integration/rabbitmq)
            if [ -z "${RABBITMQ_TEST_URL:-}" ]; then
                echo "   skipped: needs RabbitMQ (just integration-rabbitmq starts one)"
                continue
            fi ;;
        tests/integration/s3)
            if [ -z "${OBJECTSTORE_S3_TEST_URL:-}" ]; then
                echo "   skipped: needs MinIO (just integration-s3 starts one)"
                continue
            fi ;;
    esac
    (cd "$mod" && go test -race -count=1 -tags integration ./...)
done
