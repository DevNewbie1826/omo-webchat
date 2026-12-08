import { expect, test } from "bun:test";
import { engines, inside, outcomes, record } from "./spike-support.mjs";

const names = {
  a: "a. account shell, allowlisted environment, and bash execution",
  b: "b. group-readable skill discovery and /reload",
  c: "c. HOME override and ~/.agents/skills resolution",
  d: "d. traverse ACLs, brokered connect, peer credentials, and session reads",
};

export function registerCoreChecks() {
  test("a: account shell, allowlisted environment, and bash execution", async () => {
    const result = await inside(
      "root",
      [
        "t40-connect-probe wait /home/omo/omo-u-aaaaaaaaaa/.omo/agent/rpc/rpc.sock",
        "printf 'A='; getent passwd omo-u-aaaaaaaaaa",
        "printf 'B='; getent passwd omo-u-bbbbbbbbbb",
        `printf 'ENV='; runuser -u omo-u-aaaaaaaaaa -- sh -c 'xargs -0 -n1 printf \"%s\\\\n\" < /proc/${engines.A.pid}/environ'`,
        "printf 'BASH='; runuser -u omo-u-aaaaaaaaaa -- /bin/bash -lc 'printf bash-tool-ok'",
      ].join(" && "),
    );
    const turn = await inside(
      "omo-u-aaaaaaaaaa",
      "node /usr/local/bin/t40-rpc-probe.mjs turn /home/omo/omo-u-aaaaaaaaaa/.omo/agent/rpc/rpc.sock",
    );
    const envText = result.stdout.split("ENV=")[1]?.split("BASH=")[0] ?? "";
    const allowed = new Set([
      "HOME",
      "USER",
      "LOGNAME",
      "SHELL",
      "PATH",
      "LANG",
      "TZ",
      "HTTP_PROXY",
      "HTTPS_PROXY",
      "NO_PROXY",
      "TMPDIR",
      "OMO_CODING_AGENT_DIR",
    ]);
    const envKeys = envText.trim().split("\n").map((line) => line.split("=", 1)[0]);
    const shellOK = result.stdout.includes(":/bin/bash");
    const envOK = envKeys.every((key) => allowed.has(key)
      || key.startsWith("OMO_")
      || key.startsWith("SENPI_"))
      && envKeys.includes("TMPDIR")
      && !envText.includes("TH_");
    const bashOK = result.stdout.includes("BASH=bash-tool-ok");
    const turnReport = JSON.parse(turn.stdout.trim().split("\n").at(-1));
    const bashToolOK = turnReport.toolBashSucceeded
      && turnReport.evalOutput.includes(`OUT-21101-/home/omo/omo-u-aaaaaaaaaa-/home/omo/omo-u-aaaaaaaaaa/.tmp`);
    const resultWithTool = {
      command: [result.command, turn.command],
      stdout: `${result.stdout}Local fake-provider eval/tool.bash turn:\n${turn.stdout}`,
      stderr: `${result.stderr}${turn.stderr}`,
      exitCode: result.exitCode || turn.exitCode,
    };
    const passed = resultWithTool.exitCode === 0 && shellOK && envOK && bashOK && bashToolOK;
    outcomes.set(names.a, {
      status: passed ? "VALIDATED" : "REFUTED",
      summary: `shell=${shellOK}, allowlist=${envOK}, bash executable=${bashOK}, Omo bash tool=${bashToolOK}`,
    });
    await record(names.a, passed ? "VALIDATED" : "REFUTED", resultWithTool);
    expect({ shellOK, envOK, bashOK, bashToolOK }).toEqual({
      shellOK: true,
      envOK: true,
      bashOK: true,
      bashToolOK: true,
    });
  }, 120_000);

  test("b: group-readable skill loads and reload is observed", async () => {
    const readiness = await inside(
      "root",
      [
        "t40-connect-probe wait /home/omo/omo-u-aaaaaaaaaa/.omo/agent/rpc/rpc.sock",
        "t40-connect-probe wait /home/omo/omo-u-bbbbbbbbbb/.omo/agent/rpc/rpc.sock",
        "printf 'both supervisor engines expose rpc.sock\\n'",
      ].join(" && "),
    );
    const settings = await inside(
      "root",
      [
        "printf 'A settings='; cat /home/omo/omo-u-aaaaaaaaaa/.omo/agent/settings.json",
        "printf 'A skill='; stat -c 'mode=%a uid=%u gid=%g' /projects/t40-group-skill/SKILL.md",
        "runuser -u omo-u-aaaaaaaaaa -- test -r /projects/t40-group-skill/SKILL.md",
        "printf 'A skill readable by engine uid\\n'",
      ].join(" && "),
    );
    const privateDir = await inside(
      "root",
      "stat -c 'private skill mode=%a uid=%u' /home/omo/omo-u-aaaaaaaaaa/.omo/agent/private-skill",
    );
    const loaded = await inside(
      "omo-u-aaaaaaaaaa",
      "node /usr/local/bin/t40-rpc-probe.mjs reload /home/omo/omo-u-aaaaaaaaaa/.omo/agent/rpc/rpc.sock /projects/t40-late-skills",
    );
    const denied = await inside(
      "omo-u-bbbbbbbbbb",
      "node /usr/local/bin/t40-rpc-probe.mjs commands /home/omo/omo-u-bbbbbbbbbb/.omo/agent/rpc/rpc.sock",
    );
    const report = JSON.parse(loaded.stdout.trim().split("\n").at(-1));
    const hasSkill = report.groupSkillAtStart;
    const lateSkillAppearsAfterReload = report.lateSkillBeforeReload === false
      && report.lateSkillAfterReload;
    const privateSkillHidden = !denied.stdout.includes("t40-private-skill");
    const reloadObserved = report.reloadSuccess
      && report.groupSkillAfterReload;
    const joined = {
      command: [readiness.command, settings.command, privateDir.command, loaded.command, denied.command],
      stdout: `readiness:\n${readiness.stdout}settings:\n${settings.stdout}0700 control:\n${privateDir.stdout}A:\n${loaded.stdout}B:\n${denied.stdout}`,
      stderr: `${readiness.stderr}${settings.stderr}${privateDir.stderr}${loaded.stderr}${denied.stderr}`,
      exitCode: readiness.exitCode || settings.exitCode || privateDir.exitCode || loaded.exitCode || denied.exitCode,
    };
    const passed = readiness.exitCode === 0 && settings.exitCode === 0
      && privateDir.exitCode === 0 && privateDir.stdout.includes("mode=700")
      && loaded.exitCode === 0 && denied.exitCode === 0
      && hasSkill && lateSkillAppearsAfterReload && privateSkillHidden && reloadObserved;
    outcomes.set(names.b, {
      status: passed ? "VALIDATED" : "REFUTED",
      summary: `group skill=${hasSkill}, late skill appears only after reload=${lateSkillAppearsAfterReload}, 0700 private skill hidden=${privateSkillHidden}, reload response=${reloadObserved}`,
    });
    await record(names.b, passed ? "VALIDATED" : "REFUTED", joined);
    expect({ hasSkill, lateSkillAppearsAfterReload, privateSkillHidden, reloadObserved }).toEqual({
      hasSkill: true,
      lateSkillAppearsAfterReload: true,
      privateSkillHidden: true,
      reloadObserved: true,
    });
  }, 120_000);

  test("c: HOME override changes default skill discovery", async () => {
    const result = await inside(
      "root",
      [
        "install -d -o 21101 -g 21101 -m 0700 /tmp/t40-home-override/.agents/skills/t40-home-skill",
        "printf '%s\\n' '---' 'name: t40-home-skill' 'description: HOME override probe' '---' 'HOME override skill.' > /tmp/t40-home-override/.agents/skills/t40-home-skill/SKILL.md",
        "chown 21101:21101 /tmp/t40-home-override/.agents/skills/t40-home-skill/SKILL.md",
        "chmod 0600 /tmp/t40-home-override/.agents/skills/t40-home-skill/SKILL.md",
        "install -d -o 21101 -g 21101 -m 0700 /tmp/t40-home-override/.omo/agent",
        "install -d -o 21101 -g 21101 -m 0700 /tmp/t40-home-override/.omo/agent/rpc",
        "install -d -o 21101 -g 21101 -m 0700 /tmp/t40-home-override/.tmp",
        "(setpriv --reuid 21101 --regid 21101 --init-groups env HOME=/tmp/t40-home-override TMPDIR=/tmp/t40-home-override/.tmp OMO_CODING_AGENT_DIR=/tmp/t40-home-override/.omo/agent omo --mode rpc --multi-session --listen unix:///tmp/t40-home-override/.omo/agent/rpc/rpc.sock >/tmp/t40-home-omo.log 2>&1 &)",
        "t40-connect-probe probe /tmp/t40-home-override/.omo/agent/rpc/rpc.sock || { result=$?; cat /tmp/t40-home-omo.log; exit \"$result\"; }",
      ].join(" && "),
    );
    const discovered = result.stdout.includes("t40-home-skill");
    const passed = result.exitCode === 0 && discovered;
    outcomes.set(names.c, {
      status: passed ? "VALIDATED" : "REFUTED",
      summary: `custom HOME skill discovered=${discovered}`,
    });
    await record(names.c, passed ? "VALIDATED" : "REFUTED", result);
    expect(discovered).toBe(true);
  }, 120_000);

  test("d: traversal ACL and supervisor broker pass an engine socket", async () => {
    const inspect = await inside("webchat", `t40-connect-probe inspect ${engines.A.engineId}`);
    const paths = await inside(
      "root",
      [
        "printf 'TRAVERSE='",
        "runuser -u omo-u-bbbbbbbbbb -- test -x /home/omo/omo-u-aaaaaaaaaa",
        "runuser -u omo-u-bbbbbbbbbb -- test -x /home/omo/omo-u-aaaaaaaaaa/.omo",
        "runuser -u omo-u-bbbbbbbbbb -- test -x /home/omo/omo-u-aaaaaaaaaa/.omo/agent",
        "runuser -u omo-u-aaaaaaaaaa -- /bin/bash -c 'umask 0077; printf t40-goal > /projects/t40-project/goal.json'",
        "printf 'WRITE='",
        "if runuser -u omo-u-bbbbbbbbbb -- test -w /home/omo/omo-u-aaaaaaaaaa/.omo/agent; then echo allowed; else echo denied; fi",
        "printf 'GOAL='; stat -c 'mode=%a uid=%u gid=%g' /projects/t40-project/goal.json",
        "getfacl -cp /projects/t40-project/goal.json",
      ].join(" && "),
    );
    const turn = await inside(
      "omo-u-aaaaaaaaaa",
      "node /usr/local/bin/t40-rpc-probe.mjs turn /home/omo/omo-u-aaaaaaaaaa/.omo/agent/rpc/rpc.sock",
    );
    const turnReport = JSON.parse(turn.stdout.trim().split("\n").at(-1));
    const generatedSession = await inside("webchat", `cat '${turnReport.sessionFile}'`);
    const sessionStat = await inside("webchat", `stat -c 'mode=%a uid=%u gid=%g' '${turnReport.sessionFile}' && getfacl -cp '${turnReport.sessionFile}'`);
    const goalRead = await inside("webchat", "cat /projects/t40-project/goal.json");
    const broker = inspect.stdout.includes('"fdAttached":true')
      && inspect.stdout.includes('"handshake":true')
      && inspect.stdout.includes('"engineUid":21101');
    const traversal = paths.exitCode === 0 && paths.stdout.includes("WRITE=denied");
    const sessionReadable = turnReport.toolBashSucceeded
      && turnReport.sessionFile.length > 0
      && sessionStat.exitCode === 0
      && sessionStat.stdout.includes("mode=640")
      && sessionStat.stdout.includes("user:webchat:r-x")
      && sessionStat.stdout.includes("mask::r--")
      && generatedSession.exitCode === 0;
    const goalReadable = goalRead.exitCode === 0;
    const result = {
      command: [inspect.command, paths.command, turn.command, sessionStat.command, generatedSession.command, goalRead.command],
      stdout: `BROKER:\n${inspect.stdout}ACL setup:\n${paths.stdout}Omo-generated session turn:\n${turn.stdout}Omo session mode and ACL:\n${sessionStat.stdout}Webchat session read:\n${generatedSession.stdout}GOAL:\n${goalRead.stdout}`,
      stderr: `${inspect.stderr}${paths.stderr}${turn.stderr}${sessionStat.stderr}${generatedSession.stderr}${goalRead.stderr}`,
      exitCode: broker && traversal && sessionReadable && goalReadable ? 0 : 1,
    };
    const passed = broker && traversal && sessionReadable && goalReadable;
    outcomes.set(names.d, {
      status: passed ? "VALIDATED" : "REFUTED",
      summary: `brokered connect and SO_PEERCRED=${broker}, traverse-only=${traversal}, omo-created session mode 0640 and webchat read=${sessionReadable}, goal read=${goalReadable}`,
    });
    await record(names.d, passed ? "VALIDATED" : "REFUTED", result);
    expect({ broker, traversal, sessionReadable, goalReadable }).toEqual({
      broker: true,
      traversal: true,
      sessionReadable: true,
      goalReadable: true,
    });
  }, 120_000);
}
