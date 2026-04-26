# Runbook opérationnel Aerodis

À garder ouvert quand on est réveillé à 3h du matin. Procédures testées en
staging pendant la phase 1 du déploiement (cf. `docs/deployment-reddlx.md`).

---

## 1. Diagnostic rapide (à faire en premier)

```sh
# Le service tourne-t-il ?
systemctl status aerodis

# Logs des 100 dernières lignes
journalctl -u aerodis -n 100 --no-pager

# Métriques rapides (HTTP local)
curl -s localhost:9121/metrics | grep -E '^aerodis_' | head -20

# Le port RESP répond-il ?
redis-cli -p 6379 PING

# Combien de clients connectés ?
redis-cli -p 6379 INFO clients

# Aerospike est-il joignable depuis Aerodis ?
curl -s localhost:9121/healthz/ready
```

Si `/healthz/ready` renvoie 503 → Aerospike est down ou injoignable, voir §4.

---

## 2. Symptômes → causes probables

| Symptôme | Cause probable | Action |
|---|---|---|
| `PING` timeout | Aerodis bloqué ou Aerospike down | `aerodis_aerospike_up` gauge, `systemctl status aerospike` |
| Latences p99 en hausse | Pool Aerospike saturé ou cold reads | `aerodis_connections_active`, `INFO clients`, `aerodis_aerospike_operation_duration_seconds` |
| Erreurs `ERR` fréquentes | Commande non supportée ou clé mal formée | `journalctl -u aerodis | grep '"level":"WARN"'` |
| Mémoire Aerodis qui grimpe | Fuite scan state ou connexions non closes | Activer pprof (cf. §5), `curl localhost:9121/debug/pprof/heap` |
| `NOAUTH` répétés | Client sans `AUTH` ou mauvais password | Vérifier `cfg.Server.Auth.Password`, regarder `aerodis_commands_total{cmd="AUTH",status="err"}` |
| Reconnexions constantes Aerospike | Heartbeat KO | Logs `aerospike: heartbeat échoué`, vérifier réseau / TLS |
| TLS handshake error côté client | Cert expiré ou mTLS sans client cert | `openssl s_client -connect host:6379` |

---

## 3. Actions standard

### Restart propre

```sh
systemctl restart aerodis
# drain ≤ shutdown_timeout (30s) avant kill -9
```

Sans risque : Aerodis attend les commandes en vol avant de fermer le listener
(cf. EPIC 02 graceful shutdown).

### Reload de la config

**v1** : équivalent à un restart. SIGHUP n'est pas câblé.

```sh
systemctl restart aerodis
```

> v1.1 prévoit `SIGHUP` pour rechargement à chaud.

### Activer logs debug

```sh
sed -i 's/^  level: ".*"$/  level: "debug"/' /etc/aerodis/aerodis.yaml
systemctl restart aerodis
```

Ne pas laisser plus de quelques minutes (volume journald).

### Activer pprof (diagnostic mémoire/CPU)

Par défaut désactivé. À activer ponctuellement :

```sh
sed -i 's/    enabled: false$/    enabled: true/' /etc/aerodis/aerodis.yaml
systemctl restart aerodis

# capture
curl -s localhost:9121/debug/pprof/heap > /tmp/aerodis-heap.out
go tool pprof /tmp/aerodis-heap.out

# remettre off après
sed -i 's/    enabled: true$/    enabled: false/' /etc/aerodis/aerodis.yaml
systemctl restart aerodis
```

> ⚠️ Ne JAMAIS exposer `/debug/pprof/*` sur le réseau public. `metrics.bind`
> doit rester `127.0.0.1`.

### Cert TLS expiré

Pas de hot-reload en v1.

```sh
cp /chemin/nouveau-cert.pem /etc/aerodis/tls/cert.pem
cp /chemin/nouveau-key.pem  /etc/aerodis/tls/key.pem
systemctl restart aerodis
```

### Vider toutes les clés (DANGER)

`FLUSHDB` n'est volontairement pas exposé. Passer par Aerospike :

```sh
asadm -e "manage truncate ns reddlx set kv"
```

---

## 4. Aerospike est down

Aerodis ne peut rien faire sans Aerospike. Procédure :

1. Confirmer : `systemctl status aerospike` + `asadm -e info`.
2. Côté Aerodis : `aerodis_aerospike_up` gauge à 0, `/healthz/ready` 503.
3. Le LB doit déjà sortir Aerodis du pool (ready 503).
4. **Côté Laravel** : si dual-write actif (phase 2/3), bascule via
   feature flag `CACHE_BACKEND=redis` (cf. `docs/deployment-reddlx.md` §
   Rollback rapide).
5. Une fois Aerospike rétabli, `aerodis_aerospike_up` repasse à 1
   automatiquement (heartbeat reconnecte avec backoff).

Pas besoin de redémarrer Aerodis : la reconnexion est gérée.

---

## 5. Aerodis plante en boucle (`Restart=on-failure` qui rebootloop)

```sh
systemctl status aerodis     # voir le code retour
journalctl -u aerodis -n 200 | grep -i panic
```

Procédure :

1. Désactiver le service : `systemctl stop aerodis && systemctl disable aerodis`.
2. Côté Laravel : feature flag `CACHE_BACKEND=redis`.
3. Capture pour diagnostic offline :
   ```sh
   journalctl -u aerodis --since '1 hour ago' > /tmp/aerodis-crash.log
   ```
4. Ouvrir un ticket GitHub avec la stack trace + version (`aerodis --version`).

---

## 6. Escalade

| Sévérité | Action |
|---|---|
| Aerodis HS, fallback Garnet OK | P2 — investiguer offline |
| Aerodis + Aerospike HS | P0 — cf. runbook Aerospike (équipe data) |
| Latences applicatives x10 | P1 — bascule fallback puis investigation |
| Erreurs Sentry > seuil | P1 — diagnostic rapide §1 |

---

## 7. Tests de chaos (à rejouer trimestriellement)

Tester ces scénarios en staging — les valider est **bloquant** pour la
release `v1.0.0` (cf. `docs/v1-release-checklist.md`).

- [ ] Kill Aerospike → Aerodis renvoie `LOADING` propre, repart au `start`.
- [ ] Kill -9 Aerodis → systemd restart < 5s, drain pas appliqué (acceptable).
- [ ] Saturer le pool de connexions (1000 clients vs `max_connections=100`)
      → vérifier `rejected_connections` et que les autres requêtes passent.
- [ ] Couper le réseau Aerospike pendant 30s → reconnect automatique.
- [ ] Cert TLS qui expire → vérifier message d'erreur côté logs
      (`x509: certificate has expired`).

---

Liens :

- Runbook déploiement : [`deployment-reddlx.md`](deployment-reddlx.md)
- Migration Laravel : [`laravel-migration.md`](laravel-migration.md)
- Checklist release : [`v1-release-checklist.md`](v1-release-checklist.md)
