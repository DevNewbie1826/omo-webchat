<div align="center">

# omo-webchat

**A native fan-made app for [oh-my-openagent (omo)](https://github.com/code-yeongyu/oh-my-openagent).**
**Endless thanks, glory, and respect to the original omo.** 🙏

<img src="frontend/public/icon-512.png" width="180" alt="omo-webchat icon" />

The app icon was made by [@sanguneo](https://github.com/sanguneo). Thank you! 🎨

https://github.com/user-attachments/assets/b840fffa-9b70-40cb-b1df-a415d1337cbf

<sub>▶ 15-second intro film — <a href="docs/showreel/omo-webchat-showreel.mp4">Original MP4</a> · <a href="docs/showreel/README.md">How it was made</a></sub>

A local web UI for the omo CLI

[github.com/DevNewbie1826/omo-webchat](https://github.com/DevNewbie1826/omo-webchat)

</div>

## Screenshots

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/hero-desktop-dark.webp" />
    <img src="docs/images/readme/hero-desktop-light.webp" width="960" alt="omo-webchat desktop screenshot" />
  </picture>
</p>

### Mobile

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/mobile-dark.webp" />
    <img src="docs/images/readme/mobile-light.webp" width="860" alt="omo-webchat mobile screenshots" />
  </picture>
</p>

### Features

<table>
  <tr>
    <td width="50%" valign="top">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/dag-dark.webp" />
    <img src="docs/images/readme/dag-light.webp" width="480" alt="DAG graph" />
  </picture>
  <br /><b>DAG graph</b><br /><sub>Multi-agent runs as a live graph</sub>
    </td>
    <td width="50%" valign="top">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/agents-dark.webp" />
    <img src="docs/images/readme/agents-light.webp" width="480" alt="Subagents" />
  </picture>
  <br /><b>Subagents</b><br /><sub>Goal progress and the subagent roster</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/tools-dark.webp" />
    <img src="docs/images/readme/tools-light.webp" width="480" alt="Tool cards" />
  </picture>
  <br /><b>Tool cards</b><br /><sub>Running, done and failed at a glance</sub>
    </td>
    <td width="50%" valign="top">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/split-dark.webp" />
    <img src="docs/images/readme/split-light.webp" width="480" alt="Split panes" />
  </picture>
  <br /><b>Split panes</b><br /><sub>Several sessions side by side</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/files-tree-dark.webp" />
    <img src="docs/images/readme/files-tree-light.webp" width="480" alt="File browser" />
  </picture>
  <br /><b>File browser</b><br /><sub>Upload and browse folders</sub>
    </td>
    <td width="50%" valign="top">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/files-editor-dark.webp" />
    <img src="docs/images/readme/files-editor-light.webp" width="480" alt="File editor" />
  </picture>
  <br /><b>File editor</b><br /><sub>Edit and save in the browser</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/composer-dark.webp" />
    <img src="docs/images/readme/composer-light.webp" width="480" alt="Slash commands" />
  </picture>
  <br /><b>Slash commands</b><br /><sub>Search commands with `/`</sub>
    </td>
    <td width="50%" valign="top">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/skills-dark.webp" />
    <img src="docs/images/readme/skills-light.webp" width="480" alt="Skill palette" />
  </picture>
  <br /><b>Skill palette</b><br /><sub>Run skills with `$`</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/models-dark.webp" />
    <img src="docs/images/readme/models-light.webp" width="480" alt="Model picker" />
  </picture>
  <br /><b>Model picker</b><br /><sub>Pick a model and thinking level</sub>
    </td>
    <td width="50%" valign="top">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/settings-dark.webp" />
    <img src="docs/images/readme/settings-light.webp" width="480" alt="Settings" />
  </picture>
  <br /><b>Settings</b><br /><sub>Language, theme, font and size</sub>
    </td>
  </tr>
</table>

<p align="center">
  <sub>Images follow your GitHub theme; the projects and chats shown are demo examples.</sub>
</p>

---

## Quick start

Run it with one command, no install needed. Use whichever you prefer.

```sh
bunx @constructorfleet/omo-webchat@latest --password <password> --port 8080 --root <work folder>
```

```sh
npx @constructorfleet/omo-webchat@latest --password <password> --port 8080 --root <work folder>
```

Then open `http://127.0.0.1:8080` in your browser and log in with the password you passed to `--password`.

You need:

- The [omo](https://github.com/code-yeongyu/oh-my-openagent) CLI on your `PATH`. omo is what actually answers the chats.
- Bun for `bunx`, or Node 18+ for `npx`.

## Parameters

| Parameter | What it is | Default | When to change it |
|---|---|---|---|
| `--password` | The password you type to enter the web UI. | none (**required**) | Always set your own. Restarting the server requires logging in again. |
| `--port` | The number in the browser address `http://127.0.0.1:<port>`. | `8080` | Only when another program already uses 8080. |
| `--root` | The outermost folder visible in the file browser and workspaces. Nothing outside it is visible from the web. | home directory | Recommended: narrow it to the folder you work in (for example, the folder holding your projects). |
| `--host` | Which address the server accepts connections on. The default allows connections from this computer only. | `127.0.0.1` | Usually leave it. To reach it from other devices, keep this value and follow [Access from other devices](#access-from-other-devices) instead. |
| `--state-dir` | Where app state such as workspaces and chat lists is stored. | `$XDG_STATE_HOME/omo-webchat` or `~/.local/state/omo-webchat` | Rarely. Only when you want to keep state separate. |

- Every parameter can also come from an environment variable (`TH_PASSWORD`, `TH_PORT`, `TH_ROOT`, `TH_HOST`, `TH_STATE_DIR`). When both are set, the command-line parameter wins.
- If a different `omo` is on your `PATH`, or you want a specific build, set `CHAT_PI_BINARY` to the absolute path of the omo executable. That variable always wins.

## Access from other devices

To use it from your phone or another computer, keep the server running with the command above and create an HTTPS address with one of these tools. You do not need to change `--host`.

### Option 1. Tailscale (recommended)

A private network that connects only your own devices. If you are the only user, this is the safest and simplest option.

1. Install [Tailscale](https://tailscale.com/download) on the server computer and on the device you will connect from (for example, your phone), and sign in with the same account.
2. On the server computer, run:

   ```sh
   tailscale serve --bg 8080
   ```

3. Open the printed `https://<machine-name>.<tailnet-name>.ts.net` address in the browser on your other device.

- The first run may ask you to enable HTTPS for your tailnet; allow it from the link it prints.
- To stop sharing, run `tailscale serve reset`.
- Do not use `tailscale funnel`: it publishes the server to the whole internet.
- More: [Tailscale Serve docs](https://tailscale.com/docs/features/tailscale-serve)

### Option 2. Cloudflare Tunnel

Use this when the device you connect from cannot run Tailscale. **Anyone who knows the address can reach the login page.**

1. Install [cloudflared](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/downloads/).
2. On the server computer, run:

   ```sh
   cloudflared tunnel --url http://127.0.0.1:8080
   ```

3. Open the printed `https://<random-name>.trycloudflare.com` address. It changes on every run and disappears when you stop the command.

- Use it only for short sessions. For regular use, put [Cloudflare Access](https://developers.cloudflare.com/cloudflare-one/access-controls/applications/http-apps/self-hosted-public-app/) (for example, email verification) in front of a named tunnel.
- More: [Quick Tunnels docs](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/do-more-with-tunnels/trycloudflare/)

### Before you expose it

- **Use a long, hard-to-guess password.** Once logged in, someone can edit files and omo can run commands on this computer.
- **Behind a tunnel, a login ban locks out everyone.** The server bans an IP for one hour after 10 wrong passwords within an hour. Every request through a tunnel arrives from the same IP (`127.0.0.1`), so if someone else fails 10 times, you are locked out for an hour too. That is why Cloudflare Access is recommended when a public address stays open.

## Features

`omo-webchat` is a single Go binary that serves an embedded React SPA and runs every chat as a logical session on one shared omo process (`omo --mode rpc --multi-session`).

- Password-gated chat SPA, WebSocket streaming, GFM markdown
- Workspaces, file browser (upload / edit / download), `@` file mentions
- `/` slash commands, `$` skill palette, model picker, image attachments
- Horizontal/vertical split panes, Korean/English UI, font settings, mobile support

## Update omo and senpi together

Select or type `/update`, submit it, then choose **Update both**. The server
updates its configured omo installation to the latest omo-ai release on the same
channel as the current install (stable -> `omo-ai` from `latest`, prerelease
build -> `omo-ai@beta`) using that installation's package manager, including
the matching pinned senpi engine. It does not update a separately installed global senpi or omo-webchat itself. A provider-advertised
`/update` command retains precedence.

The action requires login and rejects concurrent update requests. Installation
failures remain visible without automatic retries. Closing the dialog does not
cancel installation; submit `/update` again in the same chat to see its result.
Unrecognized custom installations fail instead of updating a different installation.

Global npm-prefix and Bun installations are supported on macOS and Linux.
Windows in-place updates are rejected because loaded native-module locks can
leave a partial installation. On Windows, stop every omo/senpi process and
webchat first, then update with the installation's package manager in a terminal.

Installation does not replace the running engine. When the install finishes,
choose **Apply now** in the same dialog: it replaces just the engine process with
a fresh one and activates the new version without leaving omo-webchat. To apply
it later instead, **Restart omo engine** in the settings menu does the same
thing. Existing sessions are never forcibly restarted by this action.

## Restart the omo engine

Choose **Restart omo engine** in the settings menu, and the server replaces only
the running omo engine process with a fresh one. omo-webchat itself is never
restarted from the web UI, and you stay signed in.

Open chats reopen automatically on the new engine connection, but an answer that
is streaming at that moment is interrupted. The confirmation dialog warns when
chats are running. The action requires login, and installation updates and engine
restarts never run at the same time; a second request while one runs is refused.

A restart stops the engines this server started. On Linux and macOS it can also
retire an engine this server didn't start, such as one left behind after the
server was killed. If that engine serves this server's RPC socket, answers the RPC
handshake, runs as the same user and leads its own process group, its whole
process group is stopped and replaced by one this server starts, even when
another launcher started it. Chats running on it end. If the replacement still
isn't started by this server, the request is refused (409) as before. On Windows
a restart of an engine this server didn't start is still refused. A restart is also useful on its
own, without an update, when the engine has been running for a long time.

## Security

Binds to loopback (`127.0.0.1`) by default and has no in-process TLS — put a TLS reverse proxy in front when binding off loopback. Session tokens are memory-only, so a restart requires a new login.

## Multi-user mode

A team can share one server. People sign in through your OpenID Connect provider and each gets their own Linux account, home directory and omo engine inside a single container. Projects and teams share work through owner, editor and follower roles. Multi-user mode runs on Linux, from the container image, and needs a TLS reverse proxy in front.

The [multi-user guide](docs/multi-user.md) covers deployment with `docker-compose.example.yml`, identity provider setup, roles, the threat model, and importing an existing single-user install.

## Other install options

Running with `bunx`/`npx` above is recommended. To install the binary directly or build from source, see below.

### Platforms and detailed requirements

- macOS / Linux (amd64, arm64), Windows (amd64, arm64, zip release).
- Windows RPC uses authenticated named pipes. omo-ai 5.0.0 or later is supported, and Bun 1.4 or later is recommended. CI verifies with `omo-ai@5.1.4` (senpi `2026.9.29-5`), Bun `1.4.2`, and Node `24.15.0`. Put Bun's `omo.exe` or npm's `omo.cmd` on PATH. npm installs run the actual `omo.js` through Node; `CHAT_PI_BINARY` can also name the absolute `.js` entry path. The server starts a missing daemon or reuses a compatible one, and only terminates process trees it owns. Malformed, untrusted, or reparse-backed `.secret` files are rejected rather than overwritten; valid secrets are retained across shutdown and re-read on reconnect.
- On the tested hosted Windows setup with Bun 1.4.2, `bunx --bun` was observed to exit after installation without running the wrapper; use `npx` or plain `bunx` there.

### npm packages and release tags

The npm distribution is one wrapper package (`@constructorfleet/omo-webchat`) plus six platform binary packages (`@constructorfleet/omo-webchat-<os>-<arch>`). `optionalDependencies` installs exactly the one matching your platform, at the same version as the wrapper.

Stable versions publish under the `latest` tag; prereleases (for example `0.1.0-rc.1`) publish under `next`. Publication state changes over time, so check the npm package page and GitHub Releases to confirm the version you want is public. See [docs/releasing.md](docs/releasing.md) for the release pipeline and publication procedure.

### Install script (macOS / Linux)

```sh
curl -fsSL https://raw.githubusercontent.com/DevNewbie1826/omo-webchat/main/install.sh | sh
```

Pin a version or install path:

```sh
curl -fsSL https://raw.githubusercontent.com/DevNewbie1826/omo-webchat/main/install.sh | VERSION=vX.Y.Z INSTALL_DIR=~/.local/bin sh
```

### Install script (Windows)

Run in PowerShell 5.1 or newer; no administrator rights required.

```powershell
irm https://raw.githubusercontent.com/DevNewbie1826/omo-webchat/main/install.ps1 | iex
```

It downloads the release zip (`omo-webchat_windows_amd64.zip`), verifies its SHA-256 against `checksums.txt`, installs into `%LOCALAPPDATA%\Programs\omo-webchat`, and adds that directory to your user PATH (effective in new terminals).

Pass arguments to pin a version, choose a directory, or leave PATH alone:

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/DevNewbie1826/omo-webchat/main/install.ps1))) -Version vX.Y.Z -InstallDir C:\tools\omo-webchat -NoPathUpdate
```

Both Windows x64 and arm64 are supported; the matching asset is picked from your host architecture.

### Run after installing

```sh
omo-webchat --password <password> --port 8080 --root <work folder>
```

Parameters are the same as in [Parameters](#parameters). Background daemon (darwin/linux):

```sh
omo-webchat --password <password> --daemon   # start
omo-webchat --status                         # status
omo-webchat --stop                           # stop
```

### Build from source

```sh
make build   # frontend (npm ci + vite build), then go build → bin/omo-webchat
```

Requires Go 1.26 and Node 22. For local runs: `make run` (dev password `dev123`).

### Tests

```sh
go test ./...
cd frontend && npx vitest run
sh test/install_checksum_test.sh
pwsh -NoProfile -File test/install_ps1_test.ps1   # Windows installer
```
