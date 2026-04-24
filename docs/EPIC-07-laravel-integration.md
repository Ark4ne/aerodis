# EPIC 07 — Laravel Integration

**Objectif** : Valider qu'Aerodis est un drop-in replacement du driver Redis pour Laravel. À la fin de cet EPIC, on a des tests end-to-end qui prouvent que les principales fonctions de Laravel qui parlent à Redis fonctionnent identiquement avec Aerodis.

**Hors scope** : remplacement du driver Queue (trop de commandes Redis complexes, on garde un vrai Redis pour Horizon).

**Dépendances** : EPIC 03 (CRUD), EPIC 04 (INFO nécessaire pour certains drivers), EPIC 05 (TTL, MGET/MSET).

**Definition of Done de l'EPIC** :
- `Cache::put/get/has/forget/many/putMany/pull/increment/decrement` fonctionnent
- `Cache::lock()` (via `SET NX EX`) fonctionne
- `Session` driver redis fonctionne
- Un script PHP scénario réel (poser 1000 posts, en relire 100, en supprimer 50) tourne sans erreur
- Tous les tests tournent dans un docker-compose reproductible

---

## US-07.1 — Docker Compose de test end-to-end

**En tant que** mainteneur
**Je veux** un environnement reproductible qui lance Aerospike + Aerodis + PHP
**Afin de** valider l'intégration localement et en CI.

### Critères d'acceptation
- `test/e2e/docker-compose.yaml` :
  - Service `aerospike` : image officielle, namespace `reddlx`, port 3000
  - Service `aerodis` : build depuis le repo, dépend d'aerospike
  - Service `php` : image `php:8.4-cli` avec phpredis installé, monte le dossier de tests
- Target `make e2e` : `docker compose up --build --exit-code-from php`
- Logs de chaque service persistés dans `test/e2e/logs/` pour debug

### Tests
- Le `make e2e` passe en local en moins de 2 minutes
- Intégré dans la CI comme job final (bloquant sur merge main)

---

## US-07.2 — Tests `Cache::*` avec phpredis direct

**En tant que** mainteneur
**Je veux** valider l'API Redis de bas niveau utilisée par Laravel Cache
**Afin de** détecter les incompatibilités avant de tester Laravel complet.

### Script `test/e2e/php/phpredis_cache_test.php`

```php
<?php
$r = new Redis();
$r->connect('aerodis', 6379);

// Cache::put / Cache::get
$r->set('cache:foo', serialize(['bar']));
assert(unserialize($r->get('cache:foo')) === ['bar']);

// Cache::put avec TTL
$r->setex('cache:temp', 60, 'val');
assert($r->ttl('cache:temp') > 50);

// Cache::has
assert($r->exists('cache:foo') === 1);
assert($r->exists('cache:missing') === 0);

// Cache::forget
$r->del('cache:foo');
assert($r->exists('cache:foo') === 0);

// Cache::increment / decrement
$r->set('counter', 0);
assert($r->incr('counter') === 1);
assert($r->incrBy('counter', 5) === 6);
assert($r->decr('counter') === 5);

// Cache::putMany
$r->mset(['k1' => 'v1', 'k2' => 'v2', 'k3' => 'v3']);
$vals = $r->mget(['k1', 'k2', 'k3']);
assert($vals === ['v1', 'v2', 'v3']);

// Cache::lock pattern (SET NX EX)
$ok = $r->set('lock:mylock', 'owner-1', ['nx', 'ex' => 10]);
assert($ok === true);
$fail = $r->set('lock:mylock', 'owner-2', ['nx', 'ex' => 10]);
assert($fail === false);

echo "All phpredis cache tests passed\n";
```

### Critères d'acceptation
- Le script tourne via `docker compose exec php php /tests/phpredis_cache_test.php`
- Zéro assertion échouée
- Sortie propre sans warning ni notice PHP

---

## US-07.3 — Tests Laravel avec un projet de test minimal

**En tant que** mainteneur
**Je veux** un vrai projet Laravel qui pointe vers Aerodis
**Afin de** prouver que ça marche avec les vrais drivers, pas juste phpredis.

### Setup
- Sous-dossier `test/e2e/laravel-app/` : `composer create-project laravel/laravel .` minimal
- `config/database.php` : client `phpredis` pointant sur `aerodis:6379`
- `config/cache.php` : default store = `redis`
- `config/session.php` : driver = `redis`
- Script de test Artisan custom : `php artisan aerodis:smoke` qui lance une série d'assertions

### Scénarios à tester
1. **Cache** :
   ```php
   Cache::put('key', 'value', 60);
   assert(Cache::get('key') === 'value');
   assert(Cache::has('key') === true);
   Cache::forget('key');
   assert(Cache::has('key') === false);
   
   Cache::putMany(['a' => 1, 'b' => 2], 60);
   $all = Cache::many(['a', 'b', 'c']);
   assert($all === ['a' => 1, 'b' => 2, 'c' => null]);
   
   $val = Cache::remember('expensive', 60, fn() => computeSomething());
   ```

2. **Session** :
   ```php
   Session::put('user_id', 42);
   // simuler une requête suivante qui récupère la session
   ```

3. **Lock** :
   ```php
   $lock = Cache::lock('critical', 10);
   assert($lock->get() === true);
   assert($lock->release() === true);
   ```

4. **Rate limiter** :
   ```php
   RateLimiter::attempt('login', 5, fn() => 'ok', 60);
   // 5 fois OK, 6ème refusée
   ```

### Critères d'acceptation
- Commande `php artisan aerodis:smoke` sort `0` exit code si tout passe
- Logs clairs sur chaque step
- Test intégré au `make e2e`

### Notes
- Ne pas tester Laravel Queue ici — ça demande `BRPOP`, `BLPOP`, `ZADD`, `ZRANGE`, `LPUSH`... trop de surface non couverte en v1
- Si un cas échoue, le logger pour savoir quelle commande Redis exactement a été envoyée (activer le log verbeux d'Aerodis)

---

## US-07.4 — Test de charge applicatif

**En tant que** développeur REDDLX
**Je veux** un test qui simule le workload réel (lecture/écriture de posts)
**Afin de** valider qu'Aerodis tient sous charge dans mon contexte précis.

### Scénario
- 10 workers PHP concurrents
- Chaque worker fait en boucle pendant 60s :
  - `SET post:<rand_id> <payload 2 KB>` avec TTL 1h
  - `GET post:<rand_id>` (avec réutilisation de la même pool d'IDs)
  - Occasionnellement `DEL post:<old_id>`
- Objectif : >10 000 ops/sec combiné sans erreur

### Critères d'acceptation
- Script dans `test/load/scenario.php`
- Utilise `parallel` ou `pcntl_fork` pour les workers
- Reporte à la fin : ops/sec par commande, p50/p95/p99 latency, erreurs
- Intégration : tourne en CI sur un job dédié (pas bloquant mais historisé)

### Notes
- Les chiffres dépendent énormément du hardware — documenter le baseline obtenu sur la machine de dev
- Comparer avec le même scénario contre un Redis natif : attendre du 50-80% des perfs Redis (overhead du bridge + Aerospike)

---

## US-07.5 — Documentation "Migration depuis Redis"

**En tant que** utilisateur potentiel
**Je veux** un guide clair sur comment pointer Laravel vers Aerodis au lieu de Redis
**Afin de** faire la bascule sans stress.

### Sections à couvrir
1. **Pré-requis** : Aerospike configuré, namespace prêt
2. **Installation Aerodis** : binaire + config
3. **Changement Laravel** : `REDIS_HOST=aerodis` (les fichiers `.env` ne changent quasi pas)
4. **Limitations connues** : pas de pub/sub, pas de streams, pas de scripts Lua, queue non supportée
5. **Stratégie de migration** : comment garder Redis pour certains usages (queues) et Aerodis pour d'autres (cache)
6. **Troubleshooting** : commandes pour débug (logs Aerodis, INFO, MONITOR si on l'implémente)

### Critères d'acceptation
- Fichier `docs/laravel-migration.md` rédigé
- Validé en suivant les étapes soi-même sur une Laravel fresh
