# EPIC 02 — RESP Server Core

**Objectif** : Exposer un serveur TCP qui parle RESP3, gère le handshake des clients Redis (phpredis, predis, go-redis, redis-cli), et dispatche les commandes vers un registre de handlers. À la fin de cet EPIC, `redis-cli -p 6379 PING` répond `PONG`.

**Hors scope** : aucune commande de données réelle — juste le protocole et les commandes meta.

**Dépendances** : EPIC 00.

**Definition of Done de l'EPIC** :
- `redis-cli -p <port> PING` → `PONG`
- `redis-cli -p <port> HELLO 3` → réponse RESP3 valide avec `proto: 3`
- `redis-cli -p <port> CLIENT SETNAME foo` → `OK`, puis `CLIENT GETNAME` → `foo`
- `redis-cli -p <port> QUIT` ferme proprement la connexion
- Une commande inconnue renvoie `ERR unknown command` formatée correctement
- Graceful shutdown sur SIGTERM / SIGINT : drain des connexions actives avec timeout configurable
- Tests d'intégration avec `go-redis/v9` côté client qui se connecte au serveur

---

## US-02.1 — Listener TCP et cycle de vie du serveur

**En tant que** opérateur
**Je veux** un serveur TCP qui démarre et s'arrête proprement
**Afin de** l'intégrer dans systemd sans laisser de connexions zombies.

### Critères d'acceptation
- Package `internal/server` avec une fonction `Run(ctx context.Context, cfg *config.Config, deps Deps) error`
- Le serveur écoute sur `cfg.Server.Bind:cfg.Server.Port`
- À la réception de `ctx.Done()` : arrête d'accepter de nouvelles connexions, attend la fin des connexions actives avec `cfg.Server.ShutdownTimeout`, puis force la fermeture
- `main.go` utilise `signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)`
- Log au démarrage : `listening on %s`
- Log à l'arrêt : `shutdown complete (active=%d drained=%d)`

### Notes techniques
- `redcon.NewServer(...)` retourne un `*redcon.Server` — attention, il faut câbler sa méthode `Close()` sur le signal de shutdown
- Ne pas oublier de close le `aero.Client` après le serveur

### Tests
- Unitaire : démarrer le serveur sur port 0 (OS assigne), connecter un `net.Dial`, envoyer un signal d'arrêt, vérifier la fermeture propre
- Vérifier qu'une connexion active est drain avant fermeture (injecter une commande qui sleep)

---

## US-02.2 — Intégration redcon et dispatcher de commandes

**En tant que** développeur
**Je veux** un registre de handlers de commandes centralisé
**Afin d'** ajouter de nouvelles commandes sans toucher au code du serveur.

### Interface cible

```go
package commands

type Handler func(ctx context.Context, conn Conn, args [][]byte)

type Registry struct {
    handlers map[string]Handler
    mu       sync.RWMutex
}

func NewRegistry() *Registry
func (r *Registry) Register(name string, h Handler)
func (r *Registry) Dispatch(ctx context.Context, conn Conn, cmd string, args [][]byte)
```

### Critères d'acceptation
- `Conn` est une interface étroite qui wrappe `redcon.Conn` pour facilité de mock :
  ```go
  type Conn interface {
      WriteString(s string)
      WriteBulk(b []byte)
      WriteBulkString(s string)
      WriteInt(i int64)
      WriteArray(n int)
      WriteNull()
      WriteError(msg string)
      WriteMap(n int)         // RESP3
      SetContext(v any)
      Context() any
      RemoteAddr() string
      Close() error
  }
  ```
- Noms de commandes case-insensitive (normalisés en uppercase à l'enregistrement et au dispatch)
- Commande inconnue : `WriteError("ERR unknown command '<NAME>'")`
- Handler wrappé avec recover pour éviter qu'un panic tue le serveur
- Chaque handler est timed : durée + statut push vers métriques (hook à prévoir, voir EPIC 04)

### Tests
- Table-driven : enregistrer des handlers factices, dispatcher diverses commandes, vérifier les appels
- Test du recover : handler qui panic, vérifier que le serveur reste up et que le client reçoit une erreur

---

## US-02.3 — Commande PING

**En tant que** client Redis
**Je veux** pouvoir envoyer `PING` ou `PING "msg"`
**Afin de** vérifier que la connexion est vivante.

### Critères d'acceptation
- `PING` → `PONG` (simple string)
- `PING msg` → `msg` (bulk string)
- Erreur si plus d'un argument

### Tests
- Handler unitaire avec un mock `Conn`
- Intégration : `redis-cli PING` et `redis-cli PING hello`

---

## US-02.4 — Commande HELLO (négociation RESP3)

**En tant que** client Redis moderne (phpredis, go-redis v9)
**Je veux** pouvoir négocier le protocole RESP3 via `HELLO`
**Afin que** le bridge soit utilisable par les clients récents.

### Forme de la commande
```
HELLO [proto [AUTH user password] [SETNAME name]]
```

### Réponse attendue (Map RESP3)
```
server:  "aerodis"
version: "0.1.0"
proto:   3   (ou 2 selon demande)
id:      <client id>
mode:    "standalone"
role:    "master"
modules: []
```

### Critères d'acceptation
- Supporte `HELLO`, `HELLO 2`, `HELLO 3`
- Refuse `HELLO 4` avec `NOPROTO unsupported protocol version`
- Si `AUTH user pwd` fourni : délègue à la commande AUTH (voir EPIC 06) — en v1 accepter n'importe quoi si auth non configurée
- Si `SETNAME foo` fourni : définit le nom du client pour cette connexion
- Stocke la version de proto négociée dans le contexte de connexion (`conn.SetContext`)
- L'ID de connexion est incrémental, thread-safe (atomic counter)

### Tests
- Unitaires : chaque forme de HELLO, y compris erreurs
- Intégration : connexion avec `go-redis/v9` (qui envoie HELLO 3 automatiquement), vérifier que ça réussit

---

## US-02.5 — Commande CLIENT (sous-commandes essentielles)

**En tant que** client Redis
**Je veux** que les commandes `CLIENT SETNAME/GETNAME/ID/SETINFO/NO-EVICT` fonctionnent
**Afin que** mon client Redis ne crashe pas pendant le handshake.

### Sous-commandes à supporter

| Sous-commande | Comportement |
|---|---|
| `CLIENT SETNAME name` | stocke dans le contexte, retourne `OK` |
| `CLIENT GETNAME` | retourne le nom ou nil |
| `CLIENT ID` | retourne l'ID numérique de la connexion |
| `CLIENT SETINFO lib-name \| lib-ver value` | stocke dans le contexte, retourne `OK` (informationnel) |
| `CLIENT NO-EVICT ON\|OFF` | retourne `OK` (no-op en v1, pas d'éviction côté bridge) |
| `CLIENT LIST` | minimal : une ligne par connexion active avec ID/addr/name |
| `CLIENT GETREDIR` | retourne `-1` (pas de redirection tracking) |

### Critères d'acceptation
- Sous-commande inconnue : `ERR Unknown CLIENT subcommand '<NAME>'`
- Tests unitaires par sous-commande
- Test d'intégration : scenario handshake complet `HELLO 3` → `CLIENT SETNAME` → `CLIENT ID` → `CLIENT GETNAME`

### Notes techniques
- phpredis envoie `CLIENT SETINFO lib-name phpredis` et `CLIENT SETINFO lib-ver 6.x.x` — si ça échoue, le driver peut râler. Retourner `OK` silencieusement est safe.

---

## US-02.6 — Commande QUIT

**En tant que** client Redis
**Je veux** pouvoir envoyer `QUIT` pour fermer proprement
**Afin d'** éviter des RST TCP côté serveur.

### Critères d'acceptation
- `QUIT` répond `OK` puis ferme la connexion
- La fermeture doit être propre : flush du writer avant close
- Décrémente le compteur de connexions actives

### Tests
- Intégration : `redis-cli QUIT` renvoie OK et ferme

---

## US-02.7 — Gestion des commandes inconnues

**En tant que** opérateur
**Je veux** qu'une commande non supportée retourne une erreur claire
**Afin que** les clients ne restent pas bloqués en attente.

### Critères d'acceptation
- Format exact : `ERR unknown command '<NAME>', with args beginning with: '<ARG1>', '<ARG2>', ...`
- Respecte le format Redis pour compat clients
- Log au niveau `debug` pour détecter les commandes demandées par les clients dont on pourrait vouloir l'implémentation
- Metric `aerodis_unknown_commands_total{command="..."}` (voir EPIC 04)

### Tests
- Unitaire : dispatcher une commande `BOGUS foo bar`, vérifier le format exact de l'erreur

---

## US-02.8 — Tests d'intégration avec go-redis

**En tant que** mainteneur
**Je veux** valider le handshake complet avec un vrai client Redis Go
**Afin de** détecter les subtilités de protocole qu'un test unitaire rate.

### Critères d'acceptation
- Test d'intégration qui démarre le serveur sur port 0, crée un client `go-redis/v9`, exécute :
  - `client.Ping(ctx)` → PONG
  - `client.ClientID(ctx)` → > 0
  - `client.ClientSetName(ctx, "aerodis-test")` → OK
  - `client.ClientGetName(ctx)` → "aerodis-test"
- Tag `//go:build integration`
- Pas besoin d'Aerospike pour ces tests (utiliser un mock ou pas de backend — les commandes testées n'interagissent pas avec Aero)

### Tests supplémentaires bienvenus
- Connexion avec 100 clients concurrents, tous ping simultanément
- Vérifier que `CLIENT ID` retourne des IDs uniques
