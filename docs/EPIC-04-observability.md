# EPIC 04 — Observability & Operability

**Objectif** : Donner à l'opérateur tout ce qu'il faut pour savoir ce que fait Aerodis en prod : logs structurés, métriques Prometheus, endpoint de santé, commandes `INFO` et `DBSIZE` pour que les outils Redis existants (redis-cli, Netdata) fonctionnent.

**Hors scope** : alerting (c'est le job de Prometheus/Netdata/Grafana), tracing distribué (OpenTelemetry — peut être ajouté plus tard).

**Dépendances** : EPIC 03 (on veut des métriques sur des commandes qui font quelque chose).

**Definition of Done de l'EPIC** :
- `/metrics` expose des compteurs de commandes, latences, connexions actives, état Aerospike
- `/healthz` retourne 200 si Aerospike répond, 503 sinon
- `redis-cli INFO` retourne un format parseable par Netdata
- `redis-cli DBSIZE` retourne un nombre cohérent
- Les logs sont en JSON en prod, avec `trace_id` par connexion pour correlation

---

## US-04.1 — Logging structuré sur le hot path

**En tant que** opérateur
**Je veux** des logs JSON avec les champs essentiels
**Afin de** pouvoir les ingérer dans Loki/ELK sans regex horribles.

### Champs standard à chaque log de commande
- `ts` : timestamp RFC3339Nano
- `level` : info / warn / error / debug
- `conn_id` : ID numérique de la connexion
- `remote_addr` : IP:port client
- `cmd` : commande en uppercase
- `duration_ms` : durée de traitement
- `status` : `ok` / `nil` / `err`
- `err` : message d'erreur si status=err
- `key` : la clé Redis (tronquée à 128 chars si plus longue)

### Critères d'acceptation
- Wrapper `instrumentedHandler(name string, h Handler) Handler` qui :
  1. Capture `time.Now()` au début
  2. Appelle le handler
  3. Log à la fin avec les champs ci-dessus
  4. Met à jour les métriques (voir US-04.2)
- Niveau de log par commande configurable (par défaut `debug` pour pas spammer en prod)
- Pas de log sur `PING` par défaut (trop bruyant pour healthchecks)

### Notes techniques
- `slog.Logger` avec un `Handler` JSON en prod
- Attention à ne PAS logger la valeur (peut être du PII ou énorme)
- `key` passée à `slog.String` mais **après** validation que ce n'est pas du binaire pur (sinon ça flingue les logs JSON)

### Tests
- Unitaire : mock du logger (via `slog.NewJSONHandler` sur un `bytes.Buffer`), exécuter une commande, parser le JSON, vérifier les champs

---

## US-04.2 — Métriques Prometheus

**En tant que** opérateur
**Je veux** exporter des métriques au format Prometheus
**Afin de** grapher la latence et le trafic dans Grafana/Netdata.

### Métriques cibles

| Nom | Type | Labels | Description |
|---|---|---|---|
| `aerodis_commands_total` | counter | `command`, `status` | nb de commandes exécutées |
| `aerodis_command_duration_seconds` | histogram | `command` | latence handler |
| `aerodis_aerospike_operations_total` | counter | `op`, `status` | nb d'opérations Aerospike |
| `aerodis_aerospike_operation_duration_seconds` | histogram | `op` | latence Aerospike |
| `aerodis_connections_active` | gauge | — | connexions ouvertes |
| `aerodis_connections_total` | counter | — | connexions acceptées depuis start |
| `aerodis_aerospike_up` | gauge | — | 1 si Aero joignable |
| `aerodis_build_info` | gauge | `version`, `go_version` | constante 1 (metadata) |
| `aerodis_unknown_commands_total` | counter | `command` | commandes non supportées reçues |

### Critères d'acceptation
- Package `internal/metrics` qui initialise tous les metrics via `prometheus.NewRegistry()`
- Serveur HTTP séparé sur `cfg.Metrics.Bind:cfg.Metrics.Port` qui expose `/metrics` avec `promhttp.HandlerFor`
- Désactivable via `cfg.Metrics.Enabled: false`
- Les buckets de l'histogramme latence : `[0.0001, 0.0005, 0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1]` (adaptés à du Redis-like sub-ms à quelques ms)

### Tests
- Unitaire : scraper `/metrics` après quelques commandes, parser la sortie, vérifier la présence des métriques
- Vérifier que les labels sont bien renseignés (pas de "unknown" parasite)

---

## US-04.3 — Endpoint `/healthz`

**En tant que** systemd / load balancer
**Je veux** un endpoint HTTP qui indique la santé du service
**Afin de** décider quand redémarrer ou router le trafic.

### Comportement
- `GET /healthz` :
  - 200 OK + body `ok` si Aerospike répond au ping dans les 500ms
  - 503 + body `aerospike unreachable` sinon
- `GET /healthz/live` : toujours 200 si le process tourne (liveness)
- `GET /healthz/ready` : 200 si Aerospike joignable (readiness)

### Critères d'acceptation
- Exposé sur le même serveur HTTP que `/metrics` (ou séparé si `cfg.Health.Port` différent)
- Timeout interne court — pas question que healthz bloque 5s
- Cache court du statut (1s) pour éviter de matraquer Aerospike si le LB check toutes les ms

### Tests
- Intégration : Aerospike up → 200 ; Aerospike down (stop container) → 503 en moins de 2s

---

## US-04.4 — Commande INFO

**En tant que** outil de monitoring (Netdata, redis-cli)
**Je veux** un `INFO` minimal qui ressemble à celui de Redis
**Afin de** réutiliser les dashboards existants.

### Sections à exposer

```
# Server
redis_version:7.4.0-aerodis
redis_mode:standalone
os:Linux
arch_bits:64
process_id:<pid>
run_id:<uuid généré au démarrage>
tcp_port:6379
uptime_in_seconds:<...>
uptime_in_days:<...>

# Clients
connected_clients:<gauge>
maxclients:<from config>

# Memory
used_memory:<process RSS>
used_memory_human:<formatted>

# Stats
total_connections_received:<counter>
total_commands_processed:<counter>
instantaneous_ops_per_sec:<rate calculé>
rejected_connections:0

# Replication
role:master
connected_slaves:0

# CPU
used_cpu_sys:<...>
used_cpu_user:<...>

# Keyspace
db0:keys=<from DBSIZE>,expires=0,avg_ttl=0
```

### Critères d'acceptation
- Support de `INFO` (toutes sections) et `INFO <section>` (une section)
- Format exact : bulk string avec sections séparées par `\r\n\r\n`
- Les valeurs sont calculées à la demande, pas en cache (suffisamment léger)
- Documentation interne listant ce qui est "réel" vs "stubé" (ex: `connected_slaves:0` toujours)

### Tests
- Unitaire : parser le retour, vérifier la présence des sections clés
- Intégration : `redis-cli INFO server` retourne quelque chose de parseable

### Notes
- Netdata utilise principalement `INFO` pour son module Redis — cibler cette compat en priorité
- `redis_version` annoncé 7.x.x pour que les clients activent les features modernes (RESP3, etc.)

---

## US-04.5 — Commande DBSIZE

**En tant que** opérateur
**Je veux** `DBSIZE` pour savoir combien de clés sont stockées
**Afin d'** avoir un chiffre rapide en CLI.

### Options d'implémentation

**Option A — simple mais coûteux** : `INFO` sur Aerospike retourne `objects` par namespace. On le parse et on retourne la valeur. **Problème** : ça compte toutes les clés du namespace, pas juste celles dans les sets gérés par Aerodis.

**Option B — précis** : compter par set via `INFO sets/<namespace>/<set>`. Somme sur tous les sets connus. Plus précis, plus cher.

**Option C — approximatif** : garder un compteur interne incrémenté/décrémenté sur SET/DEL. Rapide mais dérive avec le temps (expirations TTL non tracées, writes hors Aerodis).

### Décision
- v1 : **Option A** (simple, rapide), avec doc claire que c'est le total du namespace
- v1.1 : **Option B** si besoin de précision

### Critères d'acceptation
- Appel à `aerospike.Client.RequestInfo()` avec la commande `namespace/<ns>`
- Parse du champ `objects`
- Timeout court (200ms)
- Erreur Aero → retour `ERR` côté RESP

### Tests
- Intégration : insérer 100 clés, DBSIZE ≥ 100
- Vérifier que le nombre retourné est int64 valide en RESP

---

## US-04.6 — Commande CONFIG GET (minimale)

**En tant que** outil de monitoring ou driver Laravel
**Je veux** que `CONFIG GET maxmemory` et similaires ne crashent pas
**Afin de** supporter des clients qui sniffent la config.

### Critères d'acceptation
- Support de `CONFIG GET <pattern>` avec un dictionnaire hardcodé de valeurs raisonnables :
  - `maxmemory` : "0"
  - `maxmemory-policy` : "noeviction"
  - `timeout` : "0"
  - `tcp-keepalive` : "300"
  - `save` : ""
- `CONFIG SET` → `ERR CONFIG SET is not supported`
- `CONFIG RESETSTAT` → `+OK` (no-op)

### Tests
- `CONFIG GET *` retourne toutes les clés hardcodées
- `CONFIG GET maxmemory` retourne une array de 2 éléments
- `CONFIG SET anything` retourne une erreur

### Notes
- Certains drivers (dont phpredis dans certaines versions) appellent `CONFIG GET` au handshake. Retourner quelque chose plutôt que `ERR unknown command` évite des warns côté client.
