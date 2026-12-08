# omo-webchat (npm wrapper)

`npx`-able wrapper that launches the prebuilt **omo-webchat** server binary for
your platform. You run one command; this package picks the right binary,
forwards all flags verbatim, and passes the exit code / signals through.

## Prerequisites

- **Node 18 or newer** for the `npx` path (this package's `engines` range).
  Bun users can run `bunx @constructorfleet/omo-webchat@latest ...` or `bunx --bun
  @constructorfleet/omo-webchat@latest ...` instead; no Node installation is required for the
  pure Bun path. Note: `bunx --bun` was observed to fail to launch the
  wrapper on the tested hosted Windows setup with Bun 1.4.2 (it exits after
  installation without running the package). On that setup prefer `npx` or
  plain `bunx`.
- The **official `omo` CLI** at runtime to answer chats. It is an external
  program, not bundled by default. See "Agent resolution" below.

## Usage

```sh
npx @constructorfleet/omo-webchat@latest --password <secret> --port <port> --root <root>
```

Stable versions publish under the `latest` dist-tag and prereleases under
`next`, so `npx @constructorfleet/omo-webchat@next` selects the newest release candidate.

Supported server flags: `--host`, `--port`, `--password`, `--root`,
`--state-dir`, `--provider`, `--daemon`, `--stop`, `--status`
(environment equivalents: `TH_HOST`, `TH_PORT`, `TH_PASSWORD`, `TH_ROOT`,
`TH_STATE_DIR`). Everything after `omo-webchat` is forwarded to the binary
untouched.

## How it works

- `optionalDependencies` pulls in exactly one matching binary package
  (`@constructorfleet/omo-webchat-darwin-arm64`, `@constructorfleet/omo-webchat-darwin-x64`,
  `@constructorfleet/omo-webchat-linux-x64`, `@constructorfleet/omo-webchat-linux-arm64`,
  `@constructorfleet/omo-webchat-windows-x64`, `@constructorfleet/omo-webchat-windows-arm64`) at the **same version**
  as this wrapper. npm skips the ones for other platforms.
- The shim resolves the platform package via `require.resolve`, loads its
  `index.js` entrypoint to obtain the absolute binary path, and execs it with
  `stdio: 'inherit'` and no shell.
- The child's exit code is propagated; `SIGINT`/`SIGTERM` are forwarded.
- If no package matches your `platform`/`arch`, you get an actionable error
  naming both and the shim exits non-zero.

Platform package contract (for maintainers): package named
`omo-webchat-<os>-<arch>`, versioned in lockstep with this wrapper, shipping
the goreleaser artifact (`omo-webchat_<os>_<arch>.tar.gz` -> `omo-webchat`
binary) under `exe/omo-webchat-bin`. Its `index.js` exports that binary's
absolute path. Windows follows the same contract with the goreleaser zip
(`omo-webchat_windows_<arch>.zip` -> `omo-webchat.exe`) shipped as
`@constructorfleet/omo-webchat-windows-<arch>` / `exe/omo-webchat-bin.exe`.

## Agent resolution (`CHAT_PI_BINARY`)

The webchat server runs every chat as a logical session on one shared
external omo process (`omo --mode rpc --multi-session`); it does not spawn a
separate engine per chat. Before launching, the shim resolves the agent
binary and injects it into the child environment as `CHAT_PI_BINARY`, in
this precedence:

1. `CHAT_PI_BINARY` if already set in your environment (used as-is);
2. `omo` found on your `PATH`;
3. an optionally bundled `omo-ai` package (its `bin/omo.js`), **only if
   present** — it is never a hard dependency;
4. otherwise a warning is printed with fix instructions; the server still
   launches so `--status`/`--stop`/`--provider` flows remain usable.

If your `PATH` already contains a different program named `omo` (a name
collision), the shim would pick it up at step 2. Set `CHAT_PI_BINARY` to the
absolute path of the official omo CLI to override every other resolution
step explicitly.

On Windows, both Bun's `omo.exe` and the standard `omo.cmd` created by
`npm install -g omo-ai` are supported. The server resolves the official
npm shim to its `omo-ai/bin/omo.js` entry and launches Node directly with an
argument array, without a command shell. A sibling `node.exe` takes precedence
over Node on PATH, matching npm. Node must satisfy the installed omo-ai
package's engine requirement (Node 24+ for current releases).
`CHAT_PI_BINARY` can also point directly to that `omo.js` file. Unrecognized
batch wrappers are rejected; point the variable at the intended entry instead.

To override everything, point the variable at any agent binary:

```sh
CHAT_PI_BINARY=/usr/local/bin/omo npx @constructorfleet/omo-webchat@latest --password <secret> --port <port> --root <root>
```

## Enabling bundled omo

The `omo-ai` integration ships switched **off**: JSON cannot carry comments,
so it is not listed in `package.json`. To enable it, add **one line** to
`optionalDependencies` in `package.json`:

```json
"omo-ai": "<version-from-the-latest-dist-tag>"
```

On the next install the shim finds
`omo-ai/bin/omo.js`, exports it as `CHAT_PI_BINARY`, and the server runs
with bundled omo. Remove the line to revert.
