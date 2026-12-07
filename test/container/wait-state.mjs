import { readFileSync, statSync, watch } from "node:fs";
import { basename, dirname, join } from "node:path";

const [mode, ...args] = process.argv.slice(2);
const stateFile = join(process.env.TH_STATE_DIR ?? "/var/lib/omo-webchat", "identity-v1.json");
let watcher;
let socketMissing = false;

function isMissing(error) {
  return error instanceof Error && "code" in error && error.code === "ENOENT";
}

function readState() {
  try {
    return JSON.parse(readFileSync(stateFile, "utf8"));
  } catch (error) {
    if (isMissing(error)) return null;
    throw error;
  }
}

function outcome() {
  switch (mode) {
    case "project": {
      const [projectId, expectedStatus] = args;
      if (projectId === undefined || expectedStatus === undefined) {
        throw new Error("project mode requires an id and status");
      }
      const project = readState()?.projects?.[projectId];
      if (project === undefined) return undefined;
      const status = project.provisioning;
      if (status === "failed") {
        throw new Error(`project provisioning failed: ${project.provisioningError ?? "unknown error"}`);
      }
      return status === expectedStatus ? { projectId, status } : undefined;
    }
    case "accounts": {
      const [serializedUserIds] = args;
      if (serializedUserIds === undefined) throw new Error("accounts mode requires user IDs");
      const userIds = JSON.parse(serializedUserIds);
      if (!Array.isArray(userIds) || userIds.length === 0) {
        throw new Error("accounts mode requires a nonempty user ID list");
      }
      const accounts = readState()?.accounts ?? {};
      const ready = userIds.every((userId) =>
        accounts[userId]?.provisioned === true && accounts[userId]?.deleted !== true);
      return ready ? { ready: true, userIds } : undefined;
    }
    case "socket": {
      const [socketPath, previousInode] = args;
      if (socketPath === undefined || previousInode === undefined) {
        throw new Error("socket mode requires a path and previous inode");
      }
      try {
        const current = statSync(socketPath);
        return current.isSocket() && (String(current.ino) !== previousInode || socketMissing)
          ? { ready: true, inode: current.ino }
          : undefined;
      } catch (error) {
        if (isMissing(error)) {
          socketMissing = true;
          return undefined;
        }
        throw error;
      }
    }
    default:
      throw new Error(`unsupported wait mode: ${mode ?? "missing"}`);
  }
}

function targetPath() {
  return mode === "socket" ? args[0] : stateFile;
}

function report(result) {
  watcher?.close();
  process.stdout.write(`${JSON.stringify(result)}\n`);
}

function fail(error) {
  watcher?.close();
  if (!(error instanceof Error)) throw error;
  process.stderr.write(`container state watcher failed: ${error.message}\n`);
  process.exitCode = 1;
}

function check() {
  try {
    const result = outcome();
    if (result !== undefined) report(result);
  } catch (error) {
    fail(error);
  }
}

try {
  const immediate = outcome();
  if (immediate !== undefined) {
    report(immediate);
  } else {
    const target = targetPath();
    watcher = watch(dirname(target), { encoding: "utf8" }, (_event, filename) => {
      if (filename === null || String(filename) === basename(target)) check();
    });
    watcher.on("error", fail);
    check();
  }
} catch (error) {
  fail(error);
}
