# Déploiement REDDLX — Aerodis en remplacement de Garnet

Procédure de bascule en quatre phases. Objectif : remplacer Garnet par Aerodis
(devant un cluster Aerospike) sans interruption visible côté Laravel.

> Hors-scope EPIC v1 : la queue Laravel reste sur Redis natif (cf.
> `docs/laravel-migration.md` §5).

## Pré-requis

- Aerospike installé et joignable depuis la machine cible (port 3000 TCP).
- Binaire Aerodis ≥ `v1.0.0` (téléchargé via release goreleaser ou compilé via
  `make build`).
- Unité systemd installée via `deploy/install.sh` (cf. EPIC-08 US-08.2).
- Netdata configuré pour scraper Aerodis (`deploy/netdata/redis.conf`,
  cf. US-08.7) ou Prometheus.
- Accès SSH à Garnet pour comparaison (`redis-cli`).

## Phase 1 — Staging (≈ 48h)

1. Installer Aerospike sur la machine de staging (bare metal).
2. Déposer Aerodis sur le port **6380** (Garnet reste sur 6379) :
   ```sh
   sed -i 's/^  port: 6379$/  port: 6380/' /etc/aerodis/aerodis.yaml
   systemctl enable --now aerodis
   ```
3. Pointer **une seule** application de test sur `tcp://staging-host:6380`.
4. Observer 48h :
   - `journalctl -u aerodis -f` (erreurs côté daemon)
   - Netdata charts `redis_*` + métriques `aerodis_*`
   - Latences applicatives (APM Laravel)

**Critère de passage** : zéro `ERR` non documenté côté logs Aerodis,
latences p99 dans la même enveloppe que Garnet.

## Phase 2 — Prod cohabitation (≈ 1 semaine)

1. Installer Aerospike puis Aerodis sur la machine de prod, port 6380.
2. **Dual-write Laravel** : configurer un second store Redis (`aerodis`) et
   chaîner les writes du store principal :
   ```php
   // config/cache.php
   'stores' => [
       'redis' => [
           'driver' => 'redis',
           'connection' => 'cache',     // Garnet, lecture canonique
       ],
       'aerodis' => [
           'driver' => 'redis',
           'connection' => 'cache_aerodis',
       ],
   ],
   ```
   Implémentation : un `CacheRepository` décorateur qui appelle `put`/`forget`
   sur les deux stores et `get` uniquement depuis `redis`. Voir
   `docs/laravel-migration.md` §3 pour le pattern complet.
3. Comparaison périodique :
   ```sh
   ./scripts/dual-write-check.sh \
       --garnet 127.0.0.1:6379 \
       --aerodis 127.0.0.1:6380 \
       --sample 1000
   ```
   Le script tire 1000 clés au hasard, compare valeurs et TTL.
4. Surveiller `DBSIZE` des deux : la divergence doit rester < 1 % sur la
   semaine (TTL inégaux + races sur les deletes).

**Critère de passage** : drift < 1 %, aucune erreur Aerodis bloquante,
saturation pool Aerospike OK (`aerodis_aerospike_operation_duration_seconds`
p99 < 5ms).

## Phase 3 — Bascule lecture (≈ 3 jours)

1. Activer un feature flag par env (ex. `CACHE_BACKEND=aerodis`) qui route
   les `get` vers Aerodis. Garder le dual-write actif.
2. Monitorer p99 latence applicative + erreurs Sentry.
3. Si stable 3 jours pleins → décider de la bascule définitive.

**Rollback** : toggle `CACHE_BACKEND=redis` et redéployer le décorateur. < 5 min.

## Phase 4 — Décommission Garnet

1. Retirer le décorateur dual-write (PR dédiée).
2. Arrêter Garnet (`systemctl stop garnet`) après 1 semaine de stabilité.
3. Conserver les data Garnet (snapshot ou volume) **30 jours** en backup.
4. Désinstaller Garnet à J+30 si aucun incident.

## Rollback rapide (< 5 minutes)

Scénario : Aerodis se met à renvoyer des erreurs en masse en phase 3.

1. Mettre `CACHE_BACKEND=redis` dans `.env` Laravel.
2. `php artisan config:cache && systemctl reload php-fpm` (ou équivalent).
3. Vérifier reprise du trafic via APM.
4. Aerodis reste up pour ne pas casser le dual-write.

Tester ce rollback **en staging** avant la phase 3 prod (cf.
checklist v1, US-08.8).

## Post-bascule

- Tag `v1.0.0` Aerodis publié via goreleaser.
- Mettre à jour `docs/runbook.md` avec l'incident-zero (s'il y en a un).
- Archiver `bench/results/<date>/report.md` produit en staging.
