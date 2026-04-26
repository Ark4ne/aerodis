# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project status

EPIC 00, 01, 02, 03, 04, 05, 06 and 07 have landed. See `ROAD.md` for live progress against every EPIC/US — update it when you close a story.

- **EPIC 01** delivers: `internal/config` (koanf + env), `internal/keymap` (flat/prefix_split), `internal/aero` (narrow `Client` interface wrapping aerospike-client-go v8, typed errors, `Connect` with exponential backoff, `Ping`), `internal/aero/mock` (manual mock), `test/integration/aero` (testcontainers-go).
- **EPIC 02** delivers: `internal/commands` (Registry + dispatcher with recover and hooks, narrow `Conn` interface adapting redcon, per-connection `ConnState` and `Tracker` for CLIENT LIST, `Meta` handlers for PING/HELLO/CLIENT/QUIT/COMMAND), `internal/resp` (TCP listener via redcon with graceful drain), `test/integration/resp` (go-redis/v9 handshake tests).
- **EPIC 03** delivers: KV handlers in `internal/commands/kv.go` (GET, SET with EX/PX/EXAT/PXAT/KEEPTTL/NX/XX, SETNX legacy alias, EXISTS multi-key via `BatchExists`, DEL multi-key parallèle), `aero.ErrInvalidRecord` and `WriteOptions.KeepTTL`, `aero.Client.ExistsMulti`. Integration suite `test/integration/kv` runs go-redis ↔ aerodis ↔ aerospike end-to-end. `test/smoke/` packages a phpredis container for `make smoke` (the real PHP client target).
- **EPIC 04** delivers: `internal/metrics` (central Prometheus registry + `WrapAero` decorator), `internal/httpapi` (`/metrics`, `/healthz`, `/healthz/live`, `/healthz/ready` with 1s health cache), `commands.Wrapper` (per-command logging + metrics, `capturingConn` to detect ok/nil/err), `commands.Stats` (atomic counters for INFO), `commands.Ops` handlers (INFO, DBSIZE, CONFIG GET/SET/RESETSTAT), `aero.Client.NamespaceObjects`. The `aerodis_aerospike_up` gauge stays in `internal/aero` to avoid an import cycle (`metrics → aero → metrics`); `server.Run` registers it on the central registry via `aero.RegisterMetrics(metrics.Registry())`.
- **EPIC 05** delivers extended commands in `internal/commands/` split files: `ttl.go` (TTL/PTTL/EXPIRE/PEXPIRE/EXPIREAT/PEXPIREAT/PERSIST), `multi.go` (MGET/MSET), `counter.go` (INCR/DECR/INCRBY/DECRBY with CAS via `WriteOptions.ExpectGeneration`, retry max 3), `scan.go` (TYPE, SCAN single-shot v1 over fallback set), plus SETEX/PSETEX/GETSET/GETEX/GETDEL in `kv.go`. New `aero.Client` methods: `GetHeader` (TTL without value), `GetMulti` (BatchGet), `ScanKeys` (uses `SendKey=true` writes). `WriteOptions.ExpectGeneration` toggles `GenerationPolicy=EXPECT_GEN_EQUAL`.
- **EPIC 07** delivers Laravel end-to-end validation: `test/e2e/docker-compose.yaml` (aerospike + aerodis + php/laravel), `test/e2e/php/phpredis_cache_test.php` (low-level phpredis assertions), `test/e2e/php/laravel-patch/app/Console/Commands/AerodisSmoke.php` (auto-discovered Artisan command exercising `Cache`, `Session`, `Cache::lock`, `RateLimiter`), `test/load/scenario.php` (pcntl_fork-based load test with p50/p95/p99 reporting), `docs/laravel-migration.md` (migration guide + mixed Redis/Aerodis strategy for Queue), Make target `make e2e`. The Laravel skeleton is bootstrapped on first run via `composer create-project` (the laravel-app/ directory ships only `.gitkeep`+`.gitignore`).
- **EPIC 06** delivers authentication & TLS: `internal/commands/auth.go` (AUTH handler with `subtle.ConstantTimeCompare`, in-memory `AuthRateLimiter` per-IP sliding window, `RequireAuth(registry, password)` chained on the Wrapper so `NOAUTH` is still observed), `ConnState.authenticated`, `Meta.Auth` wires HELLO AUTH through the same `verifyPassword`. `internal/resp/tls.go` exposes `BuildTLSConfig` + `Listen` (TLS 1.3 default, optional mTLS via `client_ca_file`). New config: `cfg.Server.Auth.{Password,RateLimit}` + `cfg.Server.TLS.*`. Empty password = dev mode (guard bypassed). Cert hot-reload not in v1 (restart required).

`server.Run` wires logger + aero (decorated for metrics) + heartbeat + HTTP API + RESP listener with Meta + KV (now with all EPIC-05 commands) + Ops handlers registered. The Registry's `SetWrapper` instruments every command transparently.

Planning docs, commits, and comments are written in **French**. Follow suit.

## What this is

Aerodis is a Go daemon that speaks the **Redis RESP3 wire protocol** on one side and the **Aerospike client protocol** on the other. Redis clients (phpredis, predis, go-redis, ...) connect to it as if it were Redis; reads/writes are translated to Aerospike operations. The trigger was the abandoned `aerospike/php-client` PHP extension — RESP3 is used as a universal compatibility layer rather than maintaining a fragile C extension.

Scope is deliberately narrow (v1): KV + TTL + counters + SCAN + handshake commands. No lists/sets/hashes/streams/pub-sub/Lua/transactions. Extend only on demonstrated need.

## Architecture (target, per docs/)

The layout is Go standard-project-layout with a hard rule that `cmd/aerodis/main.go` contains **no logic** — it parses flags and calls `server.Run(ctx, cfg)`. Everything else lives under `internal/`:

- `internal/config` — koanf-based YAML loader with `AERODIS_*` env overrides. The override map is **explicit** (see `envBindings`) to avoid ambiguity between nesting underscores and field-name underscores (`server.max_connections`). `AERODIS_AEROSPIKE_HOSTS` takes a comma-separated `host:port` list. Flag `--config` overrides the default search path (`/etc/aerodis/aerodis.yaml` then `./configs/aerodis.yaml`).
- `internal/aero` — narrow `Client` interface (`Get/Put/Exists/Delete/Touch/Operate/Ping/Close`) wrapping `aerospike-client-go/v8`. Errors are translated to typed sentinels (`ErrKeyNotFound`, `ErrKeyExists`, `ErrGenerationMismatch`, `ErrTimeout`) via a central `translateError`. `BasePolicy`/`WritePolicy`/`InfoPolicy` are built once and shallow-copied per call to apply the per-request timeout. Single bin name `v` (`aero.ValueBin`) holds the value. `aero.Connect` performs bootstrap with exponential backoff (max 30s) and updates the `aerodis_aerospike_up` gauge.
- `internal/resp` — TCP listener and dispatcher on top of `tidwall/redcon`.
- `internal/commands` — one handler per Redis command. Handlers depend on `aero.Client` (the interface) so they mock cleanly.
- `internal/server` — composition root; wires config → aero client → resp server → commands.
- `internal/keymap` — `Translator` interface with two impls: `flat` (everything into `(ns, fallback_set, key)`) and `prefix_split` (`post:12345` → `(ns, "post", "12345")`, with an allowlist of sets). Strategy chosen via config.
- `test/integration` — `//go:build integration`-tagged, uses `testcontainers-go` to spin up a real Aerospike.

Critical architectural conventions enforced across EPICs:

- **Context-first**: every blocking operation takes `context.Context`. The Aerospike Go client doesn't natively honor `ctx`; simulate cancellation by computing `BasePolicy.Timeout` from the deadline and watching `ctx.Done()` in a goroutine that closes the connection on expiry.
- **No globals, constructor injection.** Never reach for `log.Default()` — inject a `*slog.Logger` (see `internal/logging`).
- **Functional options** for config structs.
- **Graceful shutdown** via `signal.NotifyContext` + `context.WithCancel`, honoring `server.shutdown_timeout`.
- **Table-driven tests**; integration tests gated by the `integration` build tag.
- `pkg/` stays empty in v1 — no public Go API is committed to yet.

## EPIC ordering

EPICs in `docs/` are **strictly sequential** — do not start EPIC N+1 until the critical user stories of EPIC N are green. Dependency graph:

```
00 → 01 ─┐
00 → 02 ─┴→ 03 → 04 ─┐
                    ├→ 07
         03 ──→ 05  │
         02 ──→ 06  │
                    └→ 08 (depends on all)
```

When asked to implement a user story, first check the EPIC file for the story's acceptance criteria — they are the spec.

## Commands (once EPIC 00 lands)

The Makefile is part of US-00.3 and exposes these targets (assume these are the canonical entry points — don't invoke `go build` / `go test` directly if a Make target covers the case):

- `make setup` — `go mod download` + install dev tools (golangci-lint, ...)
- `make build` — produce `bin/aerodis`
- `make test` — unit tests only; must stay under 30s locally
- `make test-integration` — integration tests (Docker required, `//go:build integration`)
- `make test-all` — both
- `make lint` / `make fmt` — golangci-lint / `gofmt -s -w . && goimports -w .`
- `make cover` — `coverage.out` + HTML report
- `make run` — start the binary with the example config
- `make clean`

Running a single unit test: `go test ./internal/<pkg> -run TestName -v`. A single integration test: `go test -tags integration ./test/integration/... -run TestName -v`. Set `SKIP_INTEGRATION=1` to skip integration `TestMain` gates.

## Tech stack (locked in by docs)

- Go **1.23+** in `go.mod` (1.26+ per README preference)
- RESP server: `tidwall/redcon`
- Aerospike client: `aerospike/aerospike-client-go/v8`
- Config: `knadh/koanf` (preferred over viper — "lighter, less magic")
- Logs: `log/slog` (stdlib)
- Metrics: `prometheus/client_golang`, exposed on a separate bind (default `127.0.0.1:9121`)
- Tests: `testing` + `testify/require` + `testcontainers-go`
- Lint: `golangci-lint` with `govet, errcheck, staticcheck, gosimple, ineffassign, unused, gofmt, goimports, revive, gocritic, misspell, unparam, bodyclose, contextcheck, errorlint`

## Done criteria for v1 (from README)

- Laravel `Cache::put()` / `Cache::get()` works against Aerodis as a Redis backend (validated end-to-end in EPIC 07).
- `GET/SET/EXISTS/DEL` benchmark ≥ 80% of native Redis perf.
- Integration tests green in CI against a real Aerospike via testcontainers.
- systemd-deployable on bare metal with healthcheck + Prometheus metrics.