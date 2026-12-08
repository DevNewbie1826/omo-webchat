import { expect, test } from "bun:test";
import { engines, inside, outcomes, record } from "./spike-support.mjs";

const names = {
  e: "e. supplementary-group changes require process restart",
  f: "f. tini reaps killed engine processes without zombies",
  g: "g. default ACL preserves group-write for mode 0664",
};

export function registerProcessChecks() {
  test("e: a live process keeps its original supplementary groups", async () => {
    const result = await inside(
      "root",
      [
        "groupadd --gid 21222 t40-late-grant",
        "rm -f /home/omo/omo-u-bbbbbbbbbb/.tmp/t40-group-process.pid",
        "runuser -u omo-u-bbbbbbbbbb -- /bin/bash -c 'tail -f /dev/null >/dev/null 2>&1 & printf \"%s\\n\" \"$!\" > /home/omo/omo-u-bbbbbbbbbb/.tmp/t40-group-process.pid'",
        "pid=$(cat /home/omo/omo-u-bbbbbbbbbb/.tmp/t40-group-process.pid)",
        "kill -0 \"$pid\"",
        "before=$(awk '/^Groups:/ {print}' /proc/$pid/status)",
        "usermod --append --groups t40-late-grant omo-u-bbbbbbbbbb",
        "after=$(awk '/^Groups:/ {print}' /proc/$pid/status)",
        "fresh=$(runuser -u omo-u-bbbbbbbbbb -- awk '/^Groups:/ {print}' /proc/self/status)",
        "new_gid=$(getent group t40-late-grant | cut -d: -f3)",
        "printf 'pid=%s before=%s after=%s fresh=%s new_gid=%s\\n' \"$pid\" \"$before\" \"$after\" \"$fresh\" \"$new_gid\"",
        "kill \"$pid\"",
        "rm -f /home/omo/omo-u-bbbbbbbbbb/.tmp/t40-group-process.pid",
        "test \"$before\" = \"$after\"",
        "! printf '%s\\n' \"$after\" | grep -Eq \"(^|[[:space:]])$new_gid([[:space:]]|$)\"",
        "printf '%s\\n' \"$fresh\" | grep -Eq \"(^|[[:space:]])$new_gid([[:space:]]|$)\"",
      ].join(" && "),
    );
    const passed = result.exitCode === 0 && result.stdout.includes("new_gid=21222");
    outcomes.set(names.e, {
      status: passed ? "VALIDATED" : "REFUTED",
      summary: `supplementary group list stayed unchanged=${passed}`,
    });
    await record(names.e, passed ? "VALIDATED" : "REFUTED", result);
    expect(passed).toBe(true);
  }, 120_000);

  test("f: tini runtime has no zombies after an engine is killed", async () => {
    const stopped = await inside("webchat", `t40-connect-probe stop ${engines.B.engineId}`);
    const processes = await inside(
      "root",
      [
        "printf 'PID1='; tr '\\0' ' ' < /proc/1/cmdline; echo",
        "printf 'ZOMBIES='; ps -eo stat | awk '$1 ~ /^Z/ {n++} END {print n+0}'",
        "ps -eo stat,uid,pid,ppid,comm | awk '$1 ~ /^Z/'",
        "test \"$(ps -eo stat | awk '$1 ~ /^Z/ {n++} END {print n+0}')\" -eq 0",
      ].join(" && "),
    );
    const tini = processes.stdout.includes("tini");
    const noZombies = processes.stdout.includes("ZOMBIES=0");
    const result = {
      command: [stopped.command, processes.command],
      stdout: `${stopped.stdout}${processes.stdout}`,
      stderr: `${stopped.stderr}${processes.stderr}`,
      exitCode: stopped.exitCode || processes.exitCode,
    };
    const passed = result.exitCode === 0 && tini && noZombies;
    outcomes.set(names.f, {
      status: passed ? "VALIDATED" : "REFUTED",
      summary: `PID1 tini=${tini}, zombie count zero=${noZombies}`,
    });
    await record(names.f, passed ? "VALIDATED" : "REFUTED", result);
    expect({ tini, noZombies }).toEqual({ tini: true, noZombies: true });
  }, 120_000);

  test("g: default ACL keeps mode 0664 files group-writable", async () => {
    const result = await inside(
      "root",
      [
        "install -d -o 21101 -g 21101 -m 0770 /projects/t40-default-acl",
        "setfacl -d -m u::rwx,g::rwx,m::rwx,o::--- /projects/t40-default-acl",
        "runuser -u omo-u-aaaaaaaaaa -- /bin/bash -c 'umask 0002; : > /projects/t40-default-acl/mode-0664; chmod 0664 /projects/t40-default-acl/mode-0664'",
        "stat -c 'mode=%a owner=%u group=%g' /projects/t40-default-acl/mode-0664",
        "getfacl -cp /projects/t40-default-acl/mode-0664",
      ].join(" && "),
    );
    const mode = result.stdout.includes("mode=664");
    const groupWrite = result.stdout.includes("group::rwx")
      && result.stdout.includes("mask::rw-");
    const passed = result.exitCode === 0 && mode && groupWrite;
    outcomes.set(names.g, {
      status: passed ? "VALIDATED" : "REFUTED",
      summary: `mode 0664=${mode}, group write retained=${groupWrite}`,
    });
    await record(names.g, passed ? "VALIDATED" : "REFUTED", result);
    expect({ mode, groupWrite }).toEqual({ mode: true, groupWrite: true });
  }, 120_000);
}
