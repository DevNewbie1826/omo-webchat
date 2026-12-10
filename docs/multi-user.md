# Multi-user mode

Multi-user mode lets a team share one omo-webchat server. People sign in through your OpenID Connect (OIDC) provider, and each person gets their own Linux account, home directory and omo engine inside a single container. Projects, teams and roles decide who can see and change what.

It runs on Linux only. The supported way to run it is the container image, which starts a small root supervisor next to the web server. The server refuses `--multi-user` on any other OS.

Everything in this guide is checked against the code in `internal/` and against the container end-to-end suite in `test/container/row37.test.mjs` (scenarios 0 to 10, which drive the real image with a fake identity provider). Where a behavior isn't covered by either, the guide says so.

## Three ways to run it

| Mode | How you get it | Who it's for |
|---|---|---|
| Password | `--password`, no OIDC flags | One person on a trusted machine. This is the original single-user setup. |
| sso-dev | `--oidc-issuer` without `--multi-user` | Development and QA of the sign-in flow only. |
| Multi-user | `--multi-user` plus the OIDC flags below | A team on a shared server. |

sso-dev signs people in and keeps their identities apart, but every user shares the server's one engine and one OS account. The server logs a warning at startup and only starts when `--host` is a loopback address. Don't put real work in it.

## Deploy with the image

When release-please cuts a release, `.github/workflows/release-please.yaml` publishes a multi-platform image (linux/amd64 and linux/arm64) to GitHub's container registry as `ghcr.io/<owner>/<repo>:latest` and `:<version>`. To build it yourself instead, run `docker compose -f docker-compose.example.yml build`. That builds `Dockerfile` and tags the result `omo-webchat:dev`. The build argument `OMO_VERSION` picks the omo release installed in the image. `EXTRA_TOOLS` adds large optional CLIs: a space-separated list where `gcloud` installs the Google Cloud CLI and `aws` installs AWS CLI v2, for example `docker compose -f docker-compose.example.yml build --build-arg EXTRA_TOOLS="gcloud aws"`. It is empty by default, and the published image leaves both out. See [Tools, SSH keys and Git access](#tools-ssh-keys-and-git-access) for what every image ships.

`docker-compose.example.yml` is the starting point. Copy it, then set at least these environment variables:

| Variable | What it does |
|---|---|
| `TH_PUBLIC_URL` | The URL people type in the browser, for example `https://chat.example.com`. |
| `TH_OIDC_ISSUER` | Your provider's issuer URL. See [the IdP section](#set-up-your-identity-provider). |
| `TH_OIDC_CLIENT_ID` | The client id you registered. |
| `TH_OIDC_CLIENT_SECRET` | The client secret. Use this or `--oidc-client-secret-file`, never both. |
| `TH_PASSWORD` | Password for the break-glass local admin. Set your own, since the example's default is `change-me`. |

Settings that have no environment variable go in the `command:` list of the service, because the entrypoint appends it to the server's own arguments:

```yaml
    command:
      - --admin-emails
      - you@example.com
      - --registration
      - invite
```

The entrypoint (`docker/entrypoint.sh`) does the rest. It starts the root supervisor, waits for its socket, then starts the server as the unprivileged `webchat` user with `--multi-user --host 0.0.0.0`. It reads `TH_STATE_DIR`, `TH_HOMES_DIR`, `TH_ROOT`, `TH_SUPERVISOR_SOCKET`, `TH_UID_RANGE` and `TH_LEGACY_AGENT_DIR` and turns them into the matching flags and supervisor settings. If either process exits, it stops the other and exits.

### Volumes

The example declares three named volumes, and all three matter:

| Mount | Holds |
|---|---|
| `/var/lib/omo-webchat` | Server state: the identity store, projects and chats, shared provider credentials. |
| `/home/omo` | One home directory per user, including each user's engine state and sessions. |
| `/projects` | Project folders. |

They must live on a filesystem that supports POSIX ACLs, because project sharing is built on ACLs. If the filesystem can't do ACLs, the server refuses to start and the error mentions ACLs. The suite checks this with `test/container/noacl.compose.yaml`.

The server also checks at startup that `--root` doesn't overlap `--homes-dir` or the state directory, and that the homes directory exists.

### Flags

Every flag below comes from `internal/config/config.go`. A flag with an environment variable uses the variable as its default, and a flag on the command line wins when both are set.

| Flag | Environment | Default | Notes |
|---|---|---|---|
| `--multi-user` | none | off | Linux only. Needs `--oidc-issuer` and `--public-url`. |
| `--public-url` | `TH_PUBLIC_URL` | none | Scheme and host only, no path. Used for OIDC redirects and cookies. |
| `--oidc-issuer` | `TH_OIDC_ISSUER` | none | Absolute http(s) URL, no query or fragment. Compared as written. |
| `--oidc-client-id` | `TH_OIDC_CLIENT_ID` | none | Required when an issuer is set. |
| `--oidc-client-secret-file` | `TH_OIDC_CLIENT_SECRET` holds the secret itself | none | There is deliberately no flag that takes the secret, since arguments show up in the process list. |
| `--oidc-scopes` | none | `openid email profile` | Space separated. Keep `openid` and `email`. |
| `--admin-emails` | none | none | Comma separated. See [Registration and admins](#registration-and-admins). |
| `--registration` | none | `invite` | `invite` or `open`. |
| `--oidc-only` | none | off | Turns the password form off completely. |
| `--homes-dir` | `TH_HOMES_DIR` in the container | `/home/omo` | Must exist and be absolute. |
| `--uid-range` | `TH_UID_RANGE` in the container | `20000-59999` | `min-max`, between 1000 and 65535. Caps how many accounts can exist at once. |
| `--supervisor-socket` | `TH_SUPERVISOR_SOCKET` in the container | `/run/omo-webchat/supervisor.sock` | Must be absolute. |
| `--max-engines` | none | `20` | Most engines running at once. |
| `--engine-idle` | none | `30m` | Idle time before an engine is stopped. |
| `--legacy-agent-dir` | `TH_LEGACY_AGENT_DIR` in the container | none | See [Import a single-user install](#import-a-single-user-install). |
| `--legacy-state-dir` | none | none | Same section. |
| `--legacy-path-map` | none | none | Repeatable `hostPrefix=containerPrefix`. |
| `--host` | `TH_HOST` | `127.0.0.1` | The container entrypoint passes `0.0.0.0`. |
| `--port` | `TH_PORT` | `8080` | |
| `--password` | `TH_PASSWORD` | none | Optional when an OIDC issuer is set. |
| `--root` | `TH_ROOT` | home directory | The container uses `/projects`. |
| `--state-dir` | `TH_STATE_DIR` | per-user state directory | The container uses `/var/lib/omo-webchat`. |

## Put a TLS proxy in front

The server speaks plain HTTP. Terminate TLS in a reverse proxy, and keep the container's published port off the public network. In the example compose file that means publishing `127.0.0.1:8080:8080` when the proxy runs on the same host, rather than the example's `8080:8080`.

Two things have to line up with the proxy:

- Preserve the public `Host` header. The WebSocket upgrade accepts an `Origin` whose host equals either the request's `Host` or the host in `--public-url`, so a proxy that rewrites `Host` still works only while `--public-url` names the address people use.
- Set `--public-url` to exactly the address people type, scheme included. Redirect URIs and cookies are built from it.

When `--public-url` starts with `https://`, the session cookie is named `__Host-th_session` and gets the `Secure` attribute, and the short-lived sign-in cookie is `Secure` too. With `http://` neither happens. Session cookies are always `HttpOnly` and `SameSite=Strict`.

The server ignores `X-Forwarded-For` on purpose. Client IP is always the connection's remote address, which matters for the login ban described under [the threat model](#threat-model).

## Set up your identity provider

### What the server needs from the provider

Create a confidential client that uses the authorization code flow. The server adds PKCE (S256), `state` and `nonce` itself. Register this redirect URI exactly:

```
<public-url>/api/auth/oidc/callback
```

For example, `https://chat.example.com/api/auth/oidc/callback`. The container itself must be able to reach the issuer URL, because discovery and the code exchange happen server side. It honors the standard `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY` variables, and the example compose file passes them through.

Discovery runs in the background at startup and retries with backoff. Until it succeeds, starting a sign-in answers 503 with the code `idp_unavailable`.

How a sign-in becomes a user:

- **Identity is the pair of issuer and `sub`.** Email never identifies anyone. A person who changes their email at the provider stays the same user. The flip side: if you change the issuer string, even by adding or dropping a trailing slash, every person looks new.
- **The issuer must match the provider's discovery document character for character.** The server never rewrites it, so a trailing slash that the provider includes has to be in `--oidc-issuer`, and one it leaves out has to stay out.
- **Claims come from the ID token only.** The server reads `sub`, `email`, `email_verified`, `name` and `preferred_username` from it and never calls the userinfo endpoint. `email_verified` may be a boolean or the strings `"true"` and `"false"`. The display name is the first of `name`, `preferred_username`, `email` and `sub`.
- **Only a verified email counts.** `--admin-emails` and email-matched invites both require `email_verified` to be true in the ID token.

Before you rely on any provider, sign in once and decode the ID token it issues. Confirm that `sub`, `email` and `email_verified` are there. Several providers below don't send them by default.

When a sign-in fails, the browser lands on `/login?error=<code>`. The codes are `expired`, `state_mismatch`, `idp_error`, `invalid_token`, `exchange_failed`, `idp_unavailable`, `not_invited`, `disabled` and `server_error`. The server log records the real cause for each one.

### Provider notes

Each note links the provider's own documentation. Where a provider's behavior couldn't be confirmed from its docs, this guide leaves it out.

**Google.** Issuer: `https://accounts.google.com`. With the `email` scope the ID token carries `email` and `email_verified`, and Google's own example shows `email_verified` as the string `"true"`, which the server accepts. Google's redirect URI match is exact, down to a trailing slash. The ID token also has an `hd` claim for Google Workspace domains, but the server doesn't check it, so `--registration open` admits any Google account. Keep `invite` unless you want that. Source: <https://developers.google.com/identity/openid-connect/openid-connect>

**Microsoft Entra ID.** Issuer shape: `https://login.microsoftonline.com/<tenant>/v2.0`, where the tenant is your directory (tenant) ID or its domain. Use the v2.0 endpoint. Tokens from it carry the tenant ID in `iss` and end in `/v2.0`. The `common`, `organizations` and `consumers` authorities aren't covered here, so use a single-tenant authority. Microsoft's ID token reference says `email` isn't present by default for managed users. Request the `email` scope (the default scope list already includes it) or the `email` optional claim, and Microsoft warns the value is mutable and not guaranteed to be correct. The reference lists no `email_verified` claim among the default claims, so the server will see every address as unverified: `--admin-emails` won't match and invites bound to an email can't be redeemed by address. Promote your first admin another way, as described under [Registration and admins](#registration-and-admins). Also, `sub` is pairwise per application, so registering a new app for the same people gives them new subjects and therefore new users. Sources: <https://learn.microsoft.com/en-us/entra/identity-platform/v2-protocols-oidc> and <https://learn.microsoft.com/en-us/entra/identity-platform/id-token-claims-reference>

**Authentik.** By default every provider has its own issuer: `https://authentik.company/application/o/<application slug>/`, with the trailing slash. An optional "same identifier for all providers" mode uses `https://authentik.company/` instead. Either way the discovery document lives under `/application/o/<application slug>/.well-known/openid-configuration`. Copy the issuer from the provider's page rather than composing it. Since authentik 2025.10 the default `email` scope mapping returns `email_verified` as false, so `--admin-emails` and address-matched invites fail until you replace the mapping with one that reports real verification. Sources: <https://docs.goauthentik.io/add-secure-apps/providers/oauth2/> and <https://docs.goauthentik.io/add-secure-apps/providers/oauth2/verify-email-address/>

**Keycloak.** Issuer shape: `https://<host>/realms/<realm>`, and the discovery document is at `/realms/<realm>/.well-known/openid-configuration`. Keycloak builds the issuer from its own `hostname` setting, not from the request. Behind a proxy, a `hostname` that differs from the public address (or that includes a path such as `/auth`) puts a different issuer into the discovery document than the one you typed here, and sign-in then fails at discovery. Keycloak has a debug page at `/realms/master/hostname-debug` for checking this. Source: <https://www.keycloak.org/server/hostname>

**Pocket ID.** The issuer is Pocket ID's `APP_URL`, a plain address such as `https://id.example.com` with no path, and discovery is at `/.well-known/openid-configuration`. That address must work from inside the omo-webchat container too, not only in your browser. The `email` scope puts `email` and `email_verified` into the ID token, but Pocket ID's "emails verified" setting (`EMAILS_VERIFIED`) defaults to false. Open the client's OIDC Data Preview and confirm `email_verified` is true before you depend on `--admin-emails`. Sources: <https://pocket-id.org/docs/setup/connect-an-app>, <https://pocket-id.org/docs/guides/scopes-and-claims> and <https://pocket-id.org/docs/configuration/environment-variables>

**Authelia.** The issuer is Authelia's root URL, for example `https://auth.example.com`, with discovery at `/.well-known/openid-configuration`. By default Authelia keeps the ID token minimal and delivers the `email` scope's claims (`email`, `email_verified`) at the userinfo endpoint. This server reads only the ID token, so by default it sees no email at all: no admin match, no email-bound invites, and a display name that falls back to the subject. Fix it with a claims policy that adds `email`, `email_verified`, `name` and `preferred_username` to the ID token, then assign the policy to the client with `claims_policy`. Source: <https://www.authelia.com/integration/openid-connect/openid-connect-1.0-claims/> and, for the issuer, <https://www.authelia.com/integration/openid-connect/introduction/>

## Registration and admins

`--registration` decides who may create an account on first sign-in:

- `invite` (the default). A new person is admitted only if they match an unexpired, pending invite, or their verified email is listed in `--admin-emails`. An invite works two ways. Following its link starts sign-in with the invite token attached, and if the invite names an email, the provider must report that same address as verified. Or, with no link, a verified email that matches a pending invite's email is enough.
- `open`. Any successful sign-in creates a user.

People who already have an account can always sign in unless an admin disabled them.

`--admin-emails` takes a comma separated list. Entries are lowercased and trimmed, and each must look like an address. At sign-in, a person becomes an admin when their ID token has `email_verified` true and an `email` equal to one entry. Matching admins are also admitted regardless of the registration policy. Promotion sticks: removing an address from the flag later doesn't demote anyone.

Admins can promote and demote others with `PATCH /api/admin/users/<id>` and an `admin` field, and can disable users. If your provider never reports a verified email, sign in as the break-glass local admin from inside the container, let the first person sign in, and promote them.

Disabling a user ends their sign-in and stops their processes. The suite checks that a detached child process is gone after an admin disables its owner.

## Roles

Projects have three roles: owner, editor and follower. An admin is the implicit owner of every project. A team can be granted a project too, but a team grant never gives more than editor.

| What | Follower | Editor | Owner | Admin |
|---|---|---|---|---|
| See the project, its members, chats and sessions | yes | yes | yes | yes |
| Read chat history, tasks, goal and media, and watch a chat live | yes | yes | yes | yes |
| Read project files | only if the owner turned on follower file reading | yes | yes | yes |
| Send a prompt, create or rename chats, upload, write files, make folders | no | yes | yes | yes |
| Delete a chat | no | only chats they created | any chat | any chat |
| Take over a chat's engine | no | no | yes | yes |
| Rename or delete the project, manage members, invites, team grants and settings, transfer ownership | no | no | yes | yes |
| Manage users, shared provider credentials, system update and engine restart | no | no | no | yes |

Any signed-in user can create projects and teams, leave a project they belong to, and manage their own personal skills. Skills have three scopes. Everyone can read global skills and only admins can change them. A team's skills can be read by its members and changed by the team's owner and managers. The suite checks that a global skill reaches everyone, a team skill reaches only that team, and a personal skill reaches only its owner.

Removing someone from a project detaches their open sockets right away. The suite checks that a follower's live connection gets an `access_revoked` error when the owner removes them.

## Tools, SSH keys and Git access

Every engine runs as its user's OS account with `HOME` set to that user's home on the `/home/omo` volume, so anything a user signs in to or installs survives restarts and stays out of other accounts.

- **Tools in every image.** `git`, `openssh-client`, the GitHub CLI (`gh`), the GitLab CLI (`glab`), the Gitea CLI (`tea`), `curl`, `jq`, `ripgrep`, `unzip` and `make`. Each person signs these CLIs in from a chat (`gh auth login`, `glab auth login`, `tea login add`, and `gcloud auth login --no-browser` or `aws configure sso` when `EXTRA_TOOLS` added them), and the tokens land in that person's home.
- **Self-installed tools.** `~/.local/bin` comes first on every engine's `PATH`, so a user, or their agent, can install another CLI there without rebuilding the image. The **Tools** section under **Mine** in **Skills & plugins** lists that directory, uploads a program, or has the server download one from an `https://` URL (no credentials in the URL, https-only redirects, 256 MB cap, 5-minute timeout), and removes one. The file is installed as is, with mode `0755` and owned by the user, replacing a file of the same name. Archives are not unpacked. No engine restart is needed.
- **SSH keys.** The user menu's **SSH keys** dialog generates an ed25519 key or imports an existing ed25519, ECDSA or RSA (2048 bits or more) private key. Keys are written to `~/.ssh` (private key `0600`, public key `0644`) and the dialog shows only the public key, ready to paste into GitHub, GitLab or a Git server. An imported key protected by a passphrase is decrypted once and stored without it, because engines sign without a terminal. The dialog keeps a managed block at the end of `~/.ssh/config` that lists every key and sets `StrictHostKeyChecking accept-new`; anything a user writes above that block wins. The image pins the published host keys for github.com, gitlab.com and bitbucket.org in `/etc/ssh/ssh_known_hosts`, so those are checked from the first connection.
- **Skills and packages from Git.** A personal install accepts `https://`, `ssh://` and `git@host:path` URLs; an SSH URL clones as the user with their own keys, non-interactively. Team and global installs clone as the server, which has no user keys, so they stay HTTPS-only.
- **Projects from Git.** The new-project wizard's **Clone from Git** option takes the same URL forms and clones the full history into the new project folder as the person who creates it, with their own keys and `~/.ssh/config`. The folder must be new or empty. The project stays in provisioning until the clone finishes (15 minutes at most), then the project's group ACL is applied to the cloned files. If the clone fails, the project shows git's error, and **Retry** clones again while the folder is still empty. Hooks and submodules are not run, and only HTTPS and SSH are allowed, as for skills.

## Threat model

Read this before you invite people you don't fully trust.

- **Per-user OS accounts are the isolation boundary.** Each user gets an account named `omo-u-` plus a hash, a UID from `--uid-range`, and a home under `--homes-dir`. Their engine runs under that account, and project folders are shared through ACLs. The suite checks that one user can't read another's project files or list `/projects`, and that revoking a grant takes effect for an engine that is already running. This is not a sandbox. Everyone shares one container, one kernel, one network namespace, and the same CPU, memory and disk.
- **Sending into another user's chat runs as that chat's engine owner.** A chat's engine belongs to whoever created it or took it over. An editor who prompts in someone else's chat makes that owner's account run the tools, with that account's files. The suite shows an editor's prompt running as the owner's OS account. Treat editor access as permission to run code as the chat owner.
- **Followers see transcripts, and transcripts can contain secrets.** Followers stream a chat live and can read its history. Anything someone pastes into a chat, or a tool prints, is visible to every member of the project, whatever their role.
- **Shared provider keys are usable but not readable.** An admin stores a key once. Engines don't get it in their environment or settings; their requests go through a loopback proxy in the server that adds the real key. The suite checks that the key is absent from the admin API's responses, from each user's engine settings and from the engine's environment, and that requests still reach the provider with it. A user can still spend the key by chatting, and the server sets no per-user spending limit.
- **SSH keys and CLI tokens are as safe as the account that holds them.** Private keys sit unencrypted in the user's `~/.ssh`, and CLI tokens in their home. Anything running as that account can read them, and that includes an editor's prompt in a chat that user owns (see the point above about sending into another user's chat). Give each key only the access it needs, such as a deploy key or a fine-grained token.
- **Personal subscription logins stay in the user's own account.** Under Providers, each person can sign in to OAuth providers such as Anthropic Subscription or ChatGPT Subscription. The engine stores the result in that person's `~/.omo/agent/auth.json`, never in shared state. Several of these providers send the browser back to a `localhost` callback on the server, and a remote browser can't reach it. After signing in, the person copies the address of the page that fails to load and pastes it into the sign-in question; the engine accepts the pasted redirect in place of the callback. The container suite doesn't cover this flow; the Go and frontend tests for the provider login routes do.
- **The password admin is web-only, loopback-only and can't run agents.** In multi-user mode the password form only works for requests whose remote address is loopback. A request through the published port, even from the Docker host, gets 404, and the suite checks it. `--oidc-only` removes the form entirely. This local admin has no OS account and no engine, so it can manage users and settings but can't start an agent, and its chats have to be taken over by a real user first.
- **sso-dev is loopback-only, shares one engine and OS account between everyone, and is for development and QA.**
- **The login ban keys on one IP.** Ten wrong passwords within an hour from one remote address ban that address for an hour, and `X-Forwarded-For` is ignored. Behind a proxy every client shares the proxy's address, so in password and sso-dev modes one person's failures can lock everyone out. In multi-user mode remote password attempts are refused before they count, so the ban mostly concerns requests from inside the container.

## Memory budget

Plan for roughly 150 MB per running engine plus 5 to 8 MB per open session. These are estimates, so measure on your own workload. At the default `--max-engines` of 20 that's about 3 GB for engines alone, before sessions. Idle engines stop after `--engine-idle` (30 minutes by default) and start again when their owner comes back, so the average is usually lower than the cap. When the cap is reached, the server stops an idle engine to make room. If every engine is busy, the new start fails with a capacity error until one frees up.

## No disk quotas

The server sets no per-user or per-project disk limits. One person can fill their home or `/projects` for everyone. If you need limits, enforce them in the filesystem or volume layer and watch usage.

## Container privileges

The container needs Docker's default capabilities. The supervisor runs as root to create users and groups, set ACLs and start each engine under its user's UID. Don't set `cap_drop: [ALL]`, which breaks account management. `no-new-privileges:true` is fine, and the example sets it.

The server process itself drops to the `webchat` user. It talks to the supervisor over a Unix socket owned by root and the server's group, and the supervisor checks the connecting process's UID before it reads anything. The example also mounts `/tmp`, `/var/tmp`, `/run/lock` and `/dev/shm` as `noexec` tmpfs.

## Import a single-user install

You can bring an existing single-user install into a fresh multi-user server. Mount the old agent directory read-only at `/legacy-agent` and set `TH_LEGACY_AGENT_DIR=/legacy-agent`. The example compose file has the mount ready to uncomment. Then mount the old state directory (the one with `state-v2.json`) read-only, for example at `/legacy-state`, and add the flags:

```yaml
    command:
      - --legacy-state-dir
      - /legacy-state
      - --legacy-path-map
      - /Users/you/work=/projects
      - --legacy-path-map
      - /Users/you/.omo/agent=/legacy-agent
```

Each `--legacy-path-map` rewrites a host path prefix to where that data lives in the container. Map your project folders and the old agent directory, since saved chats point at session files by their old host paths. The mapped project folders must already exist in `/projects`. Projects that can't be mapped are skipped and listed in the import report, which admins can read at `/api/admin/legacy-import`.

The import runs once, on a first start with an empty state directory. It doesn't run if the server already has state of its own.

Imported projects keep their chats, but those chats have no engine owner yet. An admin opens each chat and takes it over, which gives the chat to their own account. After that the old history loads and new turns run as the admin. The suite imports a copied install this way and runs a new turn after takeover.

## Back up the volumes

Back up all three volumes together: `/var/lib/omo-webchat`, `/home/omo` and `/projects`. Stop the container first so the copies agree with each other. Files on the home and project volumes are owned by numeric UIDs, and the account-to-UID table lives in the state volume, so restoring one volume from a different moment than the others leaves ownership that doesn't match. At startup the server recreates each saved account with its saved UID.

The state volume holds the identity store and the shared provider credentials, so protect its backups like secrets.
