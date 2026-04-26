# Feuille de route

Suivi d'avancement des EPICs et User Stories. Les specs détaillées sont dans `docs/EPIC-*.md`.

Légende : `[x]` terminé · `[~]` en cours · `[ ]` à faire.

Dernière mise à jour : 2026-04-26 (EPIC-07).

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

## EPIC 02 — RESP Server Core [x]

- [x] US-02.1 — Listener TCP + cycle de vie (drain WaitGroup, logs listening/shutdown)
- [x] US-02.2 — Registry + dispatcher (Conn interface, recover, hooks `OnDispatch`/`OnUnknown`)
- [x] US-02.3 — `PING` / `PING msg`
- [x] US-02.4 — `HELLO` négociation RESP2/RESP3, `NOPROTO` sur version inconnue, AUTH/SETNAME tolérés
- [x] US-02.5 — `CLIENT` SETNAME/GETNAME/ID/SETINFO/NO-EVICT/LIST/GETREDIR
- [x] US-02.6 — `QUIT` ferme proprement
- [x] US-02.7 — Unknown command : `ERR unknown command 'X', with args beginning with: 'a' 'b'`
- [x] US-02.8 — Tests d'intégration go-redis/v9 (handshake + 50 clients concurrents + IDs uniques)

**Definition of Done EPIC**
- [x] `make test` vert
- [x] `make test-integration` vert (sans Aerospike pour les tests RESP — les handlers Meta n'y touchent pas)
- [x] HELLO 3 → Map RESP3 (`%7\r\n` + 7 paires) ; HELLO 2 → Array de 14 entrées
- [x] Drain : commandes en vol terminent leur réponse avant fermeture forcée

**Notes**
- Redcon n'expose pas RESP3 natif — `Conn.WriteMap(n)` écrit l'en-tête `%n\r\n` via `WriteRaw`. Le handler enchaîne ensuite les paires.
- Ordre du shutdown : `ctx.Done()` → wait `activeHandlers` (drain) → `srv.Close()`. Inverser ferait couper les réponses en vol (test `TestServer_GracefulShutdown_DrainsInflight` couvre ce cas).
- Registry tourne avec hooks (`OnDispatch`/`OnUnknown`) prêts pour les métriques EPIC 04 — pas encore branchés.
- `go-redis/v9` n'expose pas `ClientSetName` publiquement ; les tests passent par `client.Do(ctx, "CLIENT", "SETNAME", …)`.

## EPIC 03 — Core KV Commands [x]

- [x] US-03.1 — Sérialisation valeurs (bin `v` BYTES, `ErrInvalidRecord`)
- [x] US-03.2 — `GET key`
- [x] US-03.3 — `SET key value`
- [x] US-03.4 — Options TTL `EX`/`PX`/`EXAT`/`PXAT`/`KEEPTTL`
- [x] US-03.5 — Options `NX`/`XX` (échec → nil bulk, pas erreur)
- [x] US-03.6 — `EXISTS key [key …]` via `BatchExists` Aerospike
- [x] US-03.7 — `DEL key [key …]` parallèle via goroutines
- [x] US-03.8 — Smoke phpredis end-to-end (`make smoke`)

**Definition of Done EPIC**
- [x] `make test` vert, coverage `internal/commands/` à 85.5% (> 85%)
- [x] `make test-integration` vert (`test/integration/kv` end-to-end : aerospike + aerodis + go-redis)
- [x] `make smoke` vert (vrai client phpredis dans un container PHP 8.3)

**Notes**
- `SETNX` legacy implémenté en alias (go-redis v9 l'envoie quand expiration=0).
- `KEEPTTL` implique `UPDATE_ONLY` côté Aerodis : Aerospike `TTLDontUpdate` n'est valide qu'à la mise à jour. Combiner `KEEPTTL`+`NX` retourne donc `ERR syntax error`.
- `EXAT`/`PXAT` sont convertis en TTL relatif au moment du SET ; un epoch dans le passé renvoie `ERR invalid expire time in 'set' command`.
- `test/integration/aerohelper/` extrait du démarrage Aerospike pour partage entre packages d'intégration (utilisé par `aero/` et `kv/`).

## EPIC 04 — Observability [x]

- [x] US-04.1 — Logging structuré sur le hot path (`commands.Wrapper` + `capturingConn`)
- [x] US-04.2 — Métriques Prometheus (`internal/metrics`, scrape `/metrics`)
- [x] US-04.3 — `/healthz`, `/healthz/live`, `/healthz/ready` avec cache 1s
- [x] US-04.4 — `INFO` (toutes sections + filtre par section)
- [x] US-04.5 — `DBSIZE` via `aerospike.Client.RequestInfo("namespace/<ns>")`
- [x] US-04.6 — `CONFIG GET/SET/RESETSTAT` (dictionnaire hardcodé + glob)

**Definition of Done EPIC**
- [x] `make test` vert ; `internal/httpapi`, `internal/commands` et `internal/metrics` couverts
- [x] `make test-integration` vert : INFO/DBSIZE/CONFIG vérifiés bout-en-bout via go-redis
- [x] Logs en JSON par défaut en prod, format `text` disponible
- [x] Métriques exposées : `aerodis_commands_total`, `aerodis_command_duration_seconds`, `aerodis_aerospike_operations_total`, `aerodis_aerospike_operation_duration_seconds`, `aerodis_connections_active`, `aerodis_connections_total`, `aerodis_aerospike_up`, `aerodis_build_info`, `aerodis_unknown_commands_total`

**Notes**
- `internal/metrics` détient le registre commun. `aerodis_aerospike_up` reste défini dans `internal/aero` (importer `metrics` créerait une dépendance circulaire avec le décorateur) ; `aero.RegisterMetrics(metrics.Registry())` enregistre la gauge sur le même registre.
- `metrics.WrapAero` instrumente toutes les opérations Aerospike sans modifier `aero.Client`. Status `ok` / `missing` (ErrKeyNotFound/ErrKeyExists, attendus pour GET absent/NX) / `err`.
- `Wrapper` est posé via `Registry.SetWrapper` AVANT les Register : tous les handlers en bénéficient automatiquement.
- `capturingConn` mémorise le premier write pour catégoriser le status (ok/nil/err) ; `WriteError` capture aussi le message pour le log.
- `Stats` (atomic counters) complète les histogrammes Prometheus là où INFO a besoin de valeurs lisibles (`total_connections_received`, `total_commands_processed`, `rejected_connections`).
- PING est silencieux par défaut côté logs (sinon les sondes healthcheck inondent les logs).

## EPIC 05 — Extended Commands [x]

- [x] US-05.1 — `TTL` / `PTTL` via `aero.GetHeader`
- [x] US-05.2 — `EXPIRE` / `PEXPIRE` / `EXPIREAT` / `PEXPIREAT` (TTL ≤ 0 → DEL)
- [x] US-05.3 — `PERSIST` (lit le header pour distinguer 0/1)
- [x] US-05.4 — `MGET` via `aero.GetMulti` (`BatchGet`)
- [x] US-05.5 — `MSET` parallèle (non atomique entre clés, documenté)
- [x] US-05.6 — `SETEX` / `PSETEX` / `GETSET` (Operate atomique Get+Put)
- [x] US-05.7 — `INCR` / `DECR` / `INCRBY` / `DECRBY` (CAS générationnelle, retry max 3, KEEPTTL)
- [x] US-05.8 — `TYPE` (string / none)
- [x] US-05.9 — `SCAN` v1 single-shot, glob MATCH côté Aerodis, max 10 000 clés
- [x] US-05.10 — `GETEX` (Get + Touch), `GETDEL` (Get + Delete séquentiels)

**Definition of Done EPIC**
- [x] `make test` vert (handlers couverts par mock + table-driven)
- [x] `make test-integration` vert : tous les nouveaux handlers vérifiés via go-redis sur un vrai Aerospike
- [x] `make smoke` vert : 29 assertions phpredis, dont TTL/EXPIRE/PERSIST/MGET/MSET/INCR/SCAN
- [x] CAS atomique vérifié sur `INCR` (retry sur `ErrGenerationMismatch`)

**Notes**
- `aero.WriteOptions.ExpectGeneration > 0` active `GenerationPolicy = EXPECT_GEN_EQUAL` côté Aerospike. Utilisé exclusivement par INCR/DECR ; renvoie `ErrGenerationMismatch` sur conflit.
- `WritePolicy.SendKey = true` activé pour TOUS les writes : prérequis pour que `SCAN` puisse retourner les clés Redis (sans ça, Aerospike ne stocke que le digest).
- Aerospike v8 : `Recordset.Records()` est désormais un `iter.Seq2[*Record, Error]` (au lieu d'un channel). `ScanKeys` itère via `for rec, err := range rs.Records()`.
- SCAN v1 : single-shot (un appel renvoie tout, curseur 0). Scanne uniquement le **fallback set** (`kv`) du namespace ; le streaming + scan multi-set arrivent en v1.1.
- INCR/DECR boucle CAS : Get → parse int64 → Put avec génération. Sur `ErrKeyNotFound` après Get, tentative de `OnlyCreate` avec `delta` comme valeur initiale ; race possible relancée dans la boucle. Max 3 tentatives.
- `GETDEL` non atomique en v1 : Get + Delete séquentiels (Aerospike n'a pas de `DeleteOp` dans `Operate`). Race tolérée (pertinente surtout pour le pattern cache `Cache::pull()`).
- `KEEPTTL` lors d'un INCR : on conserve la TTL existante de la clé (sinon chaque INCR la réinitialiserait, divergeant de Redis).

## EPIC 06 — Authentication & Security [x]

- [x] US-06.1 — `AUTH` (single password, comparaison `subtle.ConstantTimeCompare`)
- [x] US-06.2 — Garde `requireAuth` sur le Registry, whitelist PING/AUTH/HELLO/QUIT/COMMAND/RESET, bypass total quand password vide
- [x] US-06.3 — `HELLO AUTH user pwd` réutilise la logique d'auth (un seul round-trip côté go-redis)
- [x] US-06.4 — TLS optionnel (`tls.Listen`), TLS 1.3 par défaut, mTLS si `client_ca_file` non vide
- [x] US-06.5 — Rate limit AUTH par IP (sliding window, blocage configurable)

**Definition of Done EPIC**
- [x] `make test` vert (`internal/commands/auth_test.go`, `internal/resp/tls_test.go`, configs étendus)
- [x] `make test-integration` vert sur `test/integration/resp/auth_test.go` (AUTH ON/OFF, NOAUTH avant auth, PING en whitelist, TLS self-signed via go-redis)
- [x] go-redis `Options{Password}` se connecte en un round-trip (HELLO AUTH)

**Notes**
- L'état d'auth est porté par `ConnState.authenticated` ; la garde est un wrapper chaîné sur le `Wrapper` d'instrumentation : `NOAUTH` reste donc vu par les logs/métriques (status `err`).
- `commands.RequireAuth(registry, password)` est posé AVANT les Register pour que toutes les commandes hors whitelist en bénéficient. Si `password == ""`, la garde est un no-op (mode dev).
- Rate limiter en mémoire (map keyée par IP, sliding window naïve) — pas de persistance, reset au restart accepté pour la v1.
- TLS : `resp.BuildTLSConfig` + `resp.Listen` ; le `Listener` créé est passé à `resp.Server.Listener` (champ déjà existant depuis EPIC 02). Pas de hot reload des certs en v1 (restart requis ; à noter dans le runbook EPIC 08).
- HELLO AUTH valide le password via le même `verifyPassword` que la commande AUTH ; sans `Auth` câblée (tests Meta isolés), HELLO AUTH reste toléré sans validation pour rétrocompat.

## EPIC 07 — Laravel Integration [x]

- [x] US-07.1 — Docker Compose E2E (`test/e2e/docker-compose.yaml`, target `make e2e`)
- [x] US-07.2 — Tests `Cache::*` via phpredis (`test/e2e/php/phpredis_cache_test.php`)
- [x] US-07.3 — Projet Laravel + commande `php artisan aerodis:smoke` (Cache, Session, Lock, RateLimiter)
- [x] US-07.4 — Test de charge applicatif (`test/load/scenario.php` + README)
- [x] US-07.5 — Documentation migration (`docs/laravel-migration.md`)

**Definition of Done EPIC**
- [x] `Cache::put/get/has/forget/many/putMany/pull/increment/decrement/remember` couverts par `aerodis:smoke`
- [x] `Cache::lock()` (SET NX EX) couvert
- [x] `Session` driver `redis` exercé via store cloné (simulation 2 requêtes)
- [x] `RateLimiter::attempt` (5 OK / 6e KO) couvert
- [x] `make e2e` reproductible (Aerospike + Aerodis + PHP/Laravel via docker-compose)

**Notes**
- `test/e2e/laravel-app/` est rempli au premier run par `composer create-project laravel/laravel .` ; le repo ne versionne que `.gitkeep` + `.gitignore`. Le patch overlay `test/e2e/php/laravel-patch/` ajoute la commande `aerodis:smoke` (auto-discovery Laravel 11+).
- Hors scope EPIC-07 : Laravel **Queue** (BRPOP/LPUSH/ZADD non couverts en v1) — garder un Redis natif pour Horizon. Stratégie mixte documentée dans `docs/laravel-migration.md` §5.
- Le test de charge `scenario.php` est piloté par env (`WORKERS`, `DURATION`, `ID_POOL`) ; sortie inclut p50/p95/p99 latence par commande. Baseline matériel à publier après premier run sur la machine de référence.

## EPIC 08 — Production Readiness [~]

Code & artefacts livrés ; les cases « validation terrain » (1 semaine staging,
bench chiffré sur la machine de référence, simulations de panne) restent à
cocher au moment de la release `v1.0.0`.

- [x] US-08.1 — Pipeline release goreleaser (`.goreleaser.yaml`, `--version`, ldflags)
- [x] US-08.2 — Unité systemd `Type=notify` + `deploy/install.sh` + sd_notify natif
- [x] US-08.3 — Bench `bench/run.sh` (Aerospike + Aerodis + Redis + redis-benchmark)
- [x] US-08.4 — Stratégie REDDLX (`docs/deployment-reddlx.md`, `scripts/dual-write-check.sh`)
- [x] US-08.5 — Runbook ops (`docs/runbook.md`)
- [x] US-08.6 — Endpoint pprof gardé par `cfg.Debug.Pprof.Enabled` (off par défaut)
- [x] US-08.7 — Intégration Netdata (`deploy/netdata/redis.conf` + README, deux chemins)
- [x] US-08.8 — Checklist release (`docs/v1-release-checklist.md`)

**Definition of Done EPIC**
- [x] Binaire reproductible via goreleaser (multi-arch + checksums + changelog)
- [x] Unité systemd fonctionnelle (`READY=1` natif, hardening exec systemd)
- [x] Runbook qui couvre les incidents typiques + actions standard
- [ ] Bench chiffré vs Redis natif documenté (nécessite la machine de référence — cf. checklist v1)
- [ ] Déployé en staging REDDLX et validé 1 semaine sans régression

**Notes**
- `internal/server/sdnotify.go` envoie `READY=1` / `STOPPING=1` en parlant directement au `NOTIFY_SOCKET` — évite la dépendance à `coreos/go-systemd` (no-op silencieux hors systemd).
- `Version`, `Commit`, `BuildDate` injectés via `-ldflags` ciblent `internal/server` ; goreleaser et `.gitlab-ci.yml` partagent le même mapping. `aerodis --version` est l'invariant de vérification.
- pprof partage le mux `/metrics` (même bind = `127.0.0.1` par défaut) ; URL `/debug/pprof/*`. Bind public ⇒ ne JAMAIS activer pprof (avertissement posé dans la config d'exemple et dans le runbook).
- `make bench` enchaîne `bench/run.sh` ; le rapport markdown sort en `bench/results/<date>/report.md`. Non-bloquant en CI (hardware stable requis).
- `scripts/dual-write-check.sh` exit non-zéro uniquement sur `DIFFER` (valeur), pas sur `MISSING`/`TTL_DIFFER` qui peuvent venir d'expirations naturelles pendant le scan — utilisable en cron de surveillance.
- La checklist `docs/v1-release-checklist.md` est gardée hors `README` (signée à la release, archivée ensuite ; ne pas réutiliser pour v1.1).
