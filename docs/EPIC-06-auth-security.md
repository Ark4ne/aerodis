# EPIC 06 — Authentication & Security

**Objectif** : Sécuriser l'accès à Aerodis. En v1 : AUTH par mot de passe unique (style Redis legacy) et TLS optionnel. ACL multi-utilisateurs renvoyé en v1.1 si besoin.

**Hors scope v1** : ACL fins (Redis 6+ avec users/groups/keys patterns), AAD/OIDC.

**Dépendances** : EPIC 02.

**Definition of Done de l'EPIC** :
- `AUTH <password>` fonctionne si mot de passe configuré
- Toute commande (hors `PING`, `AUTH`, `HELLO`, `QUIT`) refusée avant authentification avec `NOAUTH Authentication required.`
- TLS activable via config, avec cert/key sur disque
- Tests d'intégration avec AUTH ON/OFF

---

## US-06.1 — Commande `AUTH` (single password)

**En tant que** opérateur
**Je veux** forcer un mot de passe sur Aerodis
**Afin d'** éviter les accès non autorisés sur un port exposé.

### Comportement Redis
- `AUTH password` : auth avec le password (legacy)
- `AUTH user password` : auth avec user + password (Redis 6 ACL)
  - En v1 : ignorer `user`, ne valider que le password (accepter n'importe quel user sur le password commun)
- Si aucun password n'est configuré côté serveur : `ERR Client sent AUTH, but no password is set.`
- Si password incorrect : `WRONGPASS invalid username-password pair`
- Si password correct : `OK`

### Critères d'acceptation
- Configuration : `cfg.Server.Auth.Password` (string) ; vide = pas d'auth requise
- Le flag `authenticated bool` est stocké dans le contexte de connexion (`conn.Context`)
- Comparaison de password en **temps constant** (`subtle.ConstantTimeCompare`) pour éviter les timing attacks
- Log warn à chaque `WRONGPASS` avec `remote_addr` (utile pour détecter un brute-force)

### Tests
- Table-driven :
  - Sans password configuré + `AUTH xxx` → erreur explicite
  - Avec password configuré + `AUTH correct` → OK
  - Avec password configuré + `AUTH wrong` → WRONGPASS
  - `AUTH` sans argument → erreur syntaxe

---

## US-06.2 — Middleware de garde d'authentification

**En tant que** opérateur
**Je veux** que toutes les commandes sensibles refusent une connexion non authentifiée
**Afin que** l'AUTH ne soit pas contournable.

### Critères d'acceptation
- Wrapper `requireAuth(h Handler) Handler` appliqué à tous les handlers sauf la whitelist
- Whitelist : `PING`, `AUTH`, `HELLO`, `QUIT`, `COMMAND`, `RESET`
- Si `cfg.Server.Auth.Password == ""` : bypass total de la garde (mode dev)
- Réponse : `NOAUTH Authentication required.`

### Tests
- Sans AUTH : `GET foo` → `NOAUTH`
- Après AUTH : `GET foo` → fonctionne
- `PING` sans AUTH : fonctionne (whitelist)

---

## US-06.3 — Authentification via `HELLO`

**En tant que** client moderne (go-redis, phpredis 5+)
**Je veux** pouvoir m'authentifier directement dans `HELLO`
**Afin de** faire l'auth en un round-trip.

### Comportement
- `HELLO 3 AUTH user password SETNAME myapp` : auth + négociation proto + nom en une commande
- Si AUTH échoue : réponse d'erreur standard `WRONGPASS`
- Si AUTH réussit : répondre la Map HELLO normale

### Critères d'acceptation
- Parser d'arguments de HELLO robuste (options dans n'importe quel ordre)
- Réutilise la logique d'auth de US-06.1 (pas de duplication)
- Test : un client `go-redis` avec `Options{Password: "..."}` se connecte en une commande

---

## US-06.4 — TLS (optionnel, activable)

**En tant que** opérateur
**Je veux** pouvoir exposer Aerodis en TLS
**Afin de** chiffrer le trafic si le bridge n'est pas en localhost.

### Configuration

```yaml
server:
  tls:
    enabled: false
    cert_file: "/etc/aerodis/tls/cert.pem"
    key_file: "/etc/aerodis/tls/key.pem"
    client_ca_file: ""   # optionnel : mTLS si non vide
    min_version: "1.3"
```

### Critères d'acceptation
- Si `tls.enabled`, le listener utilise `tls.Listen(...)` avec la config
- Support TLS 1.3 minimum (pas de fallback TLS 1.2 par défaut — configurable si vraiment besoin)
- Rotation des certs : pas de hot reload en v1 (restart nécessaire) — à noter dans le runbook
- Si `client_ca_file` non vide : require and verify client cert (mTLS)

### Tests
- Intégration : démarrer avec cert self-signed, connecter go-redis avec `TLSConfig: {InsecureSkipVerify: true}`, commandes fonctionnent
- mTLS : avec CA configurée, un client sans cert → connexion refusée

### Notes techniques
- Générer des certs self-signed pour les tests : `openssl` dans le setup des tests
- Attention à ne pas stocker les certs dans le repo Git

---

## US-06.5 — Rate limiting basique (bonus)

**En tant que** opérateur
**Je veux** limiter le nombre de tentatives AUTH par IP
**Afin de** ralentir les brute-force.

### Critères d'acceptation
- Compteur en mémoire `map[string]*rateLimiter` keyé par IP
- Fenêtre glissante : 10 tentatives AUTH échouées / 1 minute / IP
- Après seuil : `AUTH` rejeté avec `ERR too many auth attempts, try again later` pendant 1 minute
- Log warn à chaque blocage
- Configurable via `cfg.Server.Auth.RateLimit.{MaxAttempts, Window, BlockDuration}`

### Tests
- 11 AUTH wrong depuis la même IP → la 11ème retourne l'erreur de rate limit
- Après la fenêtre, les tentatives sont de nouveau acceptées

### Notes
- En v1, garder simple : pas de persistence du compteur (reset au restart acceptable)
- Si besoin de distributed rate limit plus tard → Aerospike peut stocker ça lui-même
