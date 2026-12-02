import { test, expect } from 'bun:test';
import { readFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { spawnSync } from 'node:child_process';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = fileURLToPath(new URL('../', import.meta.url));
const release = Bun.YAML.parse(readFileSync(path.join(root, '.github/workflows/release.yaml'), 'utf8'));
const packages = Bun.YAML.parse(readFileSync(path.join(root, '.github/workflows/package-ci.yaml'), 'utf8'));

function writeDockerTestShim(binDirectory) {
  writeFileSync(path.join(binDirectory, 'docker'), `#!/bin/bash
set -euo pipefail
[[ $1 == run ]] && shift
while [[ $1 == --* ]]; do
  case $1 in
    --volume|--workdir|--entrypoint|--env) shift 2 ;;
    --pull=always|--rm) shift ;;
    *) exit 65 ;;
  esac
done
[[ $1 == quay.io/skopeo/stable:latest ]] || exit 66
shift
exec bash "$@"
`, { mode: 0o755 });
}

test('the gated GHCR publisher consumes the validated multi-platform artifact without rebuilding', () => {
  const build = packages.jobs.build;
  expect(build.steps.map((step) => step.run ?? '').join('\n')).toContain('--platform linux/amd64,linux/arm64');
  expect(build.steps.map((step) => step.run ?? '').join('\n')).toContain('--output type=oci,dest=release-artifacts/omo-webchat-image.tar');
  expect(build.steps.some((step) => step.uses?.startsWith('docker/build-push-action@'))).toBe(false);

  const publish = release.jobs['image-publish'];
  expect(publish.needs).toEqual(['validate']);
  expect(publish.permissions).toEqual({ contents: 'read', packages: 'write' });
  expect(publish.environment).toBe('ghcr-release');
  const download = publish.steps.find((step) => step.uses?.startsWith('actions/download-artifact@'));
  expect(download.with['artifact-ids']).toBe('${{ needs.validate.outputs.artifact-id }}');
  expect(download.with.name).toBeUndefined();
  expect(publish.steps.some((step) => step.env?.GHCR_TOKEN === '${{ secrets.GITHUB_TOKEN }}')).toBe(true);
  expect(publish.steps.some((step) => /docker buildx build|goreleaser|docker\/build-push-action/.test(step.run ?? ''))).toBe(false);
});

test('the GHCR workflow publishes the existing OCI artifact under a lowercase repository name', () => {
  const publish = release.jobs['image-publish'];
  const step = publish.steps.find((candidate) => candidate.run?.includes('publish-oci-to-ghcr.sh'));
  expect(step).toBeDefined();
  const temporaryDirectory = mkdtempSync(path.join(os.tmpdir(), 'task36-publisher-'));
  const binDirectory = path.join(temporaryDirectory, 'bin');
  const scriptsDirectory = path.join(temporaryDirectory, 'scripts');
  const artifactDirectory = path.join(temporaryDirectory, 'release-artifacts');
  const capture = path.join(temporaryDirectory, 'skopeo-capture');
  mkdirSync(binDirectory);
  mkdirSync(scriptsDirectory);
  mkdirSync(artifactDirectory);
  writeDockerTestShim(binDirectory);
  writeFileSync(path.join(scriptsDirectory, 'publish-oci-to-ghcr.sh'), readFileSync(path.join(root, 'scripts/publish-oci-to-ghcr.sh')));
  writeFileSync(path.join(artifactDirectory, 'omo-webchat-image.tar'), 'already-built-oci-archive');
  writeFileSync(path.join(binDirectory, 'skopeo'), `#!/bin/bash
set -euo pipefail
if [[ $1 == login ]]; then
  cat > "$CAPTURE.token"
  exit 0
fi
if [[ $1 == copy ]]; then
  shift
  [[ $1 == --all ]] && shift
  printf '%s\\n' "$@" > "$CAPTURE.args"
  archive_ref=$1
  archive_path=\${archive_ref#oci-archive:}
  archive_path=\${archive_path%:release}
  cat "$archive_path" > "$CAPTURE.archive"
  exit 0
fi
exit 64
`, { mode: 0o755 });

  const result = spawnSync('bash', ['-c', step.run], {
    cwd: temporaryDirectory,
    encoding: 'utf8',
    env: {
      ...process.env,
      PATH: `${binDirectory}:${process.env.PATH}`,
      CAPTURE: capture,
      GITHUB_WORKSPACE: temporaryDirectory,
      GITHUB_REPOSITORY: 'ConstructorFleet/Some-Repo',
      GHCR_TOKEN: 'test-token-never-printed',
      GHCR_USER: 'test-actor',
      TAG: 'v1.2.3',
    },
  });

  try {
    if (result.status !== 0) throw new Error(result.stderr || result.stdout);
    expect(result.status).toBe(0);
    expect(readFileSync(`${capture}.args`, 'utf8').trim().split('\n')).toEqual([
      'oci-archive:release-artifacts/omo-webchat-image.tar:release',
      'docker://ghcr.io/constructorfleet/some-repo:v1.2.3',
    ]);
    expect(readFileSync(`${capture}.archive`, 'utf8')).toBe('already-built-oci-archive');
    expect(readFileSync(`${capture}.token`, 'utf8')).toBe('test-token-never-printed');
    expect(result.stdout + result.stderr).not.toContain('test-token-never-printed');
  } finally {
    rmSync(temporaryDirectory, { recursive: true, force: true });
  }
});

test('the GHCR publisher rejects malformed repository names before login or copy', () => {
  const publish = release.jobs['image-publish'];
  const step = publish.steps.find((candidate) => candidate.run?.includes('publish-oci-to-ghcr.sh'));
  expect(step).toBeDefined();
  const temporaryDirectory = mkdtempSync(path.join(os.tmpdir(), 'task36-invalid-repository-'));
  const binDirectory = path.join(temporaryDirectory, 'bin');
  const scriptsDirectory = path.join(temporaryDirectory, 'scripts');
  const artifactDirectory = path.join(temporaryDirectory, 'release-artifacts');
  mkdirSync(binDirectory);
  mkdirSync(scriptsDirectory);
  mkdirSync(artifactDirectory);
  writeDockerTestShim(binDirectory);
  writeFileSync(path.join(scriptsDirectory, 'publish-oci-to-ghcr.sh'), readFileSync(path.join(root, 'scripts/publish-oci-to-ghcr.sh')));
  writeFileSync(path.join(artifactDirectory, 'omo-webchat-image.tar'), 'already-built-oci-archive');
  const result = spawnSync('bash', ['-c', step.run], {
    cwd: temporaryDirectory,
    encoding: 'utf8',
    env: {
      ...process.env,
      PATH: `${binDirectory}:${process.env.PATH}`,
      GITHUB_WORKSPACE: temporaryDirectory,
      GITHUB_REPOSITORY: 'ConstructorFleet',
      GHCR_TOKEN: 'test-token-never-printed',
      GHCR_USER: 'test-actor',
      TAG: 'v1.2.3',
    },
  });

  try {
    expect(result.status).not.toBe(0);
    expect(result.stderr).toContain('GITHUB_REPOSITORY must be owner/repository');
    expect(result.stdout + result.stderr).not.toContain('test-token-never-printed');
  } finally {
    rmSync(temporaryDirectory, { recursive: true, force: true });
  }
});
