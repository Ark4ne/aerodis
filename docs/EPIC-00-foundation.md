# EPIC 00 — Foundation

**Objectif** : Poser les fondations du projet — repo Go propre, outillage, conventions, CI fonctionnelle — pour que toutes les US suivantes partent d'une base saine.

**Hors scope** : Toute logique métier. On ne touche ni Aerospike ni RESP ici.

**Dépendances** : aucune.

**Definition of Done de l'EPIC** :
- `go build ./...` passe sur une machine vierge
- `go test ./...` passe (même si les tests ne couvrent que des placeholders)
- `golangci-lint run` passe sans warning
- La CI est verte sur la branche principale
- Un développeur nouveau peut cloner, `make setup && make test` et être opérationnel

---

## US-00.1 — Initialiser le module Go et la structure de projet

**En tant que** développeur Aerodis
**Je veux** une structure de projet Go conforme au standard layout
**Afin de** pouvoir ajouter du code dans des emplacements prévisibles.

### Structure cible

```
aerodis/
├── cmd/
│   └── aerodis/
│       └── main.go               # entrypoint, le + petit possible
├── internal/
│   ├── config/                   # chargement/validation de la config
│   ├── aero/                     # wrapper client Aerospike
│   ├── resp/                     # serveur RESP + dispatcher
│   ├── commands/                 # handlers par commande (GET, SET, ...)
│   └── server/                   # composition (wire-up) : assemble tout
├── pkg/                          # rien ici en v1 — uniquement si API publique
├── test/
│   └── integration/              # tests d'intégration (testcontainers)
├── configs/
│   └── aerodis.example.yaml
├── deploy/
│   ├── systemd/
│   └── docker/
├── docs/
├── .golangci.yml
├── .gitignore
├── Makefile
├── go.mod
├── go.sum
├── LICENSE
└── README.md
```

### Critères d'acceptation
- `go mod init github.com/ark4ne/aerodis` (ou namespace final)
- Go 1.23 minimum dans `go.mod`
- Les dossiers existent avec au minimum un `doc.go` ou un fichier placeholder pour que `go build ./...` passe
- `.gitignore` inclut `bin/`, `dist/`, `*.log`, `.env`, `coverage.out`

### Notes techniques
- `internal/` pour empêcher l'import externe du code interne — on ne publie pas d'API Go en v1
- `cmd/aerodis/main.go` ne fait QUE parser les flags et appeler `server.Run(ctx, cfg)`. Zéro logique dedans.

---

## US-00.2 — Configurer le linting et le formatage

**En tant que** développeur
**Je veux** un linter configuré et opinionné
**Afin d'** avoir une base de code homogène sans avoir à y penser.

### Critères d'acceptation
- `golangci-lint` configuré via `.golangci.yml`
- Linters activés au minimum : `govet`, `errcheck`, `staticcheck`, `gosimple`, `ineffassign`, `unused`, `gofmt`, `goimports`, `revive`, `gocritic`, `misspell`, `unparam`, `bodyclose`, `contextcheck`
- `make lint` tourne golangci-lint
- `make fmt` tourne `gofmt -s -w .` et `goimports -w .`

### Notes techniques
- Préférer `revive` à `golint` (déprécié)
- Activer `errorlint` pour forcer l'usage de `errors.Is` / `errors.As`

---

## US-00.3 — Mettre en place le Makefile et la structure de tests

**En tant que** développeur
**Je veux** des targets Make standard
**Afin de** ne pas retenir 12 commandes différentes.

### Targets à exposer
- `make setup` — `go mod download` + installe les outils dev (golangci-lint, etc.)
- `make build` — build le binaire dans `bin/aerodis`
- `make test` — tests unitaires uniquement (rapides)
- `make test-integration` — tests d'intégration (lents, nécessitent Docker)
- `make test-all` — les deux
- `make lint` — linting
- `make fmt` — formatage
- `make cover` — génère `coverage.out` et un rapport HTML
- `make run` — lance le binaire avec la config d'exemple
- `make clean` — nettoie `bin/`, `dist/`, `coverage.out`

### Critères d'acceptation
- Les tests unitaires sont dans `*_test.go` à côté du code (idiomatique Go)
- Les tests d'intégration sont taggés `//go:build integration` pour être exclus par défaut
- `make test` tourne en < 30s en local

---

## US-00.4 — Configurer la CI (GitLab CI)

**En tant que** développeur
**Je veux** une CI qui tourne sur chaque push
**Afin de** détecter les régressions avant le merge.

### Pipeline minimal
1. **lint** — `golangci-lint run`
2. **test** — `make test` avec coverage
3. **test-integration** — `make test-integration` (nécessite un service Aerospike en `services:` GitLab)
4. **build** — `make build` pour vérifier que le binaire se compile sur Linux amd64

### Critères d'acceptation
- `.gitlab-ci.yml` à la racine
- Cache Go modules (`~/go/pkg/mod`) pour accélérer les runs
- Artefact : binaire construit récupérable
- Le job `test-integration` utilise l'image `aerospike/aerospike-server` comme service GitLab
- Badges de statut dans le README

### Notes techniques
- Utiliser l'image officielle `golang:1.23-alpine` pour les jobs Go
- Coverage : viser 80% sur `internal/` (hors `main.go`)

---

## US-00.5 — Ajouter LICENSE, CONTRIBUTING et documentation de base

**En tant que** contributeur externe
**Je veux** comprendre comment contribuer au projet
**Afin de** soumettre des PR propres.

### Critères d'acceptation
- `LICENSE` (MIT ou Apache 2.0 — cohérent avec la licence de redcon et du client Aerospike)
- `CONTRIBUTING.md` : setup local, conventions de commit, processus de PR
- `README.md` complet : problème résolu, quickstart, lien vers la doc
- Conventions de commit : [Conventional Commits](https://www.conventionalcommits.org/) recommandé

---

## US-00.6 — Bootstrap du logger structuré

**En tant que** développeur
**Je veux** un logger prêt à l'emploi dès le démarrage
**Afin que** toutes les US suivantes puissent logger proprement.

### Critères d'acceptation
- Package `internal/logging` qui retourne un `*slog.Logger` configuré
- Format configurable : `text` (dev) ou `json` (prod)
- Level configurable : `debug`, `info`, `warn`, `error`
- Injection par contexte possible (`slog.With(...)`)
- Tests unitaires sur la création et les formats

### Notes techniques
- `log/slog` en stdlib (Go 1.21+), pas besoin de lib externe
- Éviter `log.Default()` partout dans le code — toujours injecter le logger
