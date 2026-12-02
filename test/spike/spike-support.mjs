import { resolve } from "node:path";

export const root = resolve(import.meta.dir, "../..");
export const image = "t40-spike:task40-a3";
export const container = "t40-task40-a3-spike";
export const network = "t40-task40-a3-network";
export const volumes = [
  "t40-task40-a3-state",
  "t40-task40-a3-homes",
  "t40-task40-a3-projects",
];
export const evidence = resolve(
  root,
  ".omo/evidence/multi-user-oidc-projects-teams/attempt-3/task-40-multi-user-oidc-projects-teams.txt",
);
export const resultsDoc = resolve(root, "docs/v2/multi-user-spike.md");
export const engines = { A: undefined, B: undefined };
export const evidenceRun = `Task 40 acceptance ${new Date().toISOString()}`;

export async function run(program, args, options = {}) {
  const proc = Bun.spawn([program, ...args], {
    cwd: root,
    env: process.env,
    stdin: "ignore",
    stdout: "pipe",
    stderr: "pipe",
    ...options,
  });
  const [stdout, stderr, exitCode] = await Promise.all([
    new Response(proc.stdout).text(),
    new Response(proc.stderr).text(),
    proc.exited,
  ]);
  return { command: [program, ...args], stdout, stderr, exitCode };
}

export async function docker(...args) {
  return run("docker", args);
}

export async function inside(user, command) {
  return docker("exec", "--user", user, container, "bash", "-lc", command);
}

export async function record(name, status, result) {
  const output = [
    `## ${evidenceRun} - ${name}: ${status}`,
    "",
    `Command: \`${JSON.stringify(result.command)}\``,
    "",
    "```text",
    `stdout:\n${result.stdout || "(empty)"}`,
    `stderr:\n${result.stderr || "(empty)"}`,
    `exit ${result.exitCode}`,
    "```",
    "",
  ].join("\n");
  const evidenceFile = Bun.file(evidence);
  const previous = await evidenceFile.exists() ? await evidenceFile.text() : "";
  await Bun.write(evidence, `${previous}\n${output}`);

  const checks = [
    "a. account shell, allowlisted environment, and bash execution",
    "b. group-readable skill discovery and /reload",
    "c. HOME override and ~/.agents/skills resolution",
    "d. traverse ACLs, brokered connect, peer credentials, and session reads",
    "e. supplementary-group changes require process restart",
    "f. tini reaps killed engine processes without zombies",
    "g. default ACL preserves group-write for mode 0664",
  ];
  const doc = [
    "# Multi-user omo container spike",
    "",
    "Pinned runtime: `omo-ai@5.1.4` (`omo 5.1.4`, engine `senpi 2026.9.29-5`).",
    "Image is built from the task-40 worktree Dockerfile; the spike Dockerfile is under `test/spike/`.",
    "",
    "| Assumption | Status | Result |",
    "| --- | --- | --- |",
    ...checks.map((label) => {
      const item = outcomes.get(label);
      return `| ${label} | ${item?.status ?? "not run"} | ${item?.summary ?? ""} |`;
    }),
    "",
    "The attempt evidence file contains the exact command transcript for each check.",
    "",
  ].join("\n");
  await Bun.write(resultsDoc, doc);
}

export const outcomes = new Map();

export async function startRuntime() {
  const dockerArchitecture = await docker("info", "--format", "{{.Architecture}}");
  if (dockerArchitecture.exitCode !== 0) {
    throw new Error(`Docker architecture lookup failed: ${dockerArchitecture.stderr}`);
  }
  const goarch = new Map([
    ["aarch64", "arm64"],
    ["x86_64", "amd64"],
  ]).get(dockerArchitecture.stdout.trim()) ?? dockerArchitecture.stdout.trim();
  const runtimeImage = await docker(
    "build",
    "--tag",
    "t40-omo:task40-a3",
    ".",
  );
  if (runtimeImage.exitCode !== 0) {
    throw new Error(`worktree runtime image build failed: ${runtimeImage.stderr}`);
  }
  const goBuild = await run(
    "go",
    ["build", "-trimpath", "-o", "/tmp/t40-connect-probe", "./test/spike"],
    {
      env: {
        ...process.env,
        GOOS: "linux",
        GOARCH: goarch,
        CGO_ENABLED: "0",
      },
    },
  );
  if (goBuild.exitCode !== 0) throw new Error(`connect probe build failed: ${goBuild.stderr}`);
  const built = await docker(
    "build",
    "--quiet",
    "--file",
    "test/spike/Dockerfile",
    "--tag",
    image,
    "--build-arg",
    "OMO_IMAGE=t40-omo:task40-a3",
    "--build-context",
    "probe=/tmp",
    "test/spike",
  );
  if (built.exitCode !== 0) throw new Error(`spike image build failed: ${built.stderr}`);
  const started = await docker(
    "compose",
    "--project-name",
    "t40-task40-a3",
    "--file",
    "test/spike/compose.yaml",
    "up",
    "--detach",
    "--wait",
    "--wait-timeout",
    "120",
    "--no-build",
  );
  if (started.exitCode !== 0) throw new Error(`spike container start failed: ${started.stderr}`);
  const setup = await inside(
    "root",
    [
      "groupadd --gid 21101 omo-u-aaaaaaaaaa",
      "groupadd --gid 21102 omo-u-bbbbbbbbbb",
      "useradd --uid 21101 --gid 21101 --home-dir /home/omo/omo-u-aaaaaaaaaa --shell /bin/bash --no-create-home omo-u-aaaaaaaaaa",
      "useradd --uid 21102 --gid 21102 --home-dir /home/omo/omo-u-bbbbbbbbbb --shell /bin/bash --no-create-home omo-u-bbbbbbbbbb",
      "install -d -o 21101 -g 21101 -m 0700 /home/omo/omo-u-aaaaaaaaaa",
      "install -d -o 21102 -g 21102 -m 0700 /home/omo/omo-u-bbbbbbbbbb",
      "install -d -o 21101 -g 21101 -m 0700 /home/omo/omo-u-aaaaaaaaaa/.omo/agent",
      "install -d -o 21102 -g 21102 -m 0700 /home/omo/omo-u-bbbbbbbbbb/.omo/agent",
      "install -d -o 21102 -g 21102 -m 0700 /home/omo/omo-u-bbbbbbbbbb/.tmp",
      "install -d -o 21101 -g 21101 -m 0700 /home/omo/omo-u-aaaaaaaaaa/.omo/agent/rpc",
      "install -d -o 21102 -g 21102 -m 0700 /home/omo/omo-u-bbbbbbbbbb/.omo/agent/rpc",
      "install -d -o 21101 -g 21101 -m 0700 /home/omo/omo-u-aaaaaaaaaa/.omo/agent/sessions",
      "setfacl -m u:21102:--x /home/omo/omo-u-aaaaaaaaaa /home/omo/omo-u-aaaaaaaaaa/.omo /home/omo/omo-u-aaaaaaaaaa/.omo/agent",
      "setfacl -m u:webchat:--x /home/omo/omo-u-aaaaaaaaaa /home/omo/omo-u-aaaaaaaaaa/.omo /home/omo/omo-u-aaaaaaaaaa/.omo/agent",
      "setfacl -m u:webchat:r-x /home/omo/omo-u-aaaaaaaaaa/.omo/agent/sessions",
      "setfacl -d -m u:webchat:r-x /home/omo/omo-u-aaaaaaaaaa/.omo/agent/sessions",
      "install -d -o 21101 -g 21101 -m 0700 /home/omo/omo-u-aaaaaaaaaa/.omo/agent/private-skill",
      "printf '%s\\n' '---' 'name: t40-private-skill' 'description: inaccessible control' '---' 'Private control skill.' > /home/omo/omo-u-aaaaaaaaaa/.omo/agent/private-skill/SKILL.md",
      "chown 21101:21101 /home/omo/omo-u-aaaaaaaaaa/.omo/agent/private-skill/SKILL.md",
      "chmod 0600 /home/omo/omo-u-aaaaaaaaaa/.omo/agent/private-skill/SKILL.md",
      "install -d -o root -g 21101 -m 0750 /projects/t40-group-skill",
      "printf '%s\\n' '---' 'name: t40-group-skill' 'description: t40 group-readable skill' '---' 'Use the t40 group skill.' > /projects/t40-group-skill/SKILL.md",
      "chown root:21101 /projects/t40-group-skill/SKILL.md",
      "chmod 0640 /projects/t40-group-skill/SKILL.md",
      "install -d -o root -g 21101 -m 0770 /projects/t40-late-skills",
      "printf '%s\\n' '{\"defaultProvider\":\"t40fake\",\"defaultModel\":\"fake\",\"skills\":[\"/projects/t40-group-skill\",\"/projects/t40-late-skills\"]}' > /home/omo/omo-u-aaaaaaaaaa/.omo/agent/settings.json",
      "chown 21101:21101 /home/omo/omo-u-aaaaaaaaaa/.omo/agent/settings.json",
      "chmod 0600 /home/omo/omo-u-aaaaaaaaaa/.omo/agent/settings.json",
      "printf '%s\\n' '{\"skills\":[\"/home/omo/omo-u-aaaaaaaaaa/.omo/agent/private-skill\"]}' > /home/omo/omo-u-bbbbbbbbbb/.omo/agent/settings.json",
      "chown 21102:21102 /home/omo/omo-u-bbbbbbbbbb/.omo/agent/settings.json",
      "chmod 0600 /home/omo/omo-u-bbbbbbbbbb/.omo/agent/settings.json",
      "printf '%s\\n' '{\"providers\":{\"t40fake\":{\"baseUrl\":\"http://127.0.0.1:18799/v1\",\"api\":\"openai-completions\",\"apiKey\":\"dummy\",\"compat\":{\"supportsDeveloperRole\":false,\"supportsReasoningEffort\":false},\"models\":[{\"id\":\"fake\"}]}}}' > /home/omo/omo-u-aaaaaaaaaa/.omo/agent/models.json",
      "chown 21101:21101 /home/omo/omo-u-aaaaaaaaaa/.omo/agent/models.json",
      "chmod 0600 /home/omo/omo-u-aaaaaaaaaa/.omo/agent/models.json",
      "(node /usr/local/bin/t40-fake-provider.mjs >/tmp/t40-fake-provider.log 2>&1 &) && for attempt in $(seq 1 50); do if grep -q 'fake provider listening' /tmp/t40-fake-provider.log; then break; fi; sleep 0.1; done && grep -q 'fake provider listening' /tmp/t40-fake-provider.log",
      "install -d -o 21101 -g 21101 -m 0770 /projects/t40-project",
      "setfacl -m u:webchat:r-x /projects/t40-project",
      "setfacl -d -m u:webchat:r-x /projects/t40-project",
      "test -S /run/omo-webchat/supervisor.sock",
    ].join(" && "),
  );
  if (setup.exitCode !== 0) throw new Error(`fixture setup failed: ${setup.stderr}`);
  return { dockerArchitecture, goarch, runtimeImage, goBuild, built, started, setup };
}

export async function stopRuntime() {
  return docker(
    "compose",
    "--project-name",
    "t40-task40-a3",
    "--file",
    "test/spike/compose.yaml",
    "down",
    "--volumes",
    "--remove-orphans",
  );
}
