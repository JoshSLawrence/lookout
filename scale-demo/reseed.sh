#!/usr/bin/env bash
# Rebuilds the lookout-scale demo from scratch: removes its stack and volume,
# starts it again (worker off), makes the Organizations and connections
# through the API, then seeds the bulk by SQL. Never touches another stack.
set -euo pipefail
cd "$(dirname "$0")/.."

compose() {
	docker compose -p lookout-scale --env-file scale-demo/scale.env -f compose.yaml -f scale-demo/compose.scale.yaml "$@"
}

compose down -v --remove-orphans
compose up -d --build --wait
./scale-demo/bootstrap.sh
docker exec -i lookout-scale-postgres-1 psql -U lookout -d lookout -q <scale-demo/seed.sql
echo "lookout-scale is ready on http://localhost:18600"
