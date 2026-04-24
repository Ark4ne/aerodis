# Aerodis

**Bridge RESP3 → Aerospike, écrit en Go.**

Aerodis expose Aerospike via le protocole Redis (RESP3), permettant à n'importe quel client Redis (phpredis, predis, go-redis, node-redis...) de lire et écrire dans Aerospike sans extension native spécifique.

## Pourquoi

L'extension PHP officielle Aerospike (`aerospike/php-client`) ne compile plus sur PHP 8.x récent et aucune fix n'est annoncée. Plutôt que de dépendre d'une extension C fragile, on expose Aerospike via un protocole universel : RESP3. Les clients Redis existants deviennent des clients Aerospike.

## Architecture cible

```
Application (PHP/Laravel, Node, Go, ...)
    │  protocole RESP3 sur TCP
    ▼
Aerodis (bridge Go)
    │  wire protocol Aerospike
    ▼
Aerospike (namespace device-backed, durable)
```

## Scope fonctionnel

**Commandes supportées en v1 :**
- `GET`, `SET` (+ options `EX`, `PX`, `NX`, `XX`), `EXISTS`, `DEL`
- `TTL`, `EXPIRE`, `PERSIST`
- `MGET`, `MSET`
- `INCR`, `DECR`, `INCRBY`, `DECRBY`
- `TYPE`, `SCAN`
- Commandes de handshake : `PING`, `HELLO`, `CLIENT`, `QUIT`, `AUTH`, `INFO`, `DBSIZE`

**Non supporté v1 :** structures complexes (listes, sets, hashes, streams, pub/sub, scripts Lua, transactions). Si besoin émerge, on étend.

## Choix techniques

- **Langage** : Go 1.26+
- **Serveur RESP** : [`tidwall/redcon`](https://github.com/tidwall/redcon)
- **Client Aerospike** : [`aerospike/aerospike-client-go/v7`](https://github.com/aerospike/aerospike-client-go)
- **Config** : YAML + env overrides (via `spf13/viper` ou `knadh/koanf`)
- **Logs** : `log/slog` (stdlib)
- **Métriques** : `prometheus/client_golang`
- **Tests** : `testing` stdlib + `testify/require` + `testcontainers-go` pour les tests d'intégration

## Patterns Go appliqués

- Standard project layout (`cmd/`, `internal/`, `pkg/`)
- Interfaces étroites côté consommateur (pour mocking)
- Functional options pour la config
- Context-first (toute opération bloquante prend un `context.Context`)
- Graceful shutdown via `context.WithCancel` + `signal.NotifyContext`
- Table-driven tests
- Pas de globals, injection par constructeur

## Parcours d'implémentation

Les EPICs s'enchaînent : chacun dépend du précédent. On ne démarre EPIC N+1 que quand les US critiques de N sont vertes.

| # | EPIC | Objectif | Dépendances |
|---|---|---|---|
| 00 | [Foundation](epics/EPIC-00-foundation.md) | Repo, CI, outillage, conventions | — |
| 01 | [Aerospike Connectivity](epics/EPIC-01-aerospike-connectivity.md) | Connexion Aero, config, key mapping | 00 |
| 02 | [RESP Server Core](epics/EPIC-02-resp-server-core.md) | Listener TCP, handshake Redis | 00 |
| 03 | [Core KV Commands](epics/EPIC-03-core-kv-commands.md) | GET/SET/EXISTS/DEL — le MVP utile | 01, 02 |
| 04 | [Observability](epics/EPIC-04-observability.md) | Logs, métriques, INFO, healthz | 03 |
| 05 | [Extended Commands](epics/EPIC-05-extended-commands.md) | TTL, MGET/MSET, INCR, SCAN | 03 |
| 06 | [Authentication & Security](epics/EPIC-06-auth-security.md) | AUTH, TLS | 02 |
| 07 | [Laravel Integration](epics/EPIC-07-laravel-integration.md) | Validation end-to-end avec phpredis | 03, 04 |
| 08 | [Production Readiness](epics/EPIC-08-production-readiness.md) | Bench, systemd, deploy, runbook | tous |

## Définition de "done" pour le projet v1

- Laravel `Cache::put()` / `Cache::get()` fonctionne avec Aerodis comme backend Redis
- Les 4 commandes critiques (`GET/SET/EXISTS/DEL`) passent un bench équivalent à 80% de la perf d'un Redis natif
- Tests d'intégration verts en CI avec un vrai Aerospike via testcontainers
- Deployable via systemd sur bare metal, avec healthcheck et métriques Prometheus exposées
- Documentation de déploiement et runbook ops
