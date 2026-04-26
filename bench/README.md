# Bench Aerodis vs Redis

Reproductibilité du bench `EPIC-08 US-08.3`. Compare `aerodis` (devant Aerospike)
à un Redis natif via `redis-benchmark` sur les commandes que la v1 supporte.

## Lancement

```sh
# par défaut : 50 clients, 200000 requêtes, pipeline 1
./bench/run.sh

# en surchargeant
CLIENTS=100 REQUESTS=500000 PIPELINE=8 ./bench/run.sh
```

Le script :
1. Démarre Aerospike, Aerodis (compilé depuis le source) et Redis dans des
   containers isolés.
2. Lance `redis-benchmark` contre les deux backends sur GET / SET (64 / 512 /
   4 KB), INCR, EXISTS et MSET.
3. Génère `bench/results/<date>/{aerodis.csv,redis.csv,report.md}`.

## Hardware

À ne **pas** lancer sur un runner CI partagé : la variance domine les chiffres.
Cible recommandée : machine bare-metal dédiée ou VM avec CPU pinned. Les
résultats publiés dans `docs/` doivent indiquer le hardware.

## Lecture du rapport

`report.md` exprime le throughput Aerodis en pourcentage de Redis. Seuil
d'alerte (EPIC-08) : `< 50%` sur GET/SET simples ⇒ investiguer (latence
réseau Aerospike, pool sous-dimensionné, GC pause, …).

## CI

Le bench peut tourner en `nightly` non bloquant — laissé hors `make test`
pour éviter de coupler les builds quotidiens à l'instabilité de mesure.
