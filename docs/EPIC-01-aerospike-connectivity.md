# EPIC 01 — Aerospike Connectivity

**Objectif** : Établir une couche propre et testable pour parler à Aerospike. À la fin de cet EPIC, on a un `aero.Client` qu'on peut mocker, qui sait se connecter, reconnecter, et qui expose des primitives CRUD bas niveau.

**Hors scope** : protocole RESP, commandes Redis, serveur TCP. On travaille uniquement côté Aerospike.

**Dépendances** : EPIC 00.

**Definition of Done de l'EPIC** :
- Un `aero.Client` qui expose `Get`, `Put`, `Exists`, `Delete`, `Touch`, `Operate` au minimum
- Traduction clé Redis plate → `(namespace, set, userKey)` Aerospike
- Health check fonctionnel
- Tests unitaires avec mock du client Aerospike
- Test d'intégration avec vrai Aerospike via testcontainers-go

---

## US-01.1 — Schéma et chargement de configuration

**En tant que** opérateur
**Je veux** configurer Aerodis via un fichier YAML et des variables d'environnement
**Afin de** ne pas hardcoder les credentials ni les endpoints.

### Schéma de config cible

```yaml
server:
  bind: "0.0.0.0"
  port: 6379
  max_connections: 10000
  read_timeout: 5s
  write_timeout: 5s
  shutdown_timeout: 30s

aerospike:
  hosts:
    - host: "127.0.0.1"
      port: 3000
  namespace: "reddlx"
  default_set: "kv"
  auth:
    user: ""
    password: ""
  timeouts:
    connect: 1s
    read: 500ms
    write: 500ms
  pool:
    max_connections_per_node: 300
    min_connections_per_node: 10

keymap:
  strategy: "prefix_split"  # ou "flat"
  separator: ":"
  fallback_set: "kv"

logging:
  level: "info"
  format: "json"

metrics:
  enabled: true
  bind: "127.0.0.1"
  port: 9121
```

### Critères d'acceptation
- Package `internal/config` avec une struct `Config` typée
- Chargement depuis YAML via `koanf` (préféré à viper : plus léger, moins magique)
- Override par variables d'env avec préfixe `AERODIS_` (ex: `AERODIS_AEROSPIKE_NAMESPACE=reddlx`)
- Validation : valeurs par défaut raisonnables, erreurs explicites si config invalide
- `config.Load(path string) (*Config, error)` avec path relatif ou absolu
- Flag CLI `--config` pour surcharger le path (par défaut `/etc/aerodis/aerodis.yaml` puis `./configs/aerodis.yaml`)

### Tests
- Table-driven : YAML minimal, YAML complet, YAML invalide, YAML inexistant
- Test d'override par env var
- Test de validation (port invalide, namespace vide, etc.)

---

## US-01.2 — Interface `aero.Client` et implémentation

**En tant que** développeur de handlers de commandes
**Je veux** une interface étroite pour parler à Aerospike
**Afin de** pouvoir mocker facilement dans les tests unitaires.

### Interface cible

```go
package aero

type Record struct {
    Value      []byte
    Generation uint32
    Expiration uint32 // TTL en secondes
}

type WriteOptions struct {
    TTL        time.Duration // 0 = pas de TTL, <0 = namespace default
    OnlyCreate bool          // NX
    OnlyUpdate bool          // XX
}

type Client interface {
    Get(ctx context.Context, ns, set, key string) (*Record, error)
    Put(ctx context.Context, ns, set, key string, value []byte, opts WriteOptions) error
    Exists(ctx context.Context, ns, set, key string) (bool, error)
    Delete(ctx context.Context, ns, set, key string) (existed bool, err error)
    Touch(ctx context.Context, ns, set, key string, ttl time.Duration) error
    Operate(ctx context.Context, ns, set, key string, ops ...Op) (*Record, error)
    Close() error
    Ping(ctx context.Context) error
}
```

### Critères d'acceptation
- Implémentation concrète dans `internal/aero/client.go` qui wrappe `aerospike.Client`
- Erreurs métier typées : `ErrKeyNotFound`, `ErrKeyExists`, `ErrGenerationMismatch`, `ErrTimeout`
- Traduction des `aerospike.ResultCode` vers ces erreurs dans un helper `translateError`
- Respect du `context.Context` : annulation propagée au client Aerospike via timeouts
- Pas de panic — toute erreur remontée proprement

### Notes techniques
- Le client Aerospike Go n'accepte pas directement un `context.Context`. Il faut simuler l'annulation via `BasePolicy.Timeout` calculé depuis le deadline du contexte, et surveiller `ctx.Done()` dans un goroutine qui close la connexion si le ctx expire avant.
- Garder les `WritePolicy`/`BasePolicy` statiquement configurées et ne pas les reconstruire à chaque appel (hot path)

### Tests
- Unitaires : vérifier la traduction des erreurs avec des mocks
- Vérifier que `WriteOptions.OnlyCreate` → `CREATE_ONLY` dans la policy
- Intégration : couverts en US-01.7

---

## US-01.3 — Cycle de vie de la connexion et reconnexion

**En tant que** opérateur
**Je veux** qu'Aerodis se reconnecte automatiquement si Aerospike redémarre
**Afin de** ne pas avoir à redémarrer le bridge.

### Critères d'acceptation
- Client Aerospike créé une seule fois au démarrage et partagé (le client Go gère son propre pool)
- Si Aerospike est indisponible au démarrage : retry exponentiel avec backoff (max 30s, log warn à chaque retry)
- Si Aerospike tombe en cours de vie : les commandes retournent une erreur RESP appropriée, et le client retente automatiquement (comportement natif du client Aerospike Go)
- Metric Prometheus `aerodis_aerospike_up{}` = 0/1 selon l'état

### Tests
- Intégration : démarrer Aerodis sans Aerospike, vérifier les retry de connexion
- Intégration : couper Aerospike pendant qu'Aerodis tourne, vérifier la reprise automatique

---

## US-01.4 — Health check Aerospike

**En tant que** opérateur
**Je veux** pouvoir vérifier que la connexion Aero est vivante
**Afin de** monitorer le service.

### Critères d'acceptation
- Méthode `Client.Ping(ctx)` qui tente un `INFO` trivial sur Aerospike
- Timeout court (par défaut 500ms)
- Utilisée par le `/healthz` (voir EPIC 04) et par la boucle de métriques

### Tests
- Mock qui renvoie OK → `Ping` renvoie `nil`
- Mock qui timeout → `Ping` renvoie `ErrTimeout`
- Intégration : `Ping` sur un vrai Aerospike

---

## US-01.5 — Traducteur de clés (key mapping)

**En tant que** utilisateur côté PHP
**Je veux** utiliser des clés Redis plates comme `post:12345`
**Afin que** le bridge les traduise en `(namespace, set, userKey)` Aerospike de façon cohérente.

### Stratégies à implémenter

**Strategy `flat`** (par défaut pour la simplicité) :
- Toute clé Redis va dans `(config.Aerospike.Namespace, config.Keymap.FallbackSet, clé)`
- Avantage : aucune contrainte sur le format des clés
- Inconvénient : un seul set Aerospike, perd la segmentation

**Strategy `prefix_split`** (recommandé pour REDDLX) :
- `post:12345` → `(reddlx, post, "12345")`
- `post:meta:12345` → `(reddlx, post, "meta:12345")` (seul le premier segment devient le set)
- `clésansprefixe` → `(reddlx, kv, "clésansprefixe")` (fallback)
- Configurable : liste de sets autorisés pour éviter la création sauvage de sets Aerospike

### Interface

```go
package keymap

type Translator interface {
    Translate(redisKey string) (namespace, set, userKey string)
}
```

### Critères d'acceptation
- Deux implémentations (`FlatTranslator`, `PrefixSplitTranslator`) derrière la même interface
- Choix pilote via config
- Tests table-driven couvrant les edge cases : clé vide, clé commençant par `:`, clé avec plusieurs `:`, préfixe inconnu

### Tests unitaires

```go
func TestPrefixSplitTranslator(t *testing.T) {
    tests := []struct {
        name             string
        input            string
        wantNs, wantSet  string
        wantKey          string
    }{
        {"post avec id", "post:12345", "reddlx", "post", "12345"},
        {"post avec sous-préfixe", "post:meta:12345", "reddlx", "post", "meta:12345"},
        {"pas de préfixe", "sanskey", "reddlx", "kv", "sanskey"},
        {"préfixe interdit", "random:xxx", "reddlx", "kv", "random:xxx"},
        {"vide", "", "reddlx", "kv", ""},
    }
    // ...
}
```

---

## US-01.6 — Tests unitaires avec mock du client Aerospike

**En tant que** développeur
**Je veux** pouvoir tester les handlers sans Aerospike réel
**Afin que** les tests unitaires soient rapides et déterministes.

### Critères d'acceptation
- Mock généré via `go.uber.org/mock` (gomock) ou écrit à la main (préféré si l'interface reste petite — ~8 méthodes)
- `internal/aero/mock/client.go` contient le mock
- Helper de test `NewMockClient(t *testing.T)` qui configure les attentes par défaut
- Les tests unitaires de l'EPIC 03 utilisent ce mock, pas le client réel

### Notes techniques
- Préférer un mock "main" court (switch sur un enum d'attentes) à gomock si l'interface reste stable : plus lisible, debug plus simple

---

## US-01.7 — Tests d'intégration avec testcontainers-go

**En tant que** mainteneur
**Je veux** tester contre un vrai Aerospike dans la CI
**Afin de** détecter les bugs de protocole qu'un mock ne verrait pas.

### Critères d'acceptation
- Package `test/integration/aero` avec un helper `StartAerospike(t *testing.T) *aero.Client`
- Utilise `testcontainers-go` pour démarrer un container `aerospike/aerospike-server-enterprise:latest` (ou CE)
- Fichier de conf minimal Aerospike monté dans le container (namespace `reddlx`, memory-only pour la vitesse des tests)
- Chaque test reçoit un namespace propre (ou truncate le set avant/après)
- Tag de build `//go:build integration` pour que `go test ./...` standard ne les lance pas
- Tests couvrent : connexion, Put+Get round-trip, TTL, Exists, Delete, NX/XX

### Notes techniques
- `testcontainers-go` permet de réutiliser le même container entre tests dans une même run → gros gain de temps
- Prévoir un `TestMain` qui décide si les tests doivent run (skip si `SKIP_INTEGRATION=1`)

### Tests cibles dans ce package
- `TestClient_PutGet_RoundTrip`
- `TestClient_Get_NotFound`
- `TestClient_Put_NX_ExistingKey`
- `TestClient_Put_XX_MissingKey`
- `TestClient_Delete_Idempotent`
- `TestClient_TTL_Expiration`
- `TestClient_Ping`
