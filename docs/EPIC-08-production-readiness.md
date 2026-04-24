# EPIC 08 — Production Readiness

**Objectif** : Amener Aerodis d'un prototype fonctionnel à un service prod-ready, déployable sur bare metal, monitorable, recouvrable. À la fin de cet EPIC, on peut le mettre sur le serveur REDDLX avec confiance.

**Hors scope** : haute disponibilité multi-node (si besoin plus tard : Aerospike cluster + plusieurs instances d'Aerodis derrière HAProxy).

**Dépendances** : tous les EPICs précédents.

**Definition of Done de l'EPIC** :
- Binaire release reproductible, signé, avec notes de version
- Bench chiffré vs Redis natif documenté
- Unité systemd fonctionnelle avec restart auto
- Runbook ops qui couvre les incidents typiques
- Déployé en staging REDDLX et validé 1 semaine sans régression

---

## US-08.1 — Pipeline de release

**En tant que** mainteneur
**Je veux** produire des binaires multi-arch signés
**Afin de** distribuer proprement.

### Critères d'acceptation
- Utilisation de `goreleaser` avec config `.goreleaser.yaml`
- Builds : `linux/amd64`, `linux/arm64`, optionnel `darwin/arm64` pour dev Mac
- Chaque release contient : binaire, checksums SHA-256, changelog généré des commits
- Tag Git `vX.Y.Z` → pipeline qui build, test, publie sur GitLab Releases
- Version injectée dans le binaire via `-ldflags` : `aerodis --version` affiche `version`, `commit`, `build_date`

### Tests
- Tag un `v0.1.0-test` sur une branche, vérifier que le release fonctionne
- Télécharger le binaire, vérifier `--version`

---

## US-08.2 — Unité systemd

**En tant que** opérateur bare metal
**Je veux** gérer Aerodis via systemd
**Afin de** avoir restart auto, logs journald, et gestion cycle de vie standard.

### Fichier `deploy/systemd/aerodis.service`

```ini
[Unit]
Description=Aerodis - RESP to Aerospike Bridge
Documentation=https://github.com/ark4ne/aerodis
After=network.target aerospike.service
Requires=network.target

[Service]
Type=notify
User=aerodis
Group=aerodis
ExecStart=/usr/local/bin/aerodis --config /etc/aerodis/aerodis.yaml
ExecReload=/bin/kill -HUP $MAINPID
Restart=on-failure
RestartSec=5s
LimitNOFILE=65536
StandardOutput=journal
StandardError=journal
SyslogIdentifier=aerodis

# Hardening
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=/var/log/aerodis /var/lib/aerodis
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictSUIDSGID=true
MemoryDenyWriteExecute=true

[Install]
WantedBy=multi-user.target
```

### Critères d'acceptation
- `Type=notify` : Aerodis envoie `READY=1` via `github.com/coreos/go-systemd/v22/daemon` quand le listener est prêt
- `ExecReload` rechargement : SIGHUP force le rechargement de la config (v1.1 — en v1 accepter que reload = restart)
- Script d'install `deploy/install.sh` qui crée l'user, copie le binaire, installe l'unité, copie la config d'exemple

### Tests
- Intégration manuelle : sur une VM Ubuntu 24.04, exécuter `install.sh`, `systemctl start aerodis`, vérifier `systemctl status` et `journalctl -u aerodis`

---

## US-08.3 — Benchmark vs Redis natif

**En tant que** mainteneur
**Je veux** un bench reproductible qui compare Aerodis à Redis
**Afin de** documenter le coût du bridge et détecter les régressions.

### Setup
- `bench/run.sh` qui :
  1. Lance Redis natif sur port 6379
  2. Lance Aerodis sur port 6380 devant Aerospike
  3. Exécute `redis-benchmark` contre les deux
  4. Parse les résultats et génère un rapport markdown

### Commandes à bencher
- `SET` (valeur 64 bytes, 512 bytes, 4 KB)
- `GET`
- `EXISTS`
- `DEL`
- `MSET` / `MGET` avec 10 et 100 clés
- `INCR`

### Métriques par commande
- Throughput (ops/sec)
- p50, p95, p99, p99.9 latency
- Ratio Aerodis / Redis (en % du throughput Redis)

### Critères d'acceptation
- Rapport dans `bench/results/<date>.md` avec tableau comparatif
- Graphique optionnel (via `gnuplot` ou script Python)
- Seuil d'alerte : si Aerodis < 50% de Redis sur `GET`/`SET` simples → investiguer
- Bench intégré en CI sur un job nightly (pas bloquant)

### Notes
- Résultats attendus : ~40-70% du throughput Redis sur GET/SET simples (overhead Aerospike + round-trip interne)
- Le bench doit être lancé sur du hardware stable (bare metal ou VM dédiée, pas GitHub runners partagés)

---

## US-08.4 — Stratégie de déploiement REDDLX

**En tant qu** opérateur REDDLX
**Je veux** une procédure claire pour déployer Aerodis en remplacement de Garnet
**Afin de** faire la bascule sans downtime significatif.

### Plan de bascule

**Phase 1 — Staging**
1. Installer Aerospike sur la machine de staging (bare metal)
2. Installer Aerodis sur port 6380 (pour ne pas conflit avec Garnet)
3. Configurer une seule app de test qui pointe sur 6380
4. Observer 48h : logs Aerodis, métriques, latences

**Phase 2 — Prod cohabitation**
1. Installer Aerospike et Aerodis en prod
2. Dual write depuis Laravel : écrire dans Garnet ET Aerodis
3. Ne lire que depuis Garnet pendant 1 semaine
4. Comparer sizes (`DBSIZE` des deux), spot-check de clés aléatoires pour cohérence

**Phase 3 — Bascule lecture**
1. Router les reads de Laravel vers Aerodis (feature flag par env var)
2. Monitorer erreurs / latences
3. Si OK pendant 3 jours : bascule définitive

**Phase 4 — Décommission**
1. Retirer les dual writes
2. Arrêter Garnet après 1 semaine de stabilité
3. Garder les data Garnet en backup 30 jours

### Critères d'acceptation
- Document `docs/deployment-reddlx.md` décrivant cette procédure
- Scripts d'aide : `scripts/dual-write-check.sh` qui compare 1000 clés aléatoires entre Garnet et Aerodis
- Rollback documenté : comment revenir à Garnet en < 5 minutes si problème

---

## US-08.5 — Runbook opérationnel

**En tant qu'** opérateur réveillé à 3h du matin
**Je veux** un runbook qui me dit quoi faire
**Afin de** ne pas réfléchir dans l'urgence.

### Sections

**1. Diagnostic rapide**
```bash
systemctl status aerodis
journalctl -u aerodis -n 100 --no-pager
curl -s localhost:9121/metrics | grep aerodis_
redis-cli -p 6379 PING
redis-cli -p 6379 INFO clients
```

**2. Symptômes → causes probables**

| Symptôme | Cause probable | Action |
|---|---|---|
| `PING` timeout | Aerodis bloqué ou Aerospike down | Check `aerodis_aerospike_up` metric, `systemctl status aerospike` |
| Latences p99 en hausse | Connexions saturées ou Aerospike en cold read | Check `aerodis_connections_active`, `INFO clients`, pools Aerospike |
| Erreurs `ERR` fréquentes | Commande non supportée appelée, ou clé mal formée | Check logs avec grep sur la commande en erreur |
| Memory Aerodis en hausse | Fuite côté scan state ou connexions non closes | Stats pprof via endpoint debug, redémarrer si besoin |
| `NOAUTH` errors | Client qui n'a pas fait AUTH après connexion | Vérifier config client |

**3. Actions standard**
- Restart : `systemctl restart aerodis` (safe, drain en 30s)
- Reload config : **en v1, équivalent à restart**. v1.1 : SIGHUP
- Activer logs debug : éditer config, restart
- Vider toutes les clés (DANGER) : pas de `FLUSHDB` exposé par défaut — passer par Aerospike directement avec `asadm`

**4. Escalation**
- Si Aerodis plante en boucle : désactiver côté Laravel (fallback sur cache DB), investiguer offline
- Si Aerospike lui-même est HS : Aerodis ne peut rien faire, ops Aerospike séparé

### Critères d'acceptation
- `docs/runbook.md` rédigé et **testé** (simuler 3 pannes, vérifier que le runbook guide correctement)
- Lien depuis le README principal

---

## US-08.6 — Endpoint pprof (debug)

**En tant que** mainteneur
**Je veux** pouvoir profiler Aerodis en prod
**Afin de** diagnostiquer les fuites mémoire ou les hot paths.

### Critères d'acceptation
- Endpoint `/debug/pprof/*` exposé sur le serveur HTTP de métriques (même port que `/metrics`)
- Activable via `cfg.Debug.Pprof.Enabled: false` par défaut (évite l'exposition accidentelle)
- Access control : bind par défaut sur `127.0.0.1` pour éviter d'exposer sur le réseau public

### Tests
- Avec enabled : `curl localhost:9121/debug/pprof/heap > heap.out`, puis `go tool pprof heap.out`
- Avec disabled : 404

---

## US-08.7 — Intégration monitoring Netdata

**En tant qu'** opérateur REDDLX
**Je veux** voir Aerodis dans Netdata aux côtés des autres services
**Afin de** avoir un dashboard unifié.

### Critères d'acceptation
- Netdata a un module `go.d/redis` qui scrape `INFO` → compatible Aerodis puisque US-04.4
- Config d'exemple `/etc/netdata/go.d/redis.conf` fournie dans `deploy/netdata/`
- Alternative : Netdata scrape Prometheus → les métriques `aerodis_*` apparaissent aussi
- Doc : les deux chemins décrits

### Tests
- Sur le serveur de staging, ajouter la config Netdata, vérifier que les charts Aerodis s'affichent
- Vérifier que les métriques custom Prometheus sont aussi scrapées si souhaité

---

## US-08.8 — Observation post-deploy et critères d'acceptance finaux

**En tant que** équipe
**Je veux** définir clairement quand on considère Aerodis "prod-ready"
**Afin de** ne pas procrastiner ou merger en prod prématurément.

### Critères "prod-ready"

- [ ] 1 semaine de staging sans incident
- [ ] Tests e2e Laravel passent sur chaque commit
- [ ] Bench chiffré et documenté
- [ ] Runbook rédigé et testé
- [ ] Monitoring Netdata + Prometheus vert pendant 72h
- [ ] Au moins un incident volontaire simulé (Aerospike killé, OOM, flood de connexions) et recovery validé
- [ ] Rollback Garnet testé en staging (< 5 min)
- [ ] 0 commande Redis critique Laravel cassée (liste établie en EPIC 07)

### Critères d'acceptation
- Checklist cochée et archivée dans `docs/v1-release-checklist.md`
- Tag `v1.0.0` créé uniquement quand la checklist est 100% verte
