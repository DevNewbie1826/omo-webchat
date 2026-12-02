# INTERNAL PACKAGES

Server-side Go internals. `api/` has its own AGENTS.md; this file covers the packages below plus conventions shared across all of them.

## STRUCTURE
```
internal/
├── api/          # HTTP + WebSocket boundary (own AGENTS.md)
├── atomicfile/   # durable atomic JSON file writes
├── auth/         # in-memory cookie-token sessions and middleware
├── config/       # flag-first config loading and validation
├── cursorstore/  # persisted chats, workspaces, and migration
├── daemon/       # portable daemon facade and platform implementations
├── dirsync/      # directory durability helpers
├── fileid/       # file identity helpers
├── fileio/       # file opening helpers
├── identity/     # users, teams, grants, project roles, change feed
├── omorpc/       # omo RPC client, lifecycle, and protocol integration
├── procexec/     # process execution helpers
├── rpcwatch/     # RPC activity watchers
├── sendqueue/    # durable queued message storage
├── session/      # session lifecycle, history, and activity
├── adoptcopy/    # safe session adoption copies
├── coldhistory/  # on-demand cold session history
├── testfs/       # filesystem test helpers
├── wsbridge/     # WebSocket bridge and activity forwarding
└── wscontract/   # WebSocket frame contract types and parsing
```

## WHERE TO LOOK
| Task | Location | Notes |
|------|----------|-------|
| Persisted chats and workspaces | internal/cursorstore | `Load`/`LoadDir`/`StateDir`, `NewChatID`, `Chat`/`Workspace`/`Store` |
| Atomic JSON persistence | internal/atomicfile | Durable same-directory temporary write and rename |
| Daemon lifecycle and child handoff | internal/daemon | `Start`/`Stop`/`Status`/`PrepareChild`, `RemoveChildPIDFile` |
| CLI flags, env defaults, and validation | internal/config | `config.Load`; env vars are only flag defaults |
| Login sessions and middleware | internal/auth | `SessionStore.Create/Validate/Revoke/Authenticate/Middleware`, `SessionTTL` |
| omo RPC client and lifecycle | internal/omorpc | RPC connection, process lifecycle, and integration fixtures |
| Session lifecycle and history | internal/session | Session manager, history, and activity APIs |
| WebSocket bridge and frame contract | internal/wsbridge, internal/wscontract | Bridge handlers and contract-based frame parsing |
| Queued messages and cold history | internal/sendqueue, internal/coldhistory | Durable queue and on-demand history storage |
| Filesystem identity and durability | internal/fileid, internal/fileio, internal/dirsync | File identity, safe opens, and directory sync |
| Session adoption and filesystem fixtures | internal/adoptcopy, internal/testfs | Safe copies and test filesystem helpers |
| Process execution and RPC watching | internal/procexec, internal/rpcwatch | Platform process execution and RPC activity watches |
| Identity store and state file | internal/identity | `store.go`, `statefile.go`: `Open`, `Store.Put*`; `identity-v1.json` written via `atomicfile` at `0600`, memory swapped only after the write succeeds; `ErrCorrupt` on a bad file, never reset; strict schema decode, layouts stay opaque JSON |
| Project roles and authorization | internal/identity | `authorize.go`: `NewAuthorizer`, `Authorizer.ProjectRole/VisibleProjects`; max of grants, team grants capped at Editor, admin is implicit owner, disabled or unknown user or missing project is `RoleNone` |
| Identity change feed | internal/identity | `store.go`: `Store.Subscribe`, `Change`; callbacks run after the flush and outside the lock |

## CONVENTIONS
- `slog` for logging; errors wrapped with `%w`; context cancellation drives teardown.
- OS differences are filename-based (`*_darwin.go`, `*_linux.go`, `*_other.go`); unsupported platforms get stubs. When editing one side of a pair, check the other.
- State files are written atomically (temp file + rename) with mode `0600`.
- Cursorstore listings project persisted legacy records (`senpi` → `omo`) at read time and hide unsupported ones — storage is never mutated to match.

## ANTI-PATTERNS (THIS PROJECT)
- No TLS and no `Secure` cookie attribute anywhere — never expose the server without TLS termination in front.
- Client IP is `RemoteAddr` only; do not trust `X-Forwarded-For`.
- Session tokens are memory-only: a server restart logs users out. Do not persist them.
- Legacy env `GAJAE_PROVIDER` still loads (as a flag default); do not remove it silently.
- Do not assume daemon support off darwin/Linux — `daemon_other.go` is a stub.

## COMMANDS
```bash
go test ./...
go test -race ./internal/...
```
