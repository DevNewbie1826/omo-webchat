# PROJECT KNOWLEDGE BASE

**Generated:** 2026-08-29
**Commit:** cd19a9b
**Branch:** main

## OVERVIEW
omo-webchat: local chat web UI wrapping the `omo` CLI. Go 1.26 server (`gws` websocket dep) + React 18/Vite/Vitest SPA; built frontend is embedded into the single Go binary via `frontend/embed.go` (`fs.Sub(frontend.Dist, "dist")`).

## STRUCTURE
```
.
├── cmd/server/        # main.go entry: config.Load -> daemon.Start + api.New -> Handler()
├── cmd/omo-webchat-supervisor/  # Linux-only root supervisor for multi-user mode (docs: internal/AGENTS.md)
├── docs/multi-user.md # operator guide: deploy, IdP setup, roles, threat model
├── internal/          # every package but api/ routes to internal/AGENTS.md
│   ├── api/           # HTTP/WS boundary: route table + authz policies, embedded SPA, fs handlers (own AGENTS.md)
│   ├── session/       # chat session lifecycle, history, activity
│   ├── omorpc/        # omo RPC client and engine lifecycle
│   ├── cursorstore/   # persisted chats and workspaces (atomic temp+rename, mode 0600)
│   ├── identity/      # users, teams, grants, roles, change feed
│   ├── accounts/      # per-user OS accounts, project folders, skills and settings (multi-user)
│   ├── engines/       # one omo engine per user: pool and owner resolution (multi-user)
│   ├── privhelper/    # typed client for the root supervisor (multi-user)
│   ├── credentials/   # shared provider keys and the loopback key proxy (multi-user)
│   ├── atomicfile/    # durable atomic JSON writes
│   ├── daemon/        # background daemon (stub off darwin/Linux)
│   ├── config/        # flags + config; legacy env GAJAE_PROVIDER as flag default
│   └── auth/          # token auth, memory-only tokens
├── frontend/
│   ├── embed.go       # embeds frontend/dist into Go binary
│   └── src/           # SPA (own AGENTS.md); lib/ = transport, features/split/ = split-view chat
└── test/
    ├── mock-pi/       # mock-pi.mjs: executable RPC/reconnect contract fixture used by Go tests
    ├── container/     # multi-user E2E: bun test against the real image, scenarios 0-10
    └── install_checksum_test.sh
```

## WHERE TO LOOK
| Task | Location | Notes |
|------|----------|-------|
| Session lifecycle / omo subprocess | internal/session, internal/omorpc | Manager/Session, RPC client and engine lifecycle |
| HTTP routes / WS endpoints | internal/api | route tables (routes_*.go), policies (authz.go), mux (router.go) |
| Persistence format | internal/cursorstore | senpi->omo rename at read time |
| Multi-user: users, roles, accounts, engines | internal/identity, internal/accounts, internal/engines | operator guide: docs/multi-user.md |
| Multi-user container E2E | test/container | docker/entrypoint.sh starts the supervisor, then the server |
| Frontend transport (api/ws/chatWs) | frontend/src/lib | sanitize + reconnect contracts |
| Split-view chat UI | frontend/src/features/split | pane tree, session reconciliation |
| RPC contract fixture | test/mock-pi/mock-pi.mjs | consumed by Go tests |

## CODE MAP
| Symbol | Type | Location | Role |
|--------|------|----------|------|
| session.Manager / Session | types | internal/session | high-reference chat session boundary |
| api.Server / New / Handler / Run | type+funcs | internal/api | HTTP/WS server boundary |
| cursorstore.Store | type | internal/cursorstore | chat and workspace persistence |
| auth.SessionStore | type | internal/auth | cookie-token sessions and middleware |
| identity.Store / Authorizer | types | internal/identity | users, grants, project roles |
| accounts.Manager / engines.Pool | types | internal/accounts, internal/engines | OS accounts and per-user engines |
| useChatSession | hook | frontend/src | session + history reconciliation |
| chatPaneTestHarness | helper | frontend/src/features/split | pane test harness |

## CONVENTIONS
- Chat engine is a subprocess, not a library: always drive `omo --mode rpc` over its frame protocol.
- Store persists projects under `senpi` key; renamed to `omo` at read time without mutating storage.
- Provider flag default may come from legacy env `GAJAE_PROVIDER`.
- Auth token is memory-only: server restart forces re-login.
- Serving rejects an empty password unless `--oidc-issuer` is set; `--stop`/`--status` exempt. Default bind is loopback.
- Client IP is always RemoteAddr - XFF headers ignored by design.
- Multi-user mode (`--multi-user`, Linux, container image) puts each user's engine under its own OS account behind a root supervisor. OIDC without `--multi-user` is sso-dev: one shared engine, loopback only. Operator guide: `docs/multi-user.md`.
- Every REST route declares an authorization policy in its `routes_*.go` slice and `internal/api/authz.go` enforces it (rule: internal/api/AGENTS.md). Lock order: internal/AGENTS.md.

## ANTI-PATTERNS (THIS PROJECT)
- NEVER wrap `omo` in tmux or any multiplexer - direct `--mode rpc` only.
- NEVER run `npm test` (enters vitest watch mode) - use `npx vitest run`.
- NEVER trust X-Forwarded-For. The server has no TLS: terminate it in a proxy. Cookies get `Secure` and the `__Host-` name prefix exactly when `--public-url` is https.
- PR CI runs the Go suite on Linux (`go-linux`: `go vet`, `go test -race ./...`, then the supervisor's root tests under sudo) and Windows (`smoke-windows`); the frontend and container suites still run locally. Releases via GoReleaser on `v*` tags (CGO disabled, Node 22 in CI).

## UNIQUE STYLES
- Frontend: named exports only, no barrel files; all strings through `useT`; CSS prefix `th-`.
- Go lifecycle test files >500 LOC are intentional canon, not a smell.

## COMMANDS
```bash
make build                    # frontend ci+build, then go build -> bin/omo-webchat
make frontend|run|clean       # make run uses dev password `dev123`
go test ./...
go test -race ./internal/...
npx vitest run                # in frontend/
sh test/install_checksum_test.sh
bun test --isolate test/qa     # whole QA suite; per-file isolation (never --parallel: fixed-port fixtures)
```

## NOTES
- Sub-AGENTS.md: internal/, internal/api, frontend/src, frontend/src/features/split, frontend/src/lib.
- Dirs without files route to parent: cmd/, test/, frontend/ root files -> this file; every internal/ package but api -> internal/AGENTS.md; frontend/src/{components,styles,i18n} and every features/ folder but split -> frontend/src/AGENTS.md.
- Concurrency/dispatch hotspots: chat process manager, api router/ws, useChatSession history reconciliation, FileBrowser upload/cancel/focus flows.
