# Checklist release v1.0.0

Le tag `v1.0.0` n'est posé qu'une fois **toutes** les cases cochées. Cocher
au fil de l'eau et garder ce document archivé après release (ne pas le
remettre à zéro pour la v1.1 — créer un nouveau fichier).

## Bloquants (must-have)

### Code & tests

- [ ] `make test` vert sur `main`
- [ ] `make test-integration` vert (Aerospike v8 testcontainers)
- [ ] `make smoke` vert (phpredis container)
- [ ] `make e2e` vert (Laravel `aerodis:smoke`)
- [ ] `make lint` sans warning
- [ ] Coverage ≥ 80 % sur `internal/commands` et `internal/aero`

### Bench

- [ ] `bench/run.sh` exécuté sur la machine de référence (bare metal /
      VM dédiée — **PAS** de runner CI partagé)
- [ ] Rapport archivé dans `bench/results/<date>/report.md`
- [ ] `GET/SET/EXISTS/DEL` ≥ 80 % du throughput Redis natif
      (cf. README.md "Done criteria for v1")

### Déploiement REDDLX

- [ ] **Phase 1 staging** : 1 semaine sans incident (cf.
      `docs/deployment-reddlx.md` §Phase 1)
- [ ] **Phase 2 prod cohabitation** : drift dual-write < 1 % vérifié via
      `scripts/dual-write-check.sh` sur 7 jours consécutifs
- [ ] **Rollback Garnet** testé en staging, < 5 min mesuré
      (`docs/deployment-reddlx.md` §Rollback rapide)

### Observabilité & ops

- [ ] Monitoring Netdata + Prometheus vert pendant 72h consécutives
      en staging (cf. `deploy/netdata/README.md`)
- [ ] Runbook (`docs/runbook.md`) testé à blanc — simuler 3 pannes :
  - [ ] Aerospike killé → recovery
  - [ ] OOM Aerodis simulé → systemd restart
  - [ ] Flood de connexions (1000 clients vs `max_connections=100`)
        → vérifier `rejected_connections`

### Sécurité

- [ ] AUTH activé en staging (`cfg.Server.Auth.Password` non vide)
- [ ] Rate limit AUTH testé (10 fails → block)
- [ ] TLS 1.3 testé en staging avec un cert légitime
- [ ] pprof désactivé (`cfg.Debug.Pprof.Enabled: false`) en prod

### Compatibilité Laravel

- [ ] 0 commande Redis critique cassée (liste établie dans
      `docs/laravel-migration.md`)
- [ ] `Cache::*`, `Session`, `Cache::lock`, `RateLimiter` exercés via
      `php artisan aerodis:smoke`
- [ ] Stratégie Queue documentée (Redis natif conservé pour Horizon —
      `docs/laravel-migration.md` §5)

### Release

- [ ] Tag `v1.0.0` créé (`git tag -a v1.0.0 -m '...'`)
- [ ] Pipeline goreleaser exécuté (`.goreleaser.yaml`)
- [ ] Binaires `linux/amd64`, `linux/arm64`, `darwin/arm64` présents
      dans la release
- [ ] `aerodis --version` retourne `1.0.0` + commit + build_date
- [ ] Checksums SHA-256 publiés (`checksums.txt`)
- [ ] Changelog auto-généré dans la release page

## Souhaitables (nice-to-have, peuvent partir en v1.0.1)

- [ ] Bench archivé pour 3 charges différentes (clients=10/50/200)
- [ ] Hardware de référence documenté dans le rapport bench
- [ ] Hot-reload SIGHUP (v1.1)
- [ ] `FLUSHDB` exposé via flag (v1.1)

---

## Sign-off

- [ ] Mainteneur : ____________________ — date : ____________
- [ ] Ops REDDLX : ____________________ — date : ____________
