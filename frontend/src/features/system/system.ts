import { ApiError, apiJson, apiResponse } from "../../lib/api";
import { isRecord } from "../../lib/chatWsParseFields";

export interface SystemStats {
  readonly cpuPercent: number;
  readonly memTotalBytes: number;
  readonly memUsedBytes: number;
  readonly memPercent: number;
  readonly numGoroutine: number;
  readonly goHeapAllocBytes: number;
  readonly uptimeSeconds: number;
  readonly os: string;
  readonly arch: string;
  readonly numCpu: number;
}

export async function getSystemStats(): Promise<SystemStats> {
  return apiJson<SystemStats>("/api/system/stats");
}

export interface EngineRestartResult {
  readonly restarted: boolean;
  readonly engineVersionBefore: string;
  readonly engineVersionAfter: string;
  readonly activeChats: number;
}

export type RestartJobStatus = "running" | "completed" | "completed_with_errors";
export type RestartEngineStatus = "pending" | "running" | "succeeded" | "failed";

export interface RestartJobEngine {
  readonly userId: string;
  readonly status: RestartEngineStatus;
  readonly before?: string;
  readonly after?: string;
  readonly error?: string;
}

export interface MultiUserRestartJob {
  readonly jobId: string;
  readonly status: RestartJobStatus;
  readonly engines: readonly RestartJobEngine[];
}

/** Replace the running engine with a fresh process. The endpoint accepts
 * only an empty JSON object; there is deliberately no parameter surface. */
export async function restartEngine(): Promise<EngineRestartResult> {
  return apiJson<EngineRestartResult>("/api/system/engine/restart", { method: "POST", body: {} });
}

export async function startMultiUserRestart(): Promise<string> {
  const response = await apiResponse("/api/system/engine/restart", { method: "POST", body: {} });
  if (response.status !== 202) {
    throw new ApiError(response.status, "Invalid multi-user restart response");
  }
  const body: unknown = await response.json();
  if (!isRecord(body) || typeof body["jobId"] !== "string" || body["jobId"] === "") {
    throw new TypeError("Invalid engine restart job response");
  }
  return body["jobId"];
}

export async function getMultiUserRestartJob(
  jobId: string,
  signal?: AbortSignal,
): Promise<MultiUserRestartJob> {
  const response = await apiJson<unknown>(
    `/api/system/engine/restart/${encodeURIComponent(jobId)}`,
    signal === undefined ? {} : { signal },
  );
  if (!isRecord(response) || response["jobId"] !== jobId
    || (response["status"] !== "running"
      && response["status"] !== "completed"
      && response["status"] !== "completed_with_errors")
    || !Array.isArray(response["engines"])) {
    throw new TypeError("Invalid engine restart job status");
  }
  const engines: RestartJobEngine[] = [];
  for (const item of response["engines"]) {
    if (!isRecord(item)
      || typeof item["userId"] !== "string"
      || (item["status"] !== "pending" && item["status"] !== "running"
        && item["status"] !== "succeeded" && item["status"] !== "failed")
      || (item["before"] !== undefined && typeof item["before"] !== "string")
      || (item["after"] !== undefined && typeof item["after"] !== "string")
      || (item["error"] !== undefined && typeof item["error"] !== "string")) {
      throw new TypeError("Invalid engine restart result");
    }
    engines.push({
      userId: item["userId"],
      status: item["status"],
      ...(typeof item["before"] === "string" ? { before: item["before"] } : {}),
      ...(typeof item["after"] === "string" ? { after: item["after"] } : {}),
      ...(typeof item["error"] === "string" ? { error: item["error"] } : {}),
    });
  }
  return { jobId, status: response["status"], engines };
}
