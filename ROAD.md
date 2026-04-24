# Feuille de route

Suivi d'avancement des EPICs et User Stories. Les specs détaillées sont dans `docs/EPIC-*.md`.

Légende : `[x]` terminé · `[~]` en cours · `[ ]` à faire.

Dernière mise à jour : 2026-04-24.

---

## EPIC 00 — Foundation [~]

Repo, outillage, conventions, CI.

- [x] US-00.1 — Module Go + structure de projet
- [x] US-00.2 — Linting (golangci-lint) + formatage
- [x] US-00.3 — Makefile + structure de tests
- [x] US-00.4 — CI GitLab
- [x] US-00.5 — LICENSE, CONTRIBUTING, docs de base
- [x] US-00.6 — Logger structuré (`internal/logging`)

**Definition of Done EPIC**
- [ ] `go build ./...` vérifié sur une machine vierge (nécessite `make setup`)
- [ ] `go test ./...` vert en local
- [ ] `golangci-lint run` sans warning
- [ ] CI verte sur la branche principale (à vérifier après push initial)

**Notes**
- `deploy/systemd/` et `deploy/docker/` seront peuplés par l'EPIC 08.
- `pkg/` reste vide en v1 (pas d'API publique Go).

---

## EPIC 01 — Aerospike Connectivity [ ]

- [ ] US-01.1 — Schéma de config et chargement (koanf + env)
- [ ] US-01.2 — Interface `aero.Client` et implémentation
- [ ] US-01.3 — Cycle de vie connexion / reconnexion
- [ ] US-01.4 — Health check Aerospike
- [ ] US-01.5 — Traducteur de clés (`internal/keymap`)
- [ ] US-01.6 — Mock du client Aerospike
- [ ] US-01.7 — Tests d'intégration testcontainers

## EPIC 02 — RESP Server Core [ ]

- [ ] Listener TCP via redcon
- [ ] Handshake `PING`, `HELLO`, `CLIENT`, `QUIT`

## EPIC 03 — Core KV Commands [ ]

- [ ] `GET`, `SET` (options `EX`/`PX`/`NX`/`XX`), `EXISTS`, `DEL`

## EPIC 04 — Observability [ ]

- [ ] Logs structurés câblés au dispatcher
- [ ] Métriques Prometheus (`/metrics`)
- [ ] `/healthz`, `INFO`, `DBSIZE`

## EPIC 05 — Extended Commands [ ]

- [ ] `TTL`, `EXPIRE`, `PERSIST`
- [ ] `MGET`, `MSET`
- [ ] `INCR`, `DECR`, `INCRBY`, `DECRBY`
- [ ] `TYPE`, `SCAN`

## EPIC 06 — Authentication & Security [ ]

- [ ] `AUTH` + ACLs minimales
- [ ] TLS

## EPIC 07 — Laravel Integration [ ]

- [ ] Validation bout-en-bout avec phpredis
- [ ] Cas d'usage `Cache::put` / `Cache::get`

## EPIC 08 — Production Readiness [ ]

- [ ] Bench ≥ 80% perf Redis natif sur `GET/SET/EXISTS/DEL`
- [ ] Unit systemd + packaging
- [ ] Runbook ops