#!/usr/bin/env bash
# Run from the repository root by `just integration-s3`.
set -euo pipefail
image='cgr.dev/chainguard/minio@sha256:fdbc0d5b977a24ad86a8525f49c6bec64fe869742f92b9009957e67f80729ae4'
name="pkgs-minio-test-$$"
user=pkgsminio
pass=$(head -c 24 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 24)
# Git Bash would turn the container path "/data" into C:/Program Files/Git/data; MSYS_NO_PATHCONV stops that for this command alone.
MSYS_NO_PATHCONV=1 docker run -d --rm --name "$name" -e MINIO_ROOT_USER="$user" -e MINIO_ROOT_PASSWORD="$pass" \
    -p 127.0.0.1::9000 "$image" server /data >/dev/null
trap 'docker rm -f "$name" >/dev/null 2>&1 || true' EXIT
port=$(docker port "$name" 9000/tcp | head -1 | sed 's/.*://')
for _ in $(seq 1 60); do
    curl -sf -o /dev/null "http://127.0.0.1:${port}/minio/health/ready" && break
    sleep 1
done
curl -sf -o /dev/null "http://127.0.0.1:${port}/minio/health/ready"
export OBJECTSTORE_S3_TEST_URL="http://${user}:${pass}@127.0.0.1:${port}"
cd tests/integration/s3 && go test -race -count=1 -tags integration ./...
