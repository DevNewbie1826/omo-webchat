# v2 Stage 3 ideal state — single-source WS contract + Go/TS generation + lib/ rewrite

Written: 2026-09-02 · Evidence: explore measurements (verdicts on 18 lib/ files, v1 WS contract facts, the v2 Frame API, 20 contract requirements R1-R20, ~30 symbols at the features/→lib/ integration seam)

## Declaration

1. **The contract comes from a single source**: the `contract/` JSON Schema (20 server→client frame kinds + 13 client→server kinds, shared UI types, error codes, durable notice kinds, entries paging, ack/control.result correlation) — Go generated types (used by the bridge for serialization) and TS generated types (consumed by lib/) come from the same schema, and roundtrip tests prove it.
2. **Wire names keep v1 continuity**: `messageDelta`/`chat.name`/`run.started`... (values the frontend already branches on). The bridge owns the mapping to the v2 FrameKind (`message.delta`/`name`...).
3. **v2 WS bridge** (new `internal/wsbridge`): a WS endpoint on top of session.Manager + cursorstore. Upgrade (origin check/deflate), auth (reusing internal/auth), client message→Manager call, Frame→generated wire type serialization, ActivitySnapshot replay on attach (snapshot-then-live). **One-line registration** in the v1 api router (additive).
4. **Rewrite lib/, preserve the seam**: `ws.ts`/`chatWs.ts`/`chatWsParse*.ts` are rewritten on the generated types but keep **the same exported symbols** (connectChat, ChatServerFrame/ChatClientFrame, ChatConnector/ChatClient, the parseChatServerFrame null pattern, sanitizeJson, field validators, shared UI types) — the features/ tree and existing features tests pass without a single line changed. Backoff/heartbeat/visibility probe/auth-expiry probe carry over the ws.ts patterns.
5. **Forward compatibility for unknown frames** (R1), **a schema version field** (in the hello frame) — a server/client version mismatch warns and proceeds.

## File verdicts (confirmed by explore)

KEEP: api.ts, path.ts, theme.ts, font.ts, useMediaQuery.ts · ADAPT: chatWsParseFields.ts (keep the defensive pattern; ResumeCandidate moves to the schema) · REWRITE: ws.ts, chatWs.ts, chatWsParse*.ts (all specific to v1 frames) — but the REWRITE files keep **an identical export list**.

## Acceptance

- roundtrip: Go serialization ↔ TS parsing generated from the same schema agree on every sample frame kind (the contract files double as test fixtures)
- wsbridge integration: the full real-server flow with httptest + the omorpctest mock daemon (bind→prompt→stream→settle→reconnect→snapshot)
- features/ tests pass unmodified + `npx vitest run` fully green + `go test ./...` green

## Out of scope (Stage 4)

Rewiring REST routes (dashboard/status-panel data surfaces), replacing v1 chat.go/ws.go, changes inside features/.
