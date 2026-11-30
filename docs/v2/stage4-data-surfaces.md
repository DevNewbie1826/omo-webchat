# v2 Stage 4 ideal state — finishing the data-surface rewiring

Written: 2026-09-02 · Evidence: explore measurements (map of 6 surfaces, REST classification, 4 gaps, test impact analysis). main = 86569ef.

## Finding: most of the rewiring is already done

The Stage 3 control-plane integration (PR #26) already handled live list merging, deletion, renaming, and workspace coverage. The surfaces kept wire compatibility, so frontend churn is low. What remains is **3 data-completeness gaps + digest enrichment**.

## Scope of this PR

1. **Fix silent omissions in the sidebar tree** (Go): `handleListWorkspaceSessions` reads only the store → union it with cursorstore. v2 sessions missing from the tree is silent data loss.
2. **Enrich the v2 Summary** (Go): add `Title`, the activity `Pair` (task/dag snapshots), `TaskDigest`/`DagDigest`, and an oversized flag to `session.Summary` — v2 sessions' dashboard indicators/summaries reach parity with v1. Derived from the activity snapshot cache the Session already keeps.
3. **v2 chat upload path** (Go): `POST .../chats/{chatId}/upload` also works for v2 chats (file storage is engine-independent — only the path check matters).
4. **Adapt frontend verification** (TS): update tests to reflect the enriched Summary shape + tests for C002 edges (empty state / load failure / surface recovery after reconnect). Zero changes to the layout skeleton.
5. **Document the gap ledger** (docs): a decision per gap — frame extension / REST / intentional removal / deferral — explicitly recording that `sessions.subscribe` (WS push for background sessions) is **deferred to Stage 5**.

## Explicitly out of scope (Stage 5)

- The `sessions.subscribe` bridge frame set (WS push of background session activity) — 4s REST polling fills the gap
- Removing/switching off the v1 engine, retiring `/api/ws`

## Acceptance

- After the union, v2 sessions appear in the tree; with the enriched Summary, dashboard indicators/digests work for v2 sessions; uploads work for v2; vitest fully green (including updates); go test green; the gap ledger document exists.
