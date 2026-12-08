# api — HTTP + WEBSOCKET BOUNDARY

The HTTP and WebSocket boundary: `api.New(...)` → `Server.Handler()` mux, workspace and chat endpoints, WebSocket bridging, and filesystem, auth, layout, and system endpoints.

## WHERE TO LOOK
| Task | Location | Notes |
|------|----------|-------|
| Routes and authentication | internal/api/router.go, internal/api/auth.go | Central mux; handlers are unexported `Server` methods |
| Route tables and policies | internal/api/routes_*.go, internal/api/authz.go | Each feature owns a `routes_*.go` slice; `Server.routes()` in `router.go` concatenates them and `serve` mounts them |
| OIDC sign-in and session cookies | internal/api/oidc.go, internal/api/auth.go | Callback `/api/auth/oidc/callback`; `secureCookies` picks the cookie name and `Secure` |
| Server startup | internal/api/run.go | `Run` |
| WebSocket bridge | internal/wsbridge/bridge.go | Connection lifecycle, frame routing, and chat proxying |
| WebSocket frame contract | internal/wscontract/types_gen.go | Parsed and validated client frames |
| Chat and session endpoints | internal/api/chat.go, internal/api/chat_history.go, internal/api/session_adoption.go | Chat lifecycle, history, and adoption |
| Filesystem endpoints | internal/api/filesystem.go, internal/api/filesystem_read.go, internal/api/filesystem_write.go, internal/api/filesystem_mkdir.go, internal/api/filesystem_search.go, internal/api/filesystem_mention.go | Root-resolved paths, atomic writes, and size limits |
| Workspace endpoints | internal/api/workspace.go | Workspace lifecycle and path resolution |
| Platform system endpoints | internal/api/system_darwin.go, internal/api/system_linux.go, internal/api/system_other.go | Filename-based OS variants |
| WebSocket contract source | contract/README.md | Schemas are the source for generated Go and TypeScript contract mirrors |

## CONVENTIONS
- Handlers are unexported methods on `Server`, reachable only through the central `Handler` mux; routes are declared in the `routes_*.go` slices that `Server.routes()` concatenates.
- Route-table policy rule: every `route` carries a `policy` (public, authenticated, admin, project with a minimum role, project files read, picker, chat with a minimum role, follower touch no-op, editor own chat or owner). `serve` mounts only public routes outside the session middleware; every other route runs behind it and its `guard`. A route left `policyUnset` answers 500 to every request, so a forgotten policy fails closed. Guards live in `authz.go` alone. A project the caller can't see and a missing record both answer 404; a visible project with too low a role answers 403 `forbidden`. Admins are the implicit owner of every project. WebSocket frames authorize through `wsRole`, which re-resolves the user on every frame. `authz_permission_matrix_test.go` and `authz_real_handler_matrix_test.go` exercise the policies.
- Cookies: `secureCookies` is true when `--public-url` starts with https. It selects `__Host-th_session` with `Secure`; otherwise the cookie is `th_session`. The sign-in transaction cookie is `Secure` by the same test. Sessions are `HttpOnly` and `SameSite=Strict`.
- Frontend assets are embedded: `fs.Sub(frontend.Dist, "dist")`, immutable caching under the `assets` directory, no-cache for everything else.
- Filesystem handlers resolve every path beneath the allowed workspace root; writes replace atomically with explicit size limits; uploads and JSON endpoints are separate handlers.
- WebSocket frames are parsed through `internal/wscontract`; keep the schema and generated contract mirrors in sync with `go generate ./contract`.
- Tests use contract and integration harnesses, including `httptest`, real WebSocket fixtures, and fake providers.

## ANTI-PATTERNS (THIS PROJECT)
- Never bypass the router/auth middleware, and never call filesystem operations without root resolution — out-of-root paths are rejected by design.
- Never decode client frames ad hoc; use the parser in `internal/wscontract`.
- Do not assume a single provider or platform: provider normalization and OS-specific system implementations are explicit here.

## COMMANDS
```bash
go test ./internal/api
```
