#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
venv=$(mktemp -d)
fixture=""
cleanup() {
  if [ -n "$fixture" ]; then docker stop "$fixture" >/dev/null; fi
  rm -rf "$venv"
}
trap cleanup EXIT
python3 -m venv "$venv"
"$venv/bin/python" -m pip --disable-pip-version-check install --quiet --require-hashes --only-binary=:all: --no-deps -r requirements.txt
"$venv/bin/python" -B -m unittest -v
"$venv/bin/python" -B -m unittest discover -s ../shorted-app-health -v

fixture=$(docker run -d --rm --network none -e POSTGRES_HOST_AUTH_METHOD=trust \
  postgres:15-alpine@sha256:71280c83ff4f237f613c69f706729310e1ab65f70f6c06824bc53ba6b7480875)
for _ in {1..30}; do
  if docker exec "$fixture" pg_isready -h 127.0.0.1 -U postgres >/dev/null 2>&1; then break; fi
  sleep 1
done
tar -cf - test_enrichment_queue.sql enrichment_queue.sql work_queues.sql ownership_notice_progress.sql |
  docker exec -i "$fixture" tar -xf - -C /tmp
docker exec "$fixture" psql -h 127.0.0.1 -U postgres -q -f /tmp/test_enrichment_queue.sql
