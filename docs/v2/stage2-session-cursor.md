# v2 Stage 2 ideal state — session orchestration + cursor-only store

Written: 2026-09-02 · Evidence: agreement on the v2 redesign direction, PR #24 (82a0ca3, internal/omorpc) shipped, docs/v2/{ideal-state,v1-map,invariants}.md

## The state this PR creates (declaration)

Layer a **session orchestration layer** and a **cursor-only store** on top of `internal/omorpc`. Together they structurally remove v1's double bookkeeping (omo session files vs. our parallel tracking in state.json) — the store holds **only resume pointers**, with no transcripts, activity snapshots, or notice replay seeds at all.

```
internal/session   manager (epoch/cursor, chat→session handle) + session (commands, run latch)
                   ↓ used internally only
internal/omorpc    socket client (PR #24)
internal/cursorstore  chatId→{sessionFile, durableSessionId, cwd} + workspace metadata + layout
```

## internal/session — what migrates from v1 / what is dropped

**Migrated (client-owned, transport-independent):**
- Run latch: `agent_settled` is the only terminal event (invariants 1/16)
- Prompt gate: SendPrompt is rejected immediately while running/compacting (2/16)
- Resume prove-before-clear: the cursor is unchanged on failure, with dangling classification (7)
- Transient `session_path_in_use` retry: same request, 3 attempts with backoff (7/8)
- Idle eviction = the formal "resumable" state, `session_unloaded` exactly once (4/11)
- Event→client mapping + snapshot-replay-then-live ordering (17)

**Dropped (transport-owned; stdio owned these, so they don't exist with a socket):**
- exit/identity gates, the pre-open buffer, process reaping / group kill, stderr capture, and the process-level nature of evacuating on provider death (→ replaced by epoch invalidation)

## Store contract (cursor-only)

- Record: `{chatId, workspaceId, cwd, sessionFile, durableSessionId, name, nameSource, createdAt, lastUsedAt}` — **no replay seeds whatsoever, such as ActivitySnapshot/Notices/LastEntryID/PiSessionID**
- Includes workspace metadata + layout JSON, with atomic temp+rename writes (the v1 storage mechanics carried over as a concept)
- No migration: coexists with v1 state.json (a one-way import happens in the cutover PR)

## Acceptance demo (C001)

Mock-daemon integration test: create chat → `open_session{sessionPath}` → prompt → stream → settle → confirm the cursor persisted → **restart the client (server)** → resume with `open_session{sessionPath}` from the cursor → verify the durable id matches. Continuing the conversation after a server restart is the reason this layer exists.

## Decisions (final)

| Item | Decision |
|---|---|
| No v1 changes | internal/session and cursorstore have zero v1 callers (additive-only) |
| API rewiring | out of scope for this PR — next PR (together with the WS contract design) |
| Package names | internal/session (orchestration), internal/cursorstore (storage) |
| Session event subscription | consume omorpc Client.Events(), demultiplex per session, subscriber queues hard-bounded (same policy as omorpc) |
