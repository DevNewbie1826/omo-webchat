# INTERNAL PACKAGES

Server-side Go internals. `api/` has its own AGENTS.md; this file covers the packages below plus conventions shared across all of them.

## STRUCTURE
```
internal/
├── accounts/     # per-user OS accounts, project folders, skills and settings (multi-user)
├── api/          # HTTP + WebSocket boundary (own AGENTS.md)
├── atomicfile/   # durable atomic JSON file writes
├── auth/         # in-memory cookie-token sessions and middleware
├── config/       # flag-first config loading and validation
├── credentials/  # shared provider keys and the loopback key proxy (multi-user)
├── cursorstore/  # persisted chats, workspaces, and migration
├── daemon/       # portable daemon facade and platform implementations
├── dirsync/      # directory durability helpers
├── engines/      # one omo engine per user: pool and owner resolution (multi-user)
├── fileid/       # file identity helpers
├── fileio/       # file opening helpers
├── identity/     # users, teams, grants, project roles, change feed
├── oidc/         # OIDC relying party: discovery, PKCE login, sealed login transactions
├── omorpc/       # omo RPC client, lifecycle, and protocol integration
├── privproto/    # wire contract for the root supervisor (cmd/omo-webchat-supervisor)
├── privhelper/   # typed server-side root-supervisor client and fake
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
| Live WS access revocation | internal/wsbridge | `access_revocation.go`: an identity `Change` wakes every socket's role recheck on its run loop (lost access -> one `access_revoked` + detach, socket kept; changed role -> `access.changed`; inactive user -> error + close 4401); `CloseTokens` closes revoked tokens' sockets (4401), wired in sso-dev/multi-user only by `api.closeRevokedSockets`. `session.Manager.SubscribeActivity` takes a `visible` predicate (nil shows nothing) |
| Supervisor wire protocol | internal/privproto | `protocol.go`: NDJSON `{id, op, args}` -> `{id, ok, result\|error}`, `ParseRequest`, `DecodeArgs`; unknown fields and trailing data are rejected, 24-op allowlist (`knownOps`), `engine.exited` event, 32 MiB frame cap. `validate.go`, `args.go`: `omo-u-`/`omo-[upt]-` name patterns, absolute clean paths |
| Supervisor client and fake | internal/privhelper | `client.go`, `client_ops.go`, `client_events.go`: context-bounded typed calls and event reconnect/resubscribe; `fake.go`: recorded calls, programmable results/failures and events |
| Root supervisor daemon | cmd/omo-webchat-supervisor | Linux-only, must run as root. `main_linux.go`, `server_linux.go`: root-owned strict JSON config (`/etc/omo-webchat/supervisor.json`), unix socket `root:<server user's group>` `0660`, `SO_PEERCRED` uid must equal the server user's or the connection is closed before any frame. `main_other.go` prints `unsupported` and exits 2 |
| Supervisor ACLs and descriptors | cmd/omo-webchat-supervisor | `acl_linux.go`: `setfacl -P` (`-L` for a file) on `/proc/self/fd/3`, the target pinned by openat2 `RESOLVE_BENEATH\|NO_SYMLINKS`; an engine's rpc directory is never widened (`paths.go`). `fdio_linux.go` is the only file that creates raw descriptors, all `O_CLOEXEC`; `nocloexec_test.go` statically rejects `unix.Dup` and ACL xattr calls |
| Supervisor accounts, engines, file ops | cmd/omo-webchat-supervisor | `accounts_linux.go`: group and user lifecycle. `engine_linux.go`, `events_linux.go`: engines spawned `setsid` under the user's dropped credentials, reaped with `engine.exited`. `files_linux.go`, `worker_linux.go`: file ops run in a dropped-uid child |
| Accounts and projects | internal/accounts | `provision.go`: `Manager.Provision` creates an `omo-u-<hash>` account with a UID from `--uid-range`; the local admin gets none (`ErrLocalUser`). `startup.go`: `Startup` probes ACL support on the state, homes and root directories, then rematerializes saved groups and accounts. `projects.go`, `project_lifecycle.go`: project folders. `resource_*.go`, `settings_*.go`: skills, packages and engine settings |
| Per-user engines | internal/engines | `pool.go`: `Pool` starts one engine per user under `MaxEngines` and evicts an idle one at the cap. `resolve.go`: `ChatOwner` is the takeover owner, else the creator, else `local`; `SessionEngines` refuses `local` (`ErrOwnerRequired`), so those chats need a takeover |
| Shared provider keys | internal/credentials | `store.go`: keys live in the state directory (`0600`) and the admin API never returns them. `proxy.go`: `Proxy` answers loopback callers only and adds the real key upstream; engines hold a placeholder |
| OIDC sign-in | internal/oidc | `provider.go`: `RelyingParty` discovers with backoff, uses PKCE S256, checks nonce and `azp`, and reads claims from the ID token only. `txn.go`: sealed login transaction and `SanitizeReturnTo` |

## CONVENTIONS
- `slog` for logging; errors wrapped with `%w`; context cancellation drives teardown.
- OS differences are filename-based (`*_darwin.go`, `*_linux.go`, `*_other.go`); unsupported platforms get stubs. When editing one side of a pair, check the other.
- State files are written atomically (temp file + rename) with mode `0600`.
- Supervisor descriptors: create them only in `cmd/omo-webchat-supervisor/fdio_linux.go` with `O_CLOEXEC`; never `Dup` or write ACL xattrs directly. `nocloexec_test.go` enforces this by name, so aliased imports escape it.
- Lock order, as the code states it. Sessions: `Session.lifecycleMu -> Manager.mu -> broadcaster.mu`, none held across RPC or cursorstore I/O (`internal/session/manager.go`); `Manager.mu -> Store.mu` with a leaf resolver (`internal/session/overview_projection.go`). API: `engineLifecycle.mu`, then identity reads and `Pool.mu`, with no call back into the lifecycle (`internal/api/engine_lifecycle.go`); `adoptionMu` before `chatLifecycleMu` (`internal/api/enrollment.go`). Leaves: `Pool.mu` runs no launcher, account or activity call (`internal/engines/pool.go`), and `identity.Store.mu` guards pure update closures while subscribers run after unlock (`internal/identity/store.go`).
- Cursorstore listings project persisted legacy records (`senpi` → `omo`) at read time and hide unsupported ones — storage is never mutated to match.

## ANTI-PATTERNS (THIS PROJECT)
- Terminate TLS in a proxy; the server speaks plain HTTP. The session cookie is `__Host-th_session` with `Secure` only when `--public-url` is https (`secureCookies` in `internal/api/auth.go`), so set it to the public https address.
- Client IP is `RemoteAddr` only; do not trust `X-Forwarded-For`.
- Session tokens are memory-only: a server restart logs users out. Do not persist them.
- Legacy env `GAJAE_PROVIDER` still loads (as a flag default); do not remove it silently.
- Do not assume daemon support off darwin/Linux — `daemon_other.go` is a stub.

## COMMANDS
```bash
go test ./...
go test -race ./internal/...
```
