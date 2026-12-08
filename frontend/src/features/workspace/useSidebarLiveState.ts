import { useEffect, useMemo, useRef, useState } from "react";
import type { Workspace, WorkspaceSession } from "./workspace";
import type { WorkspaceSessionPaging } from "./useWorkspaces";
import { useLiveSessionSummaries } from "./useLiveSessionSummaries";
import type { LiveSessionSummary } from "./useLiveSessionSummaries";
import { useMergedLiveSummaries } from "./liveBadgeStore";
import { compareLiveSessions, isLiveSessionListed } from "./liveSessionOrder";
import { resolveLiveSummaryTarget } from "./liveSummaryTarget";
import { resolveWorkspaceSessionMembership } from "./workspace";

export const MEMBERSHIP_MAX_RETRIES = 5;
export const MEMBERSHIP_RETRY_DELAY_MS = 2000;

export interface LiveRecencyShare {
  readonly recencyMs: ReadonlyMap<string, number>;
  readonly ownerWsIds: ReadonlySet<string>;
}

interface SidebarLiveStateOptions {
  readonly workspaces: readonly Workspace[];
  readonly sessionLists: ReadonlyMap<string, readonly WorkspaceSession[]>;
  readonly onLiveRecencyChange?: (share: LiveRecencyShare) => void;
}

interface SidebarLiveState {
  readonly activeSessions: ReadonlySet<string>;
  readonly runningCounts: ReadonlyMap<string, number>;
  readonly liveSummaries: readonly LiveSessionSummary[];
  readonly totalRunningCount: number;
  readonly aggregateSessionIds: ReadonlyMap<string, ReadonlySet<string>>;
}

export function useSidebarLiveState({
  workspaces,
  sessionLists,
  onLiveRecencyChange,
}: SidebarLiveStateOptions): SidebarLiveState {
  const pollSummaries = useLiveSessionSummaries(true);
  const summaries = useMergedLiveSummaries(pollSummaries);
  const activeSessions = useMemo(
    () => new Set(summaries.filter((summary) => summary.active === true).map((summary) => summary.id)),
    [summaries],
  );
  const runningCounts = useMemo(
    () => new Map(
      summaries
        .filter((summary) => summary.runningCount > 0)
        .map((summary) => [summary.id, summary.runningCount]),
    ),
    [summaries],
  );
  const [crawlRecency, setCrawlRecency] = useState<ReadonlyMap<string, number>>(new Map());
  const lastActivityMs = useMemo(() => {
    const map = new Map<string, number>();
    for (const rows of sessionLists.values()) {
      for (const row of rows) map.set(row.id, Math.max(map.get(row.id) ?? 0, row.recencyMs));
    }
    for (const [id, recencyMs] of crawlRecency) {
      map.set(id, Math.max(map.get(id) ?? 0, recencyMs));
    }
    return map;
  }, [sessionLists, crawlRecency]);
  const liveSummaries = useMemo(
    () => summaries
      .filter((summary) => isLiveSessionListed(summary)
        && resolveLiveSummaryTarget(summary, workspaces, sessionLists) !== null)
      .sort((a, b) => compareLiveSessions(a, b, lastActivityMs)),
    [summaries, workspaces, sessionLists, lastActivityMs],
  );
  const totalRunningCount = useMemo(
    () => liveSummaries.reduce((total, summary) => total + summary.runningCount, 0),
    [liveSummaries],
  );
  const [resolvedRunningMembership, setResolvedRunningMembership] =
    useState<ReadonlyMap<string, ReadonlySet<string>>>(new Map());
  const [membershipGeneration, setMembershipGeneration] = useState(0);
  const membershipGenerationRef = useRef(0);
  const [membershipRetry, setMembershipRetry] = useState(0);
  const membershipRetryTimer = useRef<number | undefined>(undefined);
  const previousSessionLists = useRef(sessionLists);
  const activeMembershipCrawl = useRef<{
    readonly fingerprint: string;
    readonly controller: AbortController;
  }>();

  useEffect(() => {
    if (previousSessionLists.current === sessionLists) return;
    previousSessionLists.current = sessionLists;
    setResolvedRunningMembership(new Map());
    setMembershipGeneration((generation) => {
      const next = generation + 1;
      membershipGenerationRef.current = next;
      return next;
    });
    setMembershipRetry(0);
    if (membershipRetryTimer.current !== undefined) {
      window.clearTimeout(membershipRetryTimer.current);
      membershipRetryTimer.current = undefined;
    }
  }, [sessionLists]);

  const unresolvedRunningIds = useMemo(() => {
    const ids = new Set([...runningCounts.keys(), ...activeSessions]);
    for (const workspace of workspaces) {
      for (const chat of workspace.chats) ids.delete(chat.id);
      for (const session of sessionLists.get(workspace.id) ?? []) ids.delete(session.id);
      for (const id of resolvedRunningMembership.get(workspace.id) ?? []) ids.delete(id);
    }
    return ids;
  }, [resolvedRunningMembership, runningCounts, activeSessions, sessionLists, workspaces]);
  const membershipFingerprint = JSON.stringify([
    membershipGeneration,
    membershipRetry,
    [...workspaces].map((workspace) => workspace.id).sort(),
    [...unresolvedRunningIds].sort(),
  ]);
  const aggregateSessionIds = useMemo(
    () => new Map([...resolvedRunningMembership].map(([wsId, ids]) => [
      wsId,
      new Set([...ids].filter((id) => runningCounts.has(id) || activeSessions.has(id))),
    ])),
    [resolvedRunningMembership, runningCounts, activeSessions],
  );

  useEffect(() => {
    if (unresolvedRunningIds.size === 0) {
      activeMembershipCrawl.current?.controller.abort();
      activeMembershipCrawl.current = undefined;
      return;
    }
    if (activeMembershipCrawl.current?.fingerprint === membershipFingerprint) return;
    activeMembershipCrawl.current?.controller.abort();
    const controller = new AbortController();
    const crawl = { fingerprint: membershipFingerprint, controller };
    activeMembershipCrawl.current = crawl;
    void resolveWorkspaceSessionMembership(workspaces, unresolvedRunningIds, controller.signal)
      .then(({ memberships: resolved, recency, hadFailures }) => {
        if (activeMembershipCrawl.current !== crawl || controller.signal.aborted) return;
        setCrawlRecency((previous) => {
          const next = new Map(previous);
          for (const [id, recencyMs] of recency) {
            next.set(id, Math.max(next.get(id) ?? 0, recencyMs));
          }
          return next;
        });
        setResolvedRunningMembership((previous) => {
          const next = new Map(previous);
          for (const [wsId, ids] of resolved) {
            next.set(wsId, new Set([...(next.get(wsId) ?? []), ...ids]));
          }
          return next;
        });
        if (hadFailures && membershipRetry < MEMBERSHIP_MAX_RETRIES) {
          if (membershipRetryTimer.current !== undefined) window.clearTimeout(membershipRetryTimer.current);
          const scheduledGeneration = membershipGenerationRef.current;
          membershipRetryTimer.current = window.setTimeout(() => {
            membershipRetryTimer.current = undefined;
            if (membershipGenerationRef.current !== scheduledGeneration) return;
            setMembershipRetry((retry) => retry + 1);
          }, MEMBERSHIP_RETRY_DELAY_MS);
        }
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted || (error instanceof DOMException && error.name === "AbortError")) return;
      })
      .finally(() => {
        if (activeMembershipCrawl.current === crawl) activeMembershipCrawl.current = undefined;
      });
  }, [membershipFingerprint]);

  useEffect(() => () => {
    activeMembershipCrawl.current?.controller.abort();
    activeMembershipCrawl.current = undefined;
    if (membershipRetryTimer.current !== undefined) window.clearTimeout(membershipRetryTimer.current);
  }, []);

  const liveOwnerWsIds = useMemo(() => {
    const owners = new Set<string>();
    const liveIds = new Set(summaries.filter(isLiveSessionListed).map((summary) => summary.id));
    if (liveIds.size === 0) return owners;
    for (const workspace of workspaces) {
      const owns = workspace.chats.some((chat) => liveIds.has(chat.id))
        || (sessionLists.get(workspace.id) ?? []).some((row) => liveIds.has(row.id))
        || [...(resolvedRunningMembership.get(workspace.id) ?? [])].some((id) => liveIds.has(id));
      if (owns) owners.add(workspace.id);
    }
    return owners;
  }, [summaries, workspaces, sessionLists, resolvedRunningMembership]);

  useEffect(() => {
    onLiveRecencyChange?.({ recencyMs: crawlRecency, ownerWsIds: liveOwnerWsIds });
  }, [onLiveRecencyChange, crawlRecency, liveOwnerWsIds]);

  return { activeSessions, runningCounts, liveSummaries, totalRunningCount, aggregateSessionIds };
}
