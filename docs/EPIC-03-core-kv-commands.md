# EPIC 03 — Core KV Commands

**Objectif** : Implémenter les 4 commandes qui couvrent 95% des besoins de Laravel/phpredis : `GET`, `SET`, `EXISTS`, `DEL`. À la fin de cet EPIC, on a un MVP utilisable en production pour les cas simples.

**Hors scope** : TTL avancé (`EXPIRE`, `PERSIST` séparés → EPIC 05), MGET/MSET (→ EPIC 05), INCR (→ EPIC 05).

**Dépendances** : EPIC 01 (client Aero), EPIC 02 (serveur RESP).

**Definition of Done de l'EPIC** :
- `SET foo bar` puis `GET foo` retourne `"bar"` via redis-cli
- `SET foo bar EX 10` pose un TTL de 10s vérifiable via Aerospike CLI
- `SET foo bar NX` échoue si la clé existe
- `SET foo bar XX` échoue si la clé n'existe pas
- `EXISTS foo` retourne 1 ou 0 correctement
- `DEL foo` retourne 1 si supprimée, 0 sinon
- Les 4 commandes fonctionnent depuis un script PHP minimal via phpredis
- Coverage > 85% sur `internal/commands/`

---

## US-03.1 — Stratégie de sérialisation des valeurs

**En tant que** développeur
**Je veux** un format de stockage des valeurs transparent et symétrique
**Afin que** ce que PHP écrit, PHP le relise identique — octet par octet.

### Décision

Les valeurs sont stockées dans un bin Aerospike unique nommé `v`, de type `BYTES`. Aucune sérialisation ajoutée par Aerodis : ce que RESP reçoit en `BulkString`, Aerodis stocke tel quel. Ce que Aerospike renvoie, Aerodis renvoie tel quel en `BulkString`.

### Critères d'acceptation
- Constante `const ValueBin = "v"` dans `internal/aero/client.go`
- Helper `encodeValue(b []byte) aerospike.BinMap` qui renvoie `{"v": b}`
- Helper `decodeValue(bins aerospike.BinMap) ([]byte, error)` qui extrait le bin `v`, erreur si absent ou type incorrect
- Si une clé existe mais sans bin `v` (corruption ou donnée posée hors Aerodis) : retourner une erreur typée `ErrInvalidRecord`, loguer en warn

### Tests
- Round-trip : valeurs vides, binaires (tous les bytes 0x00-0xFF), UTF-8, grosse valeur (1 MB)
- Erreur : bin absent, bin de type incorrect

### Notes
- Redis n'a pas de notion de "type de valeur" pour les strings : tout est binary-safe
- Stocker en `BYTES` évite toute conversion de charset côté Aerospike

---

## US-03.2 — Commande GET

**En tant que** client Redis
**Je veux** `GET key`
**Afin de** lire une valeur stockée.

### Comportement
- `GET foo` :
  - Clé existe → bulk string avec la valeur
  - Clé inexistante → nil bulk (`$-1\r\n` en RESP2, `_\r\n` en RESP3)
- `GET` sans argument → `ERR wrong number of args for 'get'`
- `GET foo bar` → `ERR wrong number of args for 'get'`

### Critères d'acceptation
- Handler `commands.Get` dans `internal/commands/get.go`
- Validation du nombre d'arguments
- Appel à `aero.Client.Get()` après traduction de clé
- Gestion de `ErrKeyNotFound` → WriteNull
- Respect du `context.Context` avec deadline issu de `cfg.Aerospike.Timeouts.Read`
- Log en debug : `cmd=GET key=... hit=true/false duration=...`

### Tests unitaires
```go
func TestGet(t *testing.T) {
    tests := []struct {
        name    string
        args    [][]byte
        mockSetup func(*MockAeroClient)
        wantResp string  // format RESP sérialisé
    }{
        {"clé existante", [][]byte{[]byte("foo")}, /* ... */, "$3\r\nbar\r\n"},
        {"clé absente", [][]byte{[]byte("foo")}, /* ... */, "$-1\r\n"},
        {"sans argument", nil, nil, "-ERR wrong number of args for 'get'\r\n"},
        {"trop d'arguments", [][]byte{[]byte("a"), []byte("b")}, nil, "-ERR ...\r\n"},
    }
    // ...
}
```

### Tests d'intégration
- Put via client Aero, GET via RESP, vérifier l'égalité byte-à-byte
- GET d'une clé inexistante retourne nil

---

## US-03.3 — Commande SET (forme basique)

**En tant que** client Redis
**Je veux** `SET key value`
**Afin de** poser une valeur.

### Comportement de base
- `SET foo bar` → `+OK`
- Sans argument ou args manquants → `ERR wrong number of args`
- Écrase la valeur existante (pas d'options)
- Pas de TTL (défaut Aerospike : namespace default-ttl)

### Critères d'acceptation
- Handler `commands.Set`
- Traduction de clé + encode value + appel `aero.Client.Put()`
- Pas encore de gestion des options `EX/PX/NX/XX` — c'est pour l'US suivante

### Tests
- Unitaires avec mock pour les cas d'erreur d'arguments
- Intégration : SET puis GET, vérifier la valeur

---

## US-03.4 — Options TTL de SET : `EX`, `PX`, `EXAT`, `PXAT`, `KEEPTTL`

**En tant que** utilisateur Laravel Cache
**Je veux** pouvoir poser un TTL lors du SET
**Afin que** `Cache::put($key, $val, $seconds)` fonctionne.

### Comportement
- `SET foo bar EX 60` → TTL 60 secondes
- `SET foo bar PX 60000` → TTL 60 secondes (exprimé en ms)
- `SET foo bar EXAT 1735689600` → TTL = epoch donné - now
- `SET foo bar PXAT 1735689600000` → idem mais en ms
- `SET foo bar KEEPTTL` → conserve le TTL actuel de la clé (pas de modification de l'expiration)
- Mutuellement exclusifs : erreur `ERR syntax error` si plusieurs options TTL

### Critères d'acceptation
- Parser d'options robuste (table-driven)
- Conversion des options en `aero.WriteOptions.TTL`
- `KEEPTTL` → nécessite un `aerospike.WritePolicy.RecordExistsAction = UPDATE_ONLY` + `Expiration = TTLDontUpdate` (constante du client Aero)
- Erreurs de validation : TTL négatif ou zéro → `ERR invalid expire time in 'set'`

### Tests
- Table-driven sur toutes les combinaisons d'options
- Intégration : vérifier le TTL effectif via `aerospike.Client.GetHeader`

### Notes techniques
- Aerospike exprime le TTL en secondes (uint32). Pour `PX` : `(ms + 999) / 1000`
- `TTLDontUpdate = math.MaxUint32 - 1` dans le client Aero Go
- Attention : le TTL namespace-default d'Aerospike est appliqué si on passe `0`. Pour "pas de TTL jamais" (équivalent Redis par défaut), il faut passer `TTLNeverExpire = math.MaxUint32`

---

## US-03.5 — Options `NX` et `XX` de SET

**En tant que** utilisateur qui implémente un lock distribué
**Je veux** `SET key val NX` et `SET key val XX`
**Afin d'** avoir une écriture conditionnelle atomique.

### Comportement
- `SET foo bar NX` → OK si la clé n'existe pas, nil bulk sinon
- `SET foo bar XX` → OK si la clé existe, nil bulk sinon
- `NX` et `XX` mutuellement exclusifs
- Combinable avec les options TTL : `SET foo bar EX 30 NX`

### Critères d'acceptation
- Mapping vers `aerospike.WritePolicy.RecordExistsAction` :
  - `NX` → `CREATE_ONLY`
  - `XX` → `UPDATE_ONLY`
- Le client Aero retourne `ResultCode.KEY_EXISTS_ERROR` ou `KEY_NOT_FOUND_ERROR` selon l'échec — à traduire en nil bulk (pas en erreur RESP)
- Log debug des refus pour débug

### Tests
- NX sur clé absente → OK + vérifier que la clé est posée
- NX sur clé existante → nil + vérifier que l'ancienne valeur est inchangée
- XX sur clé absente → nil + vérifier que rien n'est créé
- XX sur clé existante → OK + vérifier la nouvelle valeur
- NX + XX → erreur syntaxe

---

## US-03.6 — Commande EXISTS (single + multi-key)

**En tant que** client Redis
**Je veux** `EXISTS key [key ...]`
**Afin de** vérifier la présence de clés.

### Comportement
- `EXISTS foo` → 1 si présente, 0 sinon
- `EXISTS foo bar baz` → nombre total de clés présentes (duplicates comptent plusieurs fois : `EXISTS foo foo` = 2 si foo existe)
- 0 argument → erreur syntaxe

### Critères d'acceptation
- Pour multi-key : appels parallèles via `errgroup` ou `BatchExists` du client Aerospike (préféré — un round-trip au lieu de N)
- Tolérance aux erreurs partielles : si une clé échoue à cause d'un timeout, toute la commande échoue (comportement Redis standard)

### Tests
- Single key : présente, absente
- Multi-key : mix présent/absent
- Duplicates dans la query
- Intégration : mesurer que 100 clés en batch est < 2x le coût de 1 clé

### Notes techniques
- `aerospike.Client.BatchExists([]*aerospike.Key)` prend un tableau de clés et renvoie `[]bool` → idéal

---

## US-03.7 — Commande DEL (single + multi-key)

**En tant que** client Redis
**Je veux** `DEL key [key ...]`
**Afin de** supprimer des clés.

### Comportement
- `DEL foo` → 1 si supprimée, 0 si n'existait pas
- `DEL foo bar baz` → nombre de clés effectivement supprimées
- Les suppressions sont idempotentes

### Critères d'acceptation
- `aerospike.Client.Delete()` renvoie un `bool` : `true` si le record existait, `false` sinon → compter les `true`
- Multi-key en parallèle avec `BatchOperate` si disponible, sinon goroutines + errgroup
- Si une delete échoue à cause d'un timeout : toute la commande échoue

### Tests
- DEL d'une clé présente
- DEL d'une clé absente
- DEL multi-key avec mix
- Vérifier qu'après DEL, GET retourne nil

---

## US-03.8 — Script de smoke test phpredis

**En tant que** mainteneur
**Je veux** un script PHP minimal qui valide que les 4 commandes fonctionnent avec phpredis
**Afin de** détecter les incompatibilités de protocole avec le vrai client cible.

### Critères d'acceptation
- Script `test/smoke/phpredis_test.php` :
  ```php
  $r = new Redis();
  $r->connect('127.0.0.1', 6379);
  assert($r->ping() === '+PONG' || $r->ping() === true);
  assert($r->set('smoke:1', 'hello') === true);
  assert($r->get('smoke:1') === 'hello');
  assert($r->exists('smoke:1') === 1);
  assert($r->del('smoke:1') === 1);
  assert($r->get('smoke:1') === false);
  // TTL
  assert($r->set('smoke:2', 'ttl', ['ex' => 2]) === true);
  assert($r->ttl('smoke:2') <= 2 && $r->ttl('smoke:2') > 0);
  // NX/XX
  assert($r->set('smoke:3', 'a', ['nx']) === true);
  assert($r->set('smoke:3', 'b', ['nx']) === false);
  echo "All smoke tests passed\n";
  ```
- Un `docker-compose.yaml` dans `test/smoke/` qui lance Aerodis + Aerospike + un container PHP avec phpredis
- Target `make smoke` qui tourne ce scénario
- Intégré dans la CI comme job séparé (optionnel au départ, bloquant plus tard)

### Notes
- TTL est dans l'EPIC 05 — le test `TTL` peut être ajouté plus tard, ou skippé ici si pas encore implémenté
- Ce script devient la référence de compatibilité : toute régression le fait péter immédiatement
