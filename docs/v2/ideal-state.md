# v2 Ideal State — an evidence-based definition

Written: 2026-09-02 · This document is the acceptance bar for the v2 rebuild. Evidence: live verification of the omo RPC protocol (installed-CLI measurements on 2026-08-29 + an rpc.sock probe on 2026-09-02), and measurements of the v1 code and git history (34 of the last 60 commits were fixes = a tax paid for an unstable foundation).

## Current problems (diagnosis)

1. **Double bookkeeping**: the Chat record in internal/store (PiSessionID/SessionDir/LastEntryID/ActivitySnapshot/Notices) duplicates and tracks the omo engine's session-file state → that drift is the root of the stability problems.
2. **Coupled lifetimes**: the server owns the omo process as a stdio child → a server restart forces the agent to die. This is the breeding ground for the restart/ghost/zombie bug classes.
3. **A compensation tax billed again for every feature**: badges, notices, and counts each patch over the unstable foundation with their own gates (34/60 fixes).

## Ideal state (declaration)

1. **The engine is the single owner of the transcript**: the webchat names the path with open_session(sessionPath=under our stateDir) and keeps no parallel record. The store holds only cursors ({chatId → sessionFile, durable sessionId, cwd}) plus workspace metadata.
2. **Transport is a Unix-socket daemon**: connect to `~/.omo/agent/rpc/rpc.sock`. When the daemon is absent, ensure it (supervisor spawn). Server restarts and agent lifetimes are decoupled — **killing the server mid-chat leaves the session alive, and reconnecting continues it** (the headline acceptance demo).
3. **History is read one-way**: live = get_entries, cold = a graph read of the session JSONL (leafId→parentId). The only writes from us to the engine are commands.
4. **The contract is a single typed source**: commands, events, and the 8 stable error codes (unknown_session, session_closing, session_path_in_use, missing_session_id, multi_session_disabled, invalid_path, too_many_sessions, open_failed:*) are generated from a schema and shared by Go and TS. Unknown events are preserved and forwarded.
5. **Split epoch and durable session ids**: routing uses the epoch-local id ("rpc-N"), persistence uses the durable UUID. Losing the socket = invalidating the epoch = every session moves to the "resumable" state (a formal protocol state, not a patch).
6. **Start with new packages independent of the v1 runtime**: internal/omorpc lands without touching a single line of v1 internal/chat. Replacement happens route by route in follow-up PRs.

## Key decisions (all agreed)

| Decision | Content | Evidence |
|---|---|---|
| Rebuild scope | 0% reuse of backend internal/, one-shot cutover | git measurements + user confirmation |
| Protocol | rpc multi-session (app-server rejected: loses get_commands/extension_ui_request/get_session_stats plus history) | live verification 2026-08-29 |
| Transport | Unix socket + detached daemon | rpc.sock live probe: measured the daemon surviving independently of server restarts |
| Language | Go (single-binary distribution advantage) | keeps the release pipeline |
| Frontend | keep the layout and design skeleton; data surfaces are freely rewired to the new contract (no compatibility shims) | user confirmation |
| Not adopted | event sourcing / cloud auth / relays / multi-provider / the Effect framework | machinery for problems the current requirements don't have |

## Definition of done for this PR (the first slice)

The internal/omorpc package: protocol types + socket client (dial/JSONL/id correlation/epoch) + daemon ensure (capability gate/backoff) + a socket-mode mock daemon fixture + this document and the invariants document. TDD (RED→GREEN), no v1 changes, `go test ./...` fully green, merged after review approval.
