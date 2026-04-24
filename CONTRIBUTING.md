# Contribuer à Aerodis

## Setup local

Prérequis :
- Go **1.23+**
- Docker (tests d'intégration)
- `make`

```bash
make setup
make test
```

## Structure

Voir `docs/EPIC-00-foundation.md` pour le layout et `CLAUDE.md` pour l'architecture cible.

## Conventions

- **Commits** : [Conventional Commits](https://www.conventionalcommits.org/). Exemples :
  - `feat(commands): add SET with NX/XX options`
  - `fix(aero): translate KEY_NOT_FOUND to ErrKeyNotFound`
  - `docs(epic-03): clarify SCAN cursor semantics`
  - `test(keymap): cover prefix_split edge cases`
- **Branches** : `feat/<court-nom>`, `fix/<court-nom>`
- **Langue** : documentation, commits et commentaires en **français** (cohérence avec `docs/`).
- **Linting** : `make lint` doit passer avant la PR.
- **Tests** : `make test` pour les unitaires (< 30s), `make test-integration` si les changements touchent Aerospike.

## Processus de PR

1. Créer une branche depuis `main`.
2. Implémenter en suivant l'US de `docs/EPIC-XX-*.md` ciblée.
3. `make fmt && make lint && make test-all` vert en local.
4. Ouvrir la PR en référençant l'US (ex. « clôt US-01.2 »).
5. Mettre à jour `ROAD.md` pour refléter l'avancement.
6. CI verte + review → merge.

## Priorités de design

Rappel des choix non négociables (voir `CLAUDE.md`) :
- Context-first sur toute opération bloquante.
- Pas de globals, injection par constructeur.
- `cmd/aerodis/main.go` reste minimal.
- `pkg/` vide en v1.
