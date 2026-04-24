# EPIC 05 — Extended Commands

**Objectif** : Ajouter les commandes secondaires qui couvrent les cas d'usage Laravel avancés et les patterns communs : gestion fine du TTL, batch ops (`MGET`/`MSET`), compteurs atomiques (`INCR`/`DECR`), introspection (`TYPE`), itération (`SCAN`).

**Hors scope** : structures complexes (lists, sets, hashes, streams). Si besoin émerge, extension future.

**Dépendances** : EPIC 03.

**Definition of Done de l'EPIC** :
- TTL gérable post-création (pas seulement au SET)
- Les batch ops réduisent effectivement les round-trips (mesure bench)
- `INCR`/`DECR` atomiques, vérifié par un test de concurrence
- `SCAN` itère sur un set Aerospike sans bloquer le serveur

---

## US-05.1 — Commandes `TTL` et `PTTL`

**En tant que** client Redis
**Je veux** connaître le temps de vie restant d'une clé
**Afin de** débugger ou prendre des décisions côté applicatif.

### Comportement
- `TTL foo` :
  - Clé absente → `-2`
  - Clé sans expiration → `-1`
  - Sinon → nombre de secondes restantes (int positif)
- `PTTL foo` : idem en millisecondes

### Critères d'acceptation
- Utiliser `aerospike.Client.GetHeader()` pour récupérer le TTL sans lire la valeur
- Conversion TTL Aerospike (absolu en epoch) → remaining seconds
- Cas `TTLNeverExpire` (`math.MaxUint32`) → `-1`

### Tests
- Unitaires couvrant les 3 cas
- Intégration : poser une clé avec `SET foo bar EX 60`, `TTL foo` ∈ `[58, 60]`

### Notes techniques
- Le TTL stocké par Aerospike est une `uint32` = secondes restantes au moment de l'écriture... sauf dans certaines versions où c'est un timestamp. Vérifier avec la version 7.x du client Go, qui expose `record.Expiration` en secondes restantes côté client. Tester sur un Aerospike réel.

---

## US-05.2 — Commandes `EXPIRE`, `PEXPIRE`, `EXPIREAT`, `PEXPIREAT`

**En tant que** utilisateur Laravel
**Je veux** modifier le TTL d'une clé existante
**Afin de** prolonger ou raccourcir la durée de vie.

### Comportement
- `EXPIRE foo 60` → `1` si la clé existe et TTL posé, `0` si clé absente
- `PEXPIRE foo 60000` → idem en ms
- `EXPIREAT foo 1735689600` → TTL = epoch absolu - now
- `PEXPIREAT foo 1735689600000` → idem en ms
- Options Redis 7.x : `NX` (seulement si pas de TTL actuel), `XX` (seulement si TTL actuel), `GT` (si nouveau > actuel), `LT` (si nouveau < actuel) — **à implémenter en v1.1 si besoin**, skippés en v1

### Critères d'acceptation
- Utiliser `aerospike.Client.Touch()` qui modifie uniquement le TTL sans réécrire la valeur
- Si la clé n'existe pas, `Touch` renvoie une erreur — traduire en `0`
- TTL négatif ou zéro : selon Redis, supprime la clé. À implémenter comme `DEL` dans ce cas.

### Tests
- `EXPIRE` sur clé absente → 0
- `EXPIRE` sur clé existante → 1 + vérifier TTL via `TTL`
- `EXPIRE foo -1` → supprime la clé
- `PEXPIRE` avec précision ms

---

## US-05.3 — Commande `PERSIST`

**En tant que** utilisateur
**Je veux** retirer le TTL d'une clé
**Afin qu'elle reste indéfiniment.

### Comportement
- `PERSIST foo` :
  - Clé absente → `0`
  - Clé sans TTL → `0`
  - Clé avec TTL → TTL retiré, retourne `1`

### Critères d'acceptation
- `Touch` avec `Expiration = TTLNeverExpire`
- Lecture préalable du TTL pour distinguer "pas de TTL" vs "TTL présent"

### Tests
- Table-driven sur les 3 cas

---

## US-05.4 — Commande `MGET`

**En tant que** utilisateur Laravel (`Cache::many()`)
**Je veux** `MGET key1 key2 ...`
**Afin d'** éviter N round-trips.

### Comportement
- `MGET foo bar baz` → array RESP de 3 éléments, chaque élément = valeur ou nil bulk
- Nombre d'arguments variable, minimum 1

### Critères d'acceptation
- Utiliser `aerospike.Client.BatchGet()` avec `[]*aerospike.Key`
- Respect de l'ordre des clés dans la réponse
- Les clés absentes retournent nil dans la même position

### Tests
- Mix de clés présentes/absentes
- Intégration : 100 clés en une commande, mesurer que le temps est < 2x le temps d'1 clé

### Notes techniques
- `BatchGet` accepte une `BatchPolicy` — configurer `ConcurrentNodes: true` pour paralléliser sur les nodes Aerospike si cluster

---

## US-05.5 — Commande `MSET`

**En tant que** utilisateur Laravel (`Cache::putMany()`)
**Je veux** `MSET key1 val1 key2 val2 ...`
**Afin de** poser plusieurs clés en une commande.

### Comportement
- `MSET k1 v1 k2 v2` → `OK`
- Nombre d'arguments doit être pair et ≥ 2
- Atomicité : **pas garantie** entre clés (Aerospike n'a pas de transactions multi-clés nativement en mode standalone). Documenter clairement.

### Critères d'acceptation
- Utiliser `aerospike.Client.BatchOperate()` (Aerospike 6+) si disponible, sinon fallback en goroutines + errgroup
- Si une écriture échoue : retourner `ERR` avec le détail de la première erreur — pas de retry automatique
- Pas d'option TTL dans `MSET` standard Redis — laisser le default du namespace Aerospike

### Tests
- Nombre impair d'args → erreur
- Batch de 10 clés, toutes présentes après
- Test de concurrence : 2 goroutines font MSET avec clés qui se recouvrent — vérifier pas de corruption (dernière write gagne)

---

## US-05.6 — `SETEX`, `PSETEX`, `SETNX`, `GETSET`

**En tant que** client Redis legacy
**Je veux** ces commandes historiques comme sucre syntaxique sur SET
**Afin de** supporter les vieux drivers.

### Mapping
- `SETEX foo 60 bar` ≡ `SET foo bar EX 60`
- `PSETEX foo 60000 bar` ≡ `SET foo bar PX 60000`
- `SETNX foo bar` ≡ `SET foo bar NX` mais retourne `1`/`0` au lieu de `OK`/nil
- `GETSET foo bar` → retourne l'ancienne valeur, pose la nouvelle (obsolète en Redis 6.2+ qui recommande `SET ... GET`, mais encore utilisé)

### Critères d'acceptation
- Handlers qui réutilisent `commands.Set` en interne après adaptation des arguments
- `GETSET` : nécessite une opération `aerospike.Operate` avec `Get(bin) + Put(bin, newVal)` en atomique
- Tests unitaires + intégration

### Notes
- `GETSET` est obsolète officiellement mais phpredis l'appelle encore dans des contextes Laravel. À garder.

---

## US-05.7 — `INCR`, `DECR`, `INCRBY`, `DECRBY`

**En tant que** utilisateur qui implémente un rate limiter ou un compteur
**Je veux** des opérations atomiques sur des entiers
**Afin de** ne pas avoir à faire GET + calcul + SET avec race condition.

### Comportement
- `INCR foo` : crée la clé à `1` si absente, sinon ajoute `1`. Retourne la nouvelle valeur.
- `DECR foo` : idem en soustrayant
- `INCRBY foo 5` : ajoute 5
- `DECRBY foo 5` : soustrait 5
- Si la clé existe mais n'est pas un int valide : `ERR value is not an integer or out of range`
- Pas d'overflow : int64 standard Redis, erreur si overflow

### Critères d'acceptation
- Utiliser `aerospike.Client.Operate()` avec `aerospike.AddOp` sur un bin **séparé** `n` (int64) — pas dans le bin `v` (bytes) standard
- Conséquence : `INCR` sur une clé créée par `SET foo "5"` **ne doit pas** fonctionner avec cette approche, alors que Redis, lui, le permet
- **Option 1 (simple, divergente de Redis)** : INCR utilise un bin dédié `n`, GET/SET le bin `v`. Documenter la non-interopérabilité.
- **Option 2 (compatible Redis, plus complexe)** : parser la valeur du bin `v` comme entier, refaire l'opération, écrire avec CAS (generation check). Risque de retry sous contention.

### Décision
- **v1 : Option 2** (compat stricte avec Redis) via `Operate` avec `Get` + `Put` + generation check. Retry max 3 fois en cas de conflit.
- Si les tests montrent une contention trop coûteuse en prod, basculer sur Option 1 avec flag de config.

### Tests
- Unitaires : INCR sur clé absente, INCR sur valeur non-int, overflow
- Concurrence : 100 goroutines font INCR simultanément, vérifier valeur finale = 100
- Intégration : bench INCR pour mesurer overhead du CAS

---

## US-05.8 — Commande `TYPE`

**En tant que** utilisateur qui debug
**Je veux** `TYPE foo` qui renvoie le type Redis de la clé
**Afin de** ne pas être surpris par un driver qui vérifie le type.

### Comportement
- `TYPE foo` :
  - Clé absente → `none`
  - Clé présente → `string` (seul type supporté en v1)

### Critères d'acceptation
- Simple : `Exists` + réponse hardcodée `string` / `none`
- Quand on supportera d'autres structures plus tard, on ajoutera la logique

### Tests
- Unitaire triviale
- Intégration : poser une clé, TYPE retourne `string`

---

## US-05.9 — Commande `SCAN` (itération par curseur)

**En tant que** opérateur
**Je veux** `SCAN 0` ou `SCAN 0 MATCH "post:*" COUNT 100`
**Afin d'** itérer sur les clés sans bloquer le serveur comme `KEYS *` le ferait.

### Comportement Redis
- `SCAN <cursor> [MATCH pattern] [COUNT hint] [TYPE type]` → array de 2 éléments :
  - Nouveau curseur (string, `"0"` si fin)
  - Array de clés trouvées dans cette page
- Le pattern est un glob (`*`, `?`, `[...]`)
- Le curseur est opaque côté client

### Mapping vers Aerospike

Aerospike a une notion de `ScanAll` ou `Query` qui streame tous les records d'un set. Le défi : transformer un stream en pagination par curseur.

**Approche** :
- Un `SCAN 0` démarre un scan Aerospike côté serveur
- Le serveur maintient un cache de scans actifs par `(conn_id, cursor)`
- Chaque `SCAN <cursor>` consomme N records du stream et renvoie un nouveau curseur
- Cursor `"0"` en retour = scan épuisé, on nettoie l'état

### Critères d'acceptation
- Map `scanState` keyed par curseur UUID, avec TTL interne (max 60s d'inactivité) pour éviter les fuites
- Si aucun set n'est donné : scan tous les sets du namespace (coûteux — à documenter)
- Pattern MATCH : filtrage côté Aerodis (Aerospike n'a pas de glob natif)
- COUNT respecté comme une suggestion (hint, pas strict — comportement Redis standard)

### Notes techniques
- `aerospike.Client.ScanAll()` retourne un `*Recordset` itérable
- Le stream Aerospike ne supporte pas le pause/resume natif : il faut soit **scanner tout d'un coup et paginer en mémoire** (simple, limité en taille), soit maintenir le `Recordset` ouvert (scalable, plus risqué)
- v1 : scanner tout d'un coup si < 10k clés, sinon renvoyer erreur `ERR SCAN too large — use namespace-specific scan`. Simple et safe.
- v1.1 : implémentation streaming avec cleanup de curseurs

### Tests
- Intégration : 1000 clés dans un set, SCAN complet (boucle until cursor == 0), vérifier qu'on récupère toutes les clés
- MATCH : 1000 clés mix `post:*` et `user:*`, SCAN avec MATCH `post:*` retourne uniquement les posts
- Cleanup : scan démarré puis abandonné, vérifier que l'état est purgé après TTL

---

## US-05.10 — Commandes `GETEX` et `GETDEL`

**En tant que** utilisateur Redis moderne
**Je veux** ces commandes atomiques introduites en Redis 6.2
**Afin d'** éviter des patterns GET + EXPIRE ou GET + DEL non atomiques.

### Comportement
- `GETEX foo [EX sec | PX ms | EXAT ts | PXAT ts | PERSIST]` : GET + modif TTL atomique
- `GETDEL foo` : GET + DEL atomique

### Critères d'acceptation
- `GETDEL` : `aerospike.Client.Operate()` avec `Get(v) + Delete()` en un appel
- `GETEX` : `Operate` avec `Get(v) + Touch(ttl)`
- Respect des options TTL identiques à SET

### Tests
- Intégration : concurrent GETDEL → une seule goroutine reçoit la valeur, les autres nil
- GETEX qui persist puis vérifier TTL = -1

### Notes
- Laravel `Cache::pull()` utilise `GETDEL` ou équivalent — check sur la version exacte installée
