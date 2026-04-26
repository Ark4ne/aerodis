# Load test (US-07.4)

Scénario de charge applicatif : N workers PHP forkés en parallèle bouclent
pendant `DURATION` secondes sur un mix `SET / GET / DEL` (occasionnel) avec
payload 2 KB et TTL 1h, dans un pool de `ID_POOL` clés.

## Pré-requis

- Aerodis lancé et accessible sur `$AERODIS_HOST:$AERODIS_PORT` (défaut `127.0.0.1:6379`).
- PHP CLI 8.2+ avec extensions `redis` et `pcntl`.

## Lancer

```bash
# Local (Aerodis sur l'hôte) :
AERODIS_HOST=127.0.0.1 AERODIS_PORT=6379 \
WORKERS=10 DURATION=60 \
php test/load/scenario.php

# Avec compose E2E (Aerodis dans le réseau docker) :
docker compose -f test/e2e/docker-compose.yaml run --rm \
    -e AERODIS_HOST=aerodis -e WORKERS=10 -e DURATION=60 \
    php php /tests/../load/scenario.php
```

## Sortie

```
SET : ops=72341  errors=0    ops/s=1205    p50=  500µs p95= 1200µs p99= 2500µs
GET : ops=72341  errors=0    ops/s=1205    p50=  300µs p95=  900µs p99= 1800µs
DEL : ops=3617   errors=0    ops/s=60      p50=  400µs p95= 1100µs p99= 2200µs

TOTAL : 148299 ops sur 60s → 2471 ops/s combiné
```

## Interpréter

- **Objectif EPIC** : > 10 000 ops/sec combiné sans erreur sur une machine
  raisonnable (8 vCPU). Les chiffres dépendent fortement du hardware ; reporter
  le baseline obtenu dans `docs/laravel-migration.md`.
- **Comparaison Redis natif** : attendre 50–80% des perfs Redis (overhead
  bridge RESP↔Aerospike). Lancer le même scénario contre un `redis:7` pour
  obtenir la référence.
- **CI** : ce scénario tourne sur un job dédié, non bloquant — historisé pour
  détecter une régression de perf.
