#!/usr/bin/env bash
# Run from the repository root by `just integration-rabbitmq [version] [go test flags...]`.
set -euo pipefail
version=$1
# The rest of the arguments are go test's flags, passed on as they came ("-run 'A|B'" needs it).
shift
name="pkgs-rabbitmq-test-$$"
docker run -d --rm --name "$name" -e RABBITMQ_DEFAULT_USER=test -e RABBITMQ_DEFAULT_PASS=test -p 127.0.0.1::5672 "rabbitmq:$version" >/dev/null
trap 'docker rm -f "$name" >/dev/null' EXIT
# Wait on the log, not the CLI: a CLI run before the server's first start completes made the
# container exit (seen 2026-12-01 on 4.3.4).
for _ in $(seq 1 60); do
    docker logs "$name" 2>&1 | grep -q 'Server startup complete' && break
    sleep 1
done
docker exec "$name" rabbitmq-diagnostics -q check_port_connectivity >/dev/null
port=$(docker port "$name" 5672/tcp | head -1 | sed 's/.*://')
export RABBITMQ_TEST_URL="amqp://test:test@127.0.0.1:${port}/"
cd tests/integration/rabbitmq && go test -race -count=1 -tags integration "$@" ./...
