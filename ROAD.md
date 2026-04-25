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
- [ ] `make test` vert en local (Docker requis pour le dev container)
- [ ] `make lint` sans warning
- [ ] CI verte sur la branche principale

**Notes**
- `deploy/systemd/` et `deploy/docker/` seront peuplés par l'EPIC 08.
- `pkg/` reste vide en v1 (pas d'API publique Go).

---

## EPIC 01 — Aerospike Connectivity [x]

- [x] US-01.1 — Schéma de config et chargement (koanf + env)
- [x] US-01.2 — Interface `aero.Client` et implémentation
- [x] US-01.3 — Cycle de vie connexion / reconnexion (backoff + gauge `aerodis_aerospike_up`)
- [x] US-01.4 — Health check Aerospike (`Ping`)
- [x] US-01.5 — Traducteur de clés (`internal/keymap`)
- [x] US-01.6 — Mock du client Aerospike (`internal/aero/mock`)
- [x] US-01.7 — Tests d'intégration testcontainers (`test/integration/aero`)

**Definition of Done EPIC**
- [x] `make test` vert
- [x] `make test-integration` vert (Docker requis, image aerospike/aerospike-server v8)
- [x] `aero.Client` mockable et documenté
- [x] Traduction clé Redis plate → (ns, set, userKey)

**Notes**
- L'image `aerospike/aerospike-server:latest` pointe désormais sur **Aerospike 8** ; le client Go a été aligné sur `aerospike-client-go/v8`.
- L'entrypoint officiel regénère `/etc/aerospike/aerospike.conf` via un template qui couple `default-ttl` et `nsup-period`. On le bypass dans les tests pour conserver `default-ttl 0` (sémantique Redis : pas d'expiration par défaut) **avec** `nsup-period > 0` (sans quoi tout PUT/Touch avec TTL renvoie `FAIL_FORBIDDEN`).
- `aero.Connect` retente la construction du client *et* le ping : `NewClient` peut échouer avec « Node is not yet fully initialized » même après que le port 3000 soit ouvert.
- L'endpoint HTTP `/metrics` (EPIC 04) exposera déjà la gauge `aerodis_aerospike_up` car elle est enregistrée sur `prometheus.DefaultRegisterer`.
- `server.Run` câble config + logger + aero + keymap mais ne démarre pas encore de listener RESP (EPIC 02).

---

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
