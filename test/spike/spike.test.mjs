import { afterAll, beforeAll, describe } from "bun:test";
import { registerCoreChecks } from "./spike-checks-a-d.mjs";
import { registerProcessChecks } from "./spike-checks-e-g.mjs";
import {
  container,
  engines,
  image,
  inside,
  record,
  startRuntime,
  stopRuntime,
} from "./spike-support.mjs";

const suiteStartedAt = performance.now();

describe("task 40 container spike", () => {
  let fixtureReady = false;

  beforeAll(async () => {
    fixtureReady = true;
    const runtime = await startRuntime();
    const a = await inside(
      "webchat",
      "t40-connect-probe spawn omo-u-aaaaaaaaaa /home/omo/omo-u-aaaaaaaaaa/.omo/agent",
    );
    const b = await inside(
      "webchat",
      "t40-connect-probe spawn omo-u-bbbbbbbbbb /home/omo/omo-u-bbbbbbbbbb/.omo/agent",
    );
    if (a.exitCode !== 0 || b.exitCode !== 0) {
      throw new Error(`engine spawn failed: A=${a.stderr} B=${b.stderr}`);
    }
    engines.A = JSON.parse(a.stdout);
    engines.B = JSON.parse(b.stdout);
    await record("Fixture creation", "READY", {
      command: [
        runtime.goBuild.command,
        runtime.runtimeImage.command,
        runtime.built.command,
        runtime.started.command,
        runtime.setup.command,
        a.command,
        b.command,
      ],
      stdout: [
        `image=${image}`,
        `dockerArchitecture=${runtime.dockerArchitecture.stdout.trim()} GOARCH=${runtime.goarch}`,
        runtime.runtimeImage.stdout.trim(),
        `container=${container}`,
        `network=t40-task40-a3-network`,
        `volumes=t40-task40-a3-state,t40-task40-a3-homes,t40-task40-a3-projects`,
        `engineA=${JSON.stringify(engines.A)}`,
        `engineB=${JSON.stringify(engines.B)}`,
        `goBuild=${runtime.goBuild.stdout.trim()}`,
        `spikeBuild=${runtime.built.stdout.trim()}`,
        runtime.started.stdout,
        runtime.setup.stdout,
        a.stdout,
        b.stdout,
      ].join("\n"),
      stderr: [
        runtime.built.stderr,
        runtime.started.stderr,
        runtime.setup.stderr,
        a.stderr,
        b.stderr,
      ].join("\n"),
      exitCode: 0,
    });
  }, 300_000);

  afterAll(async () => {
    if (!fixtureReady) return;
    const cleanup = await stopRuntime();
    await record("Cleanup", "RECEIPT", {
      command: cleanup.command,
      stdout: `${cleanup.stdout}\nKept images: t40-omo:task40-a3 and t40-spike:task40-a3.`,
      stderr: cleanup.stderr,
      exitCode: cleanup.exitCode,
    });
    await record("Acceptance suite duration", "RECEIPT", {
      command: ["bun", "test", "test/spike/spike.test.mjs"],
      stdout: `${Math.round(performance.now() - suiteStartedAt)} ms including fixture build and cleanup.`,
      stderr: "",
      exitCode: cleanup.exitCode,
    });
  });

  registerCoreChecks();
  registerProcessChecks();
});
