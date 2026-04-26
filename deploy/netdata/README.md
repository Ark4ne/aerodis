# Intégration Netdata

Aerodis expose les mêmes endpoints que Redis (`INFO`) et que Prometheus
(`/metrics`). Deux chemins possibles dans Netdata.

## Chemin A — module `go.d/redis` (recommandé)

Le plus simple : Netdata consomme `INFO` directement et fait apparaître les
charts "Redis" (clients, memory, ops/s).

```sh
sudo cp deploy/netdata/redis.conf /etc/netdata/go.d/redis.conf
sudo systemctl restart netdata
```

Chart visible : `Redis → aerodis_local` dans le dashboard Netdata.

**Limites** : Netdata ne voit que ce qu'`INFO` expose. Les métriques custom
Aerodis (`aerodis_command_duration_seconds` par commande, …) ne sont pas
visibles via ce chemin.

## Chemin B — scrape Prometheus

Pour récupérer les métriques `aerodis_*` détaillées, ajouter un job Prometheus
dans `/etc/netdata/go.d/prometheus.conf` :

```yaml
jobs:
  - name: aerodis_prom
    url: http://127.0.0.1:9121/metrics
    selector:
      allow:
        - aerodis_*
```

Les métriques apparaissent ensuite dans la section `Prometheus` de Netdata.

## Chemin recommandé en prod

Les **deux** : `go.d/redis` pour avoir les charts familiers, `prometheus`
pour les métriques fines (latence par commande, statut Aerospike, …).
