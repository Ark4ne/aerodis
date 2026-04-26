# Aerodis

**Pont RESP3 → Aerospike, écrit en Go.**

Aerodis expose un cluster Aerospike via le protocole Redis (RESP3). N'importe quel client Redis (phpredis, predis, go-redis, node-redis, ioredis, redis-cli…) lit et écrit dans Aerospike sans extension native ni driver spécifique.

> Cas d'usage typique : remplacer un Redis utilisé comme cache/session/rate-limiter par un Aerospike persistant, sans toucher au code applicatif.

```
Application (PHP/Laravel, Node, Go, …)
    │  RESP3 sur TCP (port 6379)
    ▼
Aerodis  ──►  Aerospike (namespace device-backed, durable)
```

## Sommaire

- [Démarrage rapide (Docker)](#démarrage-rapide-docker)
- [Image Docker officielle](#image-docker-officielle)
- [Configuration](#configuration)
- [Variables d'environnement](#variables-denvironnement)
- [Commandes Redis supportées](#commandes-redis-supportées)
- [Mapping des clés Redis → Aerospike](#mapping-des-clés-redis--aerospike)
- [Authentification & TLS](#authentification--tls)
- [Observabilité](#observabilité)
- [Exemples clients](#exemples-clients)
- [Limites connues](#limites-connues)

## Démarrage rapide (Docker)

Le mode d'installation recommandé est un service container dans votre `compose.yml`. Aucun build local n'est requis : l'image est publiée sur GHCR à chaque push de `main` et à chaque tag `vX.Y.Z`.

```yaml
# compose.yml
services:
  aerospike:
    image: aerospike/aerospike-server:latest
    ports:
      - "3000:3000"
    healthcheck:
      test: ["CMD", "asinfo", "-v", "build"]
      interval: 5s
      timeout: 3s
      retries: 10

  aerodis:
    image: ghcr.io/ark4ne/aerodis:latest
    depends_on:
      aerospike:
        condition: service_healthy
    ports:
      - "6379:6379"   # RESP (clients Redis)
      - "9121:9121"   # Prometheus + healthz
    environment:
      AERODIS_AEROSPIKE_HOSTS: "aerospike:3000"
      AERODIS_AEROSPIKE_NAMESPACE: "test"
      AERODIS_AEROSPIKE_DEFAULT_SET: "kv"
      AERODIS_KEYMAP_STRATEGY: "prefix_split"
      AERODIS_LOGGING_FORMAT: "json"
      AERODIS_METRICS_BIND: "0.0.0.0"
```

```bash
docker compose up -d
redis-cli -p 6379 PING        # → PONG
redis-cli -p 6379 SET foo bar # → OK
redis-cli -p 6379 GET foo     # → "bar"
curl localhost:9121/healthz   # → ok
curl localhost:9121/metrics   # → exposition Prometheus
```

## Image Docker officielle

| Registry | Tag | Description |
|---|---|---|
| `ghcr.io/ark4ne/aerodis:latest` | rolling | dernier `main` |
| `ghcr.io/ark4ne/aerodis:vX.Y.Z` | release | version stable taggée |
| `ghcr.io/ark4ne/aerodis:vX.Y` | release | mineure rolling |
| `ghcr.io/ark4ne/aerodis:sha-<short>` | immuable | commit précis |

L'image est multi-arch (`linux/amd64`, `linux/arm64`), construite sur `distroless`, en utilisateur non-root, ~15 Mo. L'`ENTRYPOINT` est `/usr/local/bin/aerodis` ; la commande par défaut charge `/etc/aerodis/aerodis.yaml`.

Build local (optionnel) :

```bash
docker build -t aerodis:dev .
```

## Configuration

Aerodis cherche son fichier de config dans cet ordre :

1. `--config <chemin>` (flag CLI)
2. `/etc/aerodis/aerodis.yaml`
3. `./configs/aerodis.yaml`

Toute valeur YAML peut être surchargée par variable d'environnement préfixée `AERODIS_` (voir tableau plus bas). C'est la méthode privilégiée en container — l'image embarque déjà un `aerodis.yaml` par défaut.

Pour fournir un YAML custom au container, montez-le sur `/etc/aerodis/aerodis.yaml` :

```yaml
services:
  aerodis:
    image: ghcr.io/ark4ne/aerodis:latest
    volumes:
      - ./aerodis.yaml:/etc/aerodis/aerodis.yaml:ro
```

Un exemple commenté est disponible dans [`configs/aerodis.example.yaml`](configs/aerodis.example.yaml).

### Structure YAML

```yaml
server:
  bind: "0.0.0.0"
  port: 6379
  max_connections: 10000
  read_timeout: 5s
  write_timeout: 5s
  shutdown_timeout: 30s
  auth:
    password: ""              # vide = mode dev (pas d'AUTH requis)
    rate_limit:
      max_attempts: 10
      window: 1m
      block_duration: 1m
  tls:
    enabled: false
    cert_file: ""
    key_file: ""
    client_ca_file: ""        # mTLS si renseigné
    min_version: "1.3"

aerospike:
  hosts:
    - host: "aerospike"
      port: 3000
  namespace: "test"
  default_set: "kv"
  auth:
    user: ""
    password: ""
  timeouts:
    connect: 1s
    read: 500ms
    write: 500ms
  pool:
    max_connections_per_node: 300
    min_connections_per_node: 10

keymap:
  strategy: "prefix_split"    # "flat" | "prefix_split"
  separator: ":"
  fallback_set: "kv"
  # allowed_sets: ["post", "user"]   # optionnel

logging:
  level: "info"               # debug | info | warn | error
  format: "json"              # text | json

metrics:
  enabled: true
  bind: "0.0.0.0"             # en container ; 127.0.0.1 sur bare metal
  port: 9121

debug:
  pprof:
    enabled: false
```

## Variables d'environnement

Tout est surchargeable. Préfixe : `AERODIS_`.

| Variable | Cible YAML | Exemple |
|---|---|---|
| `AERODIS_SERVER_BIND` | `server.bind` | `0.0.0.0` |
| `AERODIS_SERVER_PORT` | `server.port` | `6379` |
| `AERODIS_SERVER_MAX_CONNECTIONS` | `server.max_connections` | `10000` |
| `AERODIS_SERVER_READ_TIMEOUT` | `server.read_timeout` | `5s` |
| `AERODIS_SERVER_WRITE_TIMEOUT` | `server.write_timeout` | `5s` |
| `AERODIS_SERVER_SHUTDOWN_TIMEOUT` | `server.shutdown_timeout` | `30s` |
| `AERODIS_SERVER_AUTH_PASSWORD` | `server.auth.password` | `s3cret` |
| `AERODIS_SERVER_AUTH_RATE_LIMIT_MAX_ATTEMPTS` | `server.auth.rate_limit.max_attempts` | `10` |
| `AERODIS_SERVER_AUTH_RATE_LIMIT_WINDOW` | `server.auth.rate_limit.window` | `1m` |
| `AERODIS_SERVER_AUTH_RATE_LIMIT_BLOCK_DURATION` | `server.auth.rate_limit.block_duration` | `1m` |
| `AERODIS_SERVER_TLS_ENABLED` | `server.tls.enabled` | `true` |
| `AERODIS_SERVER_TLS_CERT_FILE` | `server.tls.cert_file` | `/etc/aerodis/tls/cert.pem` |
| `AERODIS_SERVER_TLS_KEY_FILE` | `server.tls.key_file` | `/etc/aerodis/tls/key.pem` |
| `AERODIS_SERVER_TLS_CLIENT_CA_FILE` | `server.tls.client_ca_file` | `/etc/aerodis/tls/ca.pem` |
| `AERODIS_SERVER_TLS_MIN_VERSION` | `server.tls.min_version` | `1.3` |
| `AERODIS_AEROSPIKE_HOSTS` | `aerospike.hosts` | `node1:3000,node2:3000` |
| `AERODIS_AEROSPIKE_NAMESPACE` | `aerospike.namespace` | `test` |
| `AERODIS_AEROSPIKE_DEFAULT_SET` | `aerospike.default_set` | `kv` |
| `AERODIS_AEROSPIKE_USER` | `aerospike.auth.user` | `aerodis` |
| `AERODIS_AEROSPIKE_PASSWORD` | `aerospike.auth.password` | `s3cret` |
| `AERODIS_AEROSPIKE_CONNECT_TIMEOUT` | `aerospike.timeouts.connect` | `1s` |
| `AERODIS_AEROSPIKE_READ_TIMEOUT` | `aerospike.timeouts.read` | `500ms` |
| `AERODIS_AEROSPIKE_WRITE_TIMEOUT` | `aerospike.timeouts.write` | `500ms` |
| `AERODIS_AEROSPIKE_MAX_CONNS` | `aerospike.pool.max_connections_per_node` | `300` |
| `AERODIS_AEROSPIKE_MIN_CONNS` | `aerospike.pool.min_connections_per_node` | `10` |
| `AERODIS_KEYMAP_STRATEGY` | `keymap.strategy` | `prefix_split` |
| `AERODIS_KEYMAP_SEPARATOR` | `keymap.separator` | `:` |
| `AERODIS_KEYMAP_FALLBACK_SET` | `keymap.fallback_set` | `kv` |
| `AERODIS_LOGGING_LEVEL` | `logging.level` | `info` |
| `AERODIS_LOGGING_FORMAT` | `logging.format` | `json` |
| `AERODIS_METRICS_ENABLED` | `metrics.enabled` | `true` |
| `AERODIS_METRICS_BIND` | `metrics.bind` | `0.0.0.0` |
| `AERODIS_METRICS_PORT` | `metrics.port` | `9121` |
| `AERODIS_DEBUG_PPROF_ENABLED` | `debug.pprof.enabled` | `false` |

## Commandes Redis supportées

Aerodis cible un sous-ensemble **strictement KV** du protocole Redis. Tout ce qui n'est pas listé ci-dessous renvoie `ERR unknown command`.

### Lecture / écriture clé/valeur

| Commande | Notes |
|---|---|
| `GET key` | renvoie la valeur ou `nil` |
| `SET key value [EX s\|PX ms\|EXAT ts\|PXAT tsms\|KEEPTTL] [NX\|XX]` | options TTL et conditions complètes |
| `SETNX key value` | alias historique `SET … NX` |
| `SETEX key seconds value` | équivalent `SET … EX` |
| `PSETEX key millis value` | équivalent `SET … PX` |
| `GETSET key value` | retourne ancienne valeur, écrit la nouvelle |
| `GETEX key [EX\|PX\|EXAT\|PXAT\|PERSIST]` | lit + manipule le TTL |
| `GETDEL key` | lit + supprime atomiquement |
| `EXISTS key [key …]` | multi-key, retourne le nombre trouvé |
| `DEL key [key …]` | multi-key parallélisé |
| `MGET key [key …]` | batch read côté Aerospike |
| `MSET key value [key value …]` | écriture multiple |

### TTL

| Commande | Notes |
|---|---|
| `TTL key` | secondes ; `-2` si absente, `-1` si pas de TTL |
| `PTTL key` | millisecondes |
| `EXPIRE key seconds` | TTL relatif |
| `PEXPIRE key millis` | idem en ms |
| `EXPIREAT key unix-ts` | TTL absolu |
| `PEXPIREAT key unix-ts-ms` | idem en ms |
| `PERSIST key` | retire le TTL |

### Compteurs (CAS via génération Aerospike)

| Commande | Notes |
|---|---|
| `INCR key` | retry max 3× sur conflit de génération |
| `DECR key` | idem |
| `INCRBY key increment` | accepte négatifs |
| `DECRBY key decrement` | idem |

### Introspection

| Commande | Notes |
|---|---|
| `TYPE key` | retourne `string` ou `none` (v1 ne stocke que des strings) |
| `SCAN cursor [MATCH pattern] [COUNT n] [TYPE t]` | single-shot v1 sur le `fallback_set` ; renvoie cursor `0` |
| `DBSIZE` | nombre d'objets dans le namespace |
| `INFO [section]` | sections `server`, `clients`, `memory`, `stats`, `replication`, `keyspace` |

### Handshake & gestion de connexion

| Commande | Notes |
|---|---|
| `PING [msg]` / `PONG` | |
| `HELLO [proto] [AUTH user pass] [SETNAME name]` | RESP2/RESP3 négociés |
| `AUTH [user] password` | rate-limited par IP (cf. config) |
| `CLIENT ID\|GETNAME\|SETNAME\|LIST\|NO-EVICT\|REPLY` | |
| `QUIT` | ferme proprement la connexion |
| `COMMAND [DOCS\|INFO\|COUNT]` | |
| `CONFIG GET\|SET\|RESETSTAT` | sous-ensemble compatible clients |

## Mapping des clés Redis → Aerospike

Le mapping est piloté par `keymap.strategy` :

- **`flat`** : toutes les clés vont dans `(namespace, fallback_set, key)`. Simple, prédictible, mais pas de partitionnement par type côté Aerospike.
- **`prefix_split`** (défaut) : `post:12345` → `(namespace, "post", "12345")`. Le préfixe avant le séparateur (`:` par défaut) devient le `set`. Si `allowed_sets` est défini, seuls ces préfixes sont promus en sets ; les autres tombent dans `fallback_set`. Permet d'utiliser les outils Aerospike (truncate par set, secondary index par set, etc.).

La valeur est stockée dans un bin unique nommé `v`. Les TTL Redis sont mappés sur le TTL natif Aerospike.

## Authentification & TLS

- `server.auth.password` vide → mode dev, aucun `AUTH` requis. Sinon, toute commande hors handshake exige `AUTH` (réponse `NOAUTH` sinon).
- Comparaison en temps constant (`subtle.ConstantTimeCompare`).
- Rate-limiter par IP en fenêtre glissante : après `max_attempts` échecs dans `window`, l'IP est bloquée `block_duration`.
- TLS 1.3 par défaut, `min_version: "1.2"` possible. mTLS activé en renseignant `client_ca_file`.
- Hot-reload des certificats non géré en v1 → redémarrer le container après rotation.

## Observabilité

Le bind métriques (`metrics.bind:metrics.port`, défaut `:9121`) expose :

| Endpoint | Usage |
|---|---|
| `/metrics` | exposition Prometheus (latence par commande, compteurs ok/nil/err, état Aerospike, connexions actives…) |
| `/healthz` | liveness + readiness combinés (cache 1s) |
| `/healthz/live` | process up |
| `/healthz/ready` | Aerospike joignable (`ping`) |
| `/debug/pprof/*` | uniquement si `debug.pprof.enabled: true` — **ne jamais exposer publiquement** |

Les logs sortent en JSON par défaut (`logging.format: json`) sur stdout — directement consommables par Loki, Datadog, CloudWatch, etc.

## Exemples clients

### redis-cli

```bash
redis-cli -h aerodis -p 6379 SET hello world EX 60
redis-cli -h aerodis -p 6379 GET hello
```

### PHP (phpredis / Laravel)

```php
$redis = new Redis();
$redis->connect('aerodis', 6379);
$redis->auth('s3cret');           // si server.auth.password non vide
$redis->set('cart:42', json_encode($cart), 3600);
```

Côté Laravel, configurer `config/database.php` avec `host=aerodis, port=6379` suffit pour `Cache`, `Session`, `Cache::lock` et `RateLimiter`. Voir [`docs/laravel-migration.md`](docs/laravel-migration.md) pour la migration depuis Redis et le pattern hybride pour les Queues.

### Go (go-redis/v9)

```go
rdb := redis.NewClient(&redis.Options{
    Addr:     "aerodis:6379",
    Password: "s3cret",
})
rdb.Set(ctx, "user:1", payload, time.Hour)
```

## Limites connues

- Pas de structures complexes (lists, sets, hashes, sorted sets, streams, pub/sub, scripts Lua, transactions `MULTI/EXEC`, `WATCH`).
- `SCAN` est single-shot v1 (cursor `0` retourné après le premier passage) et opère sur `fallback_set` uniquement.
- Pas de réplication Aerodis : le daemon est sans état, scalez horizontalement derrière un L4. La durabilité vient du namespace Aerospike sous-jacent.
- Hot-reload de la config et des certificats non géré → SIGTERM + redémarrage.
- Pour les workloads Queue Laravel, garder un Redis natif en parallèle (cf. doc migration).

## Pour aller plus loin

- [`ROAD.md`](ROAD.md) — état d'avancement par EPIC/US.
- [`docs/`](docs) — specs détaillées par EPIC.
- [`docs/laravel-migration.md`](docs/laravel-migration.md) — migration depuis Redis pour Laravel.
- [`CONTRIBUTING.md`](CONTRIBUTING.md) — workflow de contribution.

## Licence

MIT — voir [`LICENSE`](LICENSE).
