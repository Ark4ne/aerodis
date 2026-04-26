#!/usr/bin/env bash
# Lance le bench Aerodis vs Redis via docker-compose.
# Variables d'env : CLIENTS, REQUESTS, PIPELINE (passées au container).

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

mkdir -p results

export CLIENTS="${CLIENTS:-50}"
export REQUESTS="${REQUESTS:-200000}"
export PIPELINE="${PIPELINE:-1}"

echo "==> Bench Aerodis vs Redis (clients=$CLIENTS reqs=$REQUESTS pipeline=$PIPELINE)"
echo "    Reproductibilité : exécuter sur du hardware stable (bare metal ou VM dédiée)."
echo

cleanup() {
    docker compose down -v >/dev/null 2>&1 || true
}
trap cleanup EXIT

docker compose up -d --build aerospike aerodis redis

# Attente que Aerodis accepte des commandes
echo "==> Attente Aerodis..."
for _ in $(seq 1 60); do
    if docker compose run --rm --no-deps bench redis-cli -h aerodis -p 6379 PING >/dev/null 2>&1; then
        break
    fi
    sleep 1
done

docker compose run --rm \
    -e CLIENTS="$CLIENTS" \
    -e REQUESTS="$REQUESTS" \
    -e PIPELINE="$PIPELINE" \
    bench

echo
echo "==> Rapports dans bench/results/"
ls -1t "$SCRIPT_DIR/results" | head -3
