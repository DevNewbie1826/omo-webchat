# v1 engine map — responsibilities, public seam, invariants (explore output)

Written: 2026-09-02 · Measured by the explore agent (every file in internal/chat + tests + mock-pi analysis)
Role: reference specification for the v2 replacement scope. invariants.md owns the canonical list of invariants.

## 1. Responsibility map (with replacement verdicts)

| Cluster | Files | What it does | v2 verdict |
|---|---|---|---|
| Process management | process.go, process_group_unix.go, process_stream.go | stdio pumping, bounded write queue (64), 10s write deadline, rotating stderr capture (2x10MiB), process-group SIGKILL, exit classification | **Delete** — the socket replaces all of it |
| Protocol surface | protocol.go | 38 frame structs + ParseClientFrame + CommandEntry mapping | **Migrate as concept** — same vocabulary, moves to omorpc |
| Shared provider | shared_provider*.go, manager_provider_exit.go | owns the single multi-session process, requestId correlation, per-session delivery queue + worker + watchdog, atomic evacuation on provider death, idle eviction | **Delete** — replaced by the socket client (no delivery queue/worker needed) |
| Session lifetime | session.go, session_dispatch.go, session_commands.go | promptInFlight/providerRunActive/compaction gates, run.started/done, sendControl barrier | **Migrate as concept** — the latches are client concurrency management, so they survive |
| Activity/notice projection | activity_snapshot.go, activity_reconcile.go, notice*.go | task/DAG cap (64KiB), ghost demotion, durable notice ring (50, allowlist) | **Migrate as concept** — keep the callback boundary (OnActivitySnapshot/OnNoticePersist) |
| Entry paging | entries_paging.go | ≤256KiB/≤100-entry pages, entries.stream reassembly | **Migrate as concept** — transport-independent |
| Broadcaster | broadcaster.go | multi-subscriber fan-out, cancellable writes (5s), snapshot replay on attach | **Migrate as concept** — orthogonal to the provider transport |
| identity/exit gates | identity_gate.go, exit_gate.go | buffer events that arrive before registration | **Delete** — the socket epoch doesn't have this problem |
| Lock order | manager.go comments | Session.lifecycleMu → Manager.mu → sharedProvider.mu → Session.mu; never held during I/O or channel receives | **Migrate as concept (revised)** — sharedProvider.mu goes away; document the 3 remaining in order |
| Provider registry | provider.go, provider_capabilities.go | one omo provider, injects SENPI_RPC_CLIENT_CAPABILITIES | **Migrate as concept** — injected as an environment variable of the spawned daemon |

## 2. Public seam (consumed by internal/api — the surface the v2 client must eventually provide)

- Types: Provider, FrameWriter(+Canceller), ClientFrame/ErrorFrame/RunDoneFrame/ApprovalFrame/ExtensionEventFrame/NoticeFrame/ControlResultFrame/Compaction*/RunStartedFrame, ActivitySnapshotPair, SessionOptions, ResumeIdentity, the callback interfaces
- Manager: AcquireAttach(ctx, opts, writer)→(session, started, detach, err), Get, LiveSummaries, Stop, CloseAll
- Session: Abort, SendPrompt (returns gate errors), SetModel/SetThinking (ack), Query{Commands,Stats,Models,State}, SetSessionName, RespondApproval, Compact, Attach→detach, Close
- Callbacks: OnActivitySnapshot, OnNoticePersist, OnResumeIdentity, OnResumeFailure, OnProviderName, OnExit, ProviderContext
- WS frames: error, run.done/started, compaction.started/done, state, models, commands, stats, approval, notice, extensionEvent, entries, control.result, chat.name, message, messageDelta

## 3. 10 invariants (sources: omo_lifecycle_test.go, idle_eviction_test.go, manager_resume_safety_test.go, lifecycle_test.go, contracts_test.go)

1. **Only agent_settled terminates** — agent_end (including willRetry:false) is never terminal; run.done fires only on settled
2. **Prompt gate** — SendPrompt is rejected immediately during a provider run/compaction/local command (ErrPromptInFlight/ErrCompactionInFlight), without touching the provider
3. **IsFinished tracks the provider latch** — provider-initiated runs (wake) also count as unfinished until settled
4. **Idle eviction** — the engine's close_session response is the eviction signal, the session_unloaded error fires exactly once, and resume uses the stored identity (not the cwd)
5. **Terminal frames are emitted while holding lifecycleMu** — prevents a racing Acquire from mistaking unfinished for finished
6. **Respect the lock order** — no lock is held during provider I/O or channel receives
7. **Generation lease** — disk I/O never blocks unrelated Manager operations
8. **session_path_in_use is transient** — retried up to 3 times with 500ms backoff, stored identity unchanged
9. **Never mutate the stored identity on a permanent resume failure** — resume_failed+Dangling=true, new cwd session
10. **Session.Close cancels first, without writing abort** — prevents a deadlock on a blocked stdin

## 4. Mock-pi surface → socket-mode mock daemon requirements

Control: get_protocol_info/open_session/close_session/list_sessions. Per session: prompt/steer/follow_up/abort/get_state/get_available_models/set_model/set_thinking_level/get_commands/get_session_stats/get_entries (streaming)/new_session/switch_session/extension_ui_response/compact. Events: agent_start/end/settled, turn_start/end, message_start/update/end, extension_ui_request, compaction_start/end, commands_changed, extension_event, response.

Environment-variable scenarios (the socket mock daemon must mirror them): MOCK_PI_WAKE_TURN (provider-initiated run), MOCK_PI_LOCAL_PROMPT (extension local command), MOCK_PI_CHUNK_MODE=signal (manual chunk release — tests rejection while running), MOCK_PI_EXT_EVENT (task/DAG + unnamed variant events), MOCK_PI_APPROVE (approval request), MOCK_PI_TOOL, MOCK_PI_HOOK, MOCK_PI_SWITCH_FAIL, MOCK_PI_HOLD (abort test), MOCK_PI_RESUME_CONTRACT (resume), MOCK_PI_COMPACT_STALE_A_SCENARIO (delayed compaction response from another session).

## 5. Guidance for the rebuild team (explore conclusions)

1. The protocol.go frame vocabulary is already complete — use it as the schema source
2. shared_provider+process+process_group → the omorpc socket client (~/.omo/agent/rpc/rpc.sock, JSONL, sessionId demultiplexing)
3. Manager/Session lose only process ownership and survive as pure client orchestration
4. The 3 persistence callbacks survive as the store write boundary
5. The mock daemon uses the same frame ordering + the same environment-variable variations
6. State the simplified lock order (sharedProvider.mu gone) in the package comment
7. Review whether the generation lease can be reduced
