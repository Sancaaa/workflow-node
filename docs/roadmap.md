# workflow-node (was `factory-node`) — Roadmap

> **Rename in progress (OD-50):** until milestone **FN-R** is done, the folder (`otherDashboard/factory-node/`), Go module, binary, systemd unit, `/var/lib/factory-node` path and `factory.sanca.site` domain keep the old names. `FN0`–`FN15` keep the `FN` prefix.

**Status: FN0 to FN6 are done (checked by the owner, 2026-12-04). FN7, FN8 and FN9 are written but not yet checked by the owner. FN8b is dropped (OD-50). Under the revised plan (OD-56 to OD-61, amending OD-50): spikes S0–S1, then FN9b, FN-R, FN10, FN11, FN12, FN13, FN14, FN15.**

Original plan: **OD-25** in `otherDashboard/decisions.md` (and headnode's D-83); initial hosting/dependency/token choices: **OD-28**; shared pipeline repo: **OD-29**; canvas/vault/rename baseline: **OD-50**; production-readiness revisions: **OD-56** (GitHub App, webhooks, SSE, `infra-node` event feed), **OD-57** (Scoped RBAC, Global Freeze, local auth), **OD-58** (OpenBao KV v2 bridge), **OD-59** (IR + 3-domain Canvas + PR-only escalation + guardrails), **OD-60** (full Svelte 5 SPA), and **OD-61** (Daily DevOps QoL & Config-as-Code).

Each milestone is a **vertical slice**: it ends with a demo that runs end to end. Work through them in order, and don't start the next one until the owner has checked every done criterion of the current one.

| Stage | Milestones |
|---|---|
| — (foundation) | FN0, FN1 |
| 1. Run (test and deploy) | FN2, FN3 |
| 2. Releases | FN4 |
| 3. Security summary | FN5, FN6 (optional) |
| After the MVP: control plane over the shared pipeline (OD-29) | FN7, FN8 (trail removed in FN9b), ~~FN8b (dropped)~~, FN9 |
| Prep & rename (OD-50) | S0–S1 (spikes), FN9b, FN-R |
| Core platform upgrade (OD-56, OD-57, OD-60) | FN10 (GitHub App, Webhooks, SSE), FN11 (Scoped RBAC, Freeze, Full Svelte 5 SPA) |
| External secret bridge (OD-58) | FN12 (OpenBao KV v2 one-way sync) |
| 3-Domain Canvas & PR Guardrails (OD-59) | FN13 (IR, Compiler, Canvas, PR escalation), FN14 (Templates, bulk PRs, PR Check Run validator) |
| Daily DevOps QoL & GitOps (OD-61) | FN15 (Failure Inbox, run controls, Env Matrix, Quick Rollback, Config-as-Code) |

## The idea

`workflow-node` (was `factory-node`, OD-50) manages **apps** — each app is one GitHub repository — across four jobs in one control panel:

- **Run and watch workflows in real time:** one card per app with live status via **GitHub Webhooks + SSE** (FN10), pinned **buttons** (`Test`, `Deploy staging`, `Deploy production`, `Release`) protected by **Scoped RBAC** and **Global Deployment Freeze** (FN11), latest release (FN4), security counts (FN5), failure annotations (FN7), environment versions & drift matrix (FN8/FN15), and `Sancaaa/pipelines` compliance + security gate (FN9).
- **Design and escalate workflows safely (OD-59, FN13–FN14):** separates **Workflow Designer** (Svelte Flow canvas editing typed IR JSON), **Workflow Compiler** (deterministic Go compiler enforcing `permissions: {}`, 40-char SHA pinning, `actionlint`, unified diffs via `go-udiff`, and `ir_hash` drift headers), and **GitHub Integration** (**Pull Request only** escalation, never direct push to default branch, backed by Repo Readiness checks and GitHub App Check Runs).
- **One-way OpenBao secret bridge (OD-58, FN12):** `workflow-node` holds no secret values at rest; it bridges **OpenBao (KV v2)** to GitHub Actions/Dependabot Secrets (sealed via `nacl/box`) and Variables with drift detection and protected-name guards.
- **Daily DevOps triage & GitOps (OD-61, FN15):** Unified Failure Inbox with on-demand failed-step log tail and bulk re-run, Cancel/Re-run controls, cross-repo Environment Matrix with Quick Rollback, `Cmd+K` command palette, and declarative `workflow-node.yaml` config export/import.

GitHub stays the engine and store for code, runs, logs, and releases. Notifications stay outside `workflow-node` (handled by **`infra-node`'s separate bot** consuming `workflow-node`'s event feed and `/metrics`, OD-56).

```
Overview
┌───────────────────────────────┐ ┌───────────────────────────────┐
│ shop-api            owner/shop│ │ kasir-android     owner/kasir │
│ ● main  Test       ✓  4m ago  │ │ ● main  Build      ✗ 1h ago   │
│ ● main  Deploy stg ✓  2h ago  │ │                               │
│ [Test] [Deploy stg] [Deploy ⚠]│ │ [Build] [Release…]            │
│ release v1.4.0 · 3 days ago   │ │ v2.1.0 · kasir-2.1.0.apk ⤓    │
│ security  C0 H2 M5 · 1d old   │ │ security  C0 H0 M1 · 9d old ⚠ │
└───────────────────────────────┘ └───────────────────────────────┘
```

For learning, nothing is hidden: every button's confirm dialog shows the API call it makes (`POST /repos/owner/shop/actions/workflows/deploy.yml/dispatches` with its JSON body), and every run links to its page on GitHub.

## Where it runs

Hosted the way headnode, `infra-node` and `orchestra-node` are:

| Setting | Value |
|---|---|
| Machine | the same **VPS** as headnode and `infra-node` (Debian or Ubuntu, systemd) |
| Address | **`https://workflow.sanca.site`** (`workflow.example.com` in docs); `factory.sanca.site` redirects `301` for 30 days after FN-R |
| Listens on | **`127.0.0.1:8100`** only (headnode 8080, `orchestra-node` 8085, drill trainer 8090, `infra-node` 8095) |
| Door | the VPS's one **Caddy**, one block in its Caddyfile with HSTS (also proxies `POST /api/webhooks/github` from GitHub) |
| Service | `/etc/systemd/system/workflow-node.service`, running as user **`workflow-node`**, not root |
| Program | `/usr/local/bin/workflow-node`, with the built Svelte 5 SPA embedded |
| Data | `/var/lib/workflow-node`, `0700`: the only thing to back up (OD-27) |
| Firewall | nothing new: 22, 80 and 443 only |

**Installing and updating** uses `start.sh` from a git clone on the VPS (Go only; Node.js is build-time only because `web/static/dist/` is committed):

```sh
sudo sh start.sh                          # build, install and (re)start the service
sudo sh start.sh admin [NAME]             # create the first administrator
sudo sh start.sh caddy workflow.sanca.site # add Caddy block, keep others, reload
sh start.sh status                        # check service status
sh start.sh logs                          # follow journalctl logs
```

All endpoints require a logged-in session except `POST /api/webhooks/github`, which is strictly verified by HMAC-SHA256 (`X-Hub-Signature-256`) before processing (OD-56).

## How it works inside

- **REST API + SSE:** Every state-changing command and initial load uses REST `/api/*` (protected by cookie session, CSRF `Origin`/`Sec-Fetch-Site`, Scoped RBAC, and History). Live status pushes from GitHub Webhooks and freeze changes stream one-way over **SSE** (`GET /api/events`) with `SetWriteDeadline(time.Time{})` and 25-second `: ping` heartbeats.
- **GitHub App + ETag cache:** `internal/github` mints 1-hour installation tokens from `<data>/secrets/github-app-<login>.pem` (`0600`), falling back to fine-grained PAT (`github-<login>.token`) for legacy accounts. All GET calls still use `ETag` (`304 Not Modified`) + in-memory freshness cache. Polling drops to a 60-second reconciliation fallback when SSE is active.
- **OpenBao KV v2 bridge (no stored secrets):** `internal/openbao` reads KV v2 values into memory using AppRole or write-only token (`<data>/secrets/openbao.token`, `0600`), seals with `nacl/box.SealAnonymous`, pushes to GitHub, and discards plaintext immediately.
- **3-Domain Workflow Engine:** `Designer (Svelte Flow) -> IR JSON -> Compiler (Go, actionlint, go-udiff, SHA pinning, permissions: {}) -> GitHub PR + Check Run`.

### What is stored, and what is not

`workflow-node` stores **no secret values** (OpenBao owns them, OD-58) and **no full workflow logs** (failed-step log tails are streamed on-demand in memory with a strict size cap, OD-61).

| Table | Holds |
|---|---|
| `users`, `sessions`, `totp` | local users (`bcrypt`), SHA-256 session hashes, mandatory TOTP (`totp_last_step`) |
| `user_app_roles` | *(FN11, OD-57)* scoped per-app and per-environment roles (`viewer`, `operator`, `maintainer`) |
| `accounts` | GitHub account/org login, `auth_type` (`pat` \| `github_app`), `app_id`, `installation_id`, `webhook_secret_set`, `token_set_at` (credentials live in `secrets/` `0600`) |
| `apps` | name, `owner/repo`, display order |
| `buttons` | app, label, workflow file, ref, inputs (JSON), `role`, `env_scope` (`staging`/`production`), `strong_confirm`, `gated` |
| `dispatches` | button press audit, `request_id`, GitHub answer, correlated `run_id` and URL |
| `history` | immutable audit log of every change, override, freeze toggle, PR escalation, sync, and refusal |
| `settings` | key-value settings including `factory_url`, `vault.allow_protected` (protected-name guard, OD-58), and `freeze.*` (Global Deployment Freeze) |
| `openbao_mappings`, `openbao_sync_targets` | *(FN12, OD-58)* OpenBao KV v2 path/key -> GitHub target repo/env mapping, `last_synced_version`, `pushed_at` (metadata only, zero secret values) |
| `workflow_irs`, `workflow_templates` | *(FN13–FN14, OD-59)* cached IR JSON + `ir_hash` + node layout per app/file, and reusable template definitions |

### Reading GitHub: polling with ETag, only while someone looks

- Every GET goes through one function, `github.Get(url)`. It sends the last `ETag` as `If-None-Match`. A `304` costs nothing against the rate limit and returns the cached body.
- A response younger than **10 s** is served from memory without asking GitHub at all, so ten open tabs cost one request.
- There is **no background poller** in FN2–FN3. The browser refreshes what it shows every 10 s while the tab is visible (`document.visibilityState`), and every 3 s for a run that is `queued` or `in_progress`. Nobody looking means no calls.
- The remaining rate limit (`X-RateLimit-Remaining`) is shown in Settings, and the tool slows down to 60 s refreshes below 10 %. With a GitHub App (FN10), the limit is per installation and the hourly reset is reported instead.

Budget, for the record: 10 apps refreshed every 10 s is 3 600 requests an hour at worst, under the 5 000 of a token, and most of them are `304`s.

### Starting a run and finding it again

GitHub's dispatch call answers `204 No Content`: it does not say which run it started. OD-25's convention closes that gap:

1. The server makes a random `request_id` (16 hex characters) and stores the dispatch.
2. `POST /repos/{owner}/{repo}/actions/workflows/{file}/dispatches` with `{"ref": <button's ref>, "inputs": {…, "request_id": <id>}}`.
3. The workflow puts `${{ inputs.request_id }}` in its `run-name:`, which GitHub returns as the run's **`display_title`**.
4. The `workflow_run` webhook (FN10) correlates it at once; without webhooks for that account, `GET …/workflows/{file}/runs?event=workflow_dispatch&created=>=<press time − 1 min>` is read every 3 s, for up to 2 minutes, and the run whose `display_title` contains the id is kept. Either way the dispatch row gets its `run_id` and URL.
5. Not found after 2 minutes: the dispatch is marked *run not found*, with the hint "does the workflow's `run-name:` use `inputs.request_id`?".

### Safety of a button press

- **Ref and inputs are fixed by the admin** when the button is made. An operator never types a ref.
- An input may instead be **asked at press time**, with a pattern it must match (a release version: `^v?[0-9]+\.[0-9]+\.[0-9]+$`). The server checks the pattern, not the browser.
- Every press has a confirm dialog listing app, workflow, ref and inputs. A button with **strong confirm** asks for the app's name to be typed (production deploys).
- A second press of the same button is refused while its previous dispatch has not found its run yet (a double click). Real overlap between two deploys is prevented by the workflow's own `concurrency:` group (OD-25), not by the tool.
- `gatePress` checks: (1) Scoped RBAC (`canApp`), (2) Global Deployment Freeze for `production`-scoped buttons, (3) Security Gate (FN9) for `gated` buttons, and (4) anti-double-click dispatch lock. Admin break-glass overrides require a 10–500 character reason, recorded in History and emitted to `infra-node`'s event feed.
- GitHub's own refusal (an unknown input, a ref that does not exist, a workflow without `workflow_dispatch`) is shown in plain words, and lands in History.

### The token

- **GitHub App (FN10, preferred):** one installation per owner (`accounts.auth_type = github_app`), 1-hour installation tokens minted on the server from a write-only private key (`<data>/secrets/github-app-<login>.pem`, `0600`). The App must never be granted branch-protection bypass or PR auto-approve.
- **Fine-grained personal access token (fallback, and what FN2–FN9 use today):** limited to the selected repositories.
  - **FN2–FN9 (current):** Actions read/write, Contents read, Metadata read, Secrets read (FN6), Checks read (FN7).
  - **FN10–FN15:** Actions read/write, **Contents read/write**, **Workflows read/write**, **Secrets read/write**, **Variables read/write**, Metadata read, Checks read, **Pull requests read/write** (FN13 PR escalation), plus **Dependabot secrets read/write** if Dependabot targets are used. Without a write permission the matching feature shows a hint and everything else works.
- A fine-grained token belongs to **one** resource owner: a user or an organisation. Today every app is under the owner's personal account (private repositories included: a fine-grained token reaches the private repositories it is given). Organisations are supported from the start because it costs one small table: `accounts` holds one row per owner, each with its own credential, and an app's `owner` picks the account. Adding an organisation later is a row and a credential, not a code change.
  - For an organisation, its settings must **allow fine-grained tokens**, and may require an organisation owner to **approve** each one. Until then, GitHub answers `403`/`404` and Test token says so.
- Write-only in Settings, a `0600` file in `secrets/`, or the App's key and webhook secret files. Never in the database, a log, History or an API answer (tested, as in `infra-node`).
- **Test token / Test App** calls `GET /repos/{owner}/{repo}` for each app of that account and shows which ones it can reach. For a PAT, GitHub sends the token's expiry date in the `GitHub-Authentication-Token-Expiration` header; Settings shows it, and every page shows a banner 14 days before. An App's installation token does not expire while the App stays installed.

### What it costs on GitHub

The tool itself costs nothing on GitHub: its API calls are free, and `304`s do not even count against the rate limit. What costs is the **work the workflows do in private repositories**, which GitHub's free plan limits per account (at the time of writing about **2 000 Actions minutes a month** and **500 MB** of artifact and package storage; check *Settings → Billing* for the current numbers). Public repositories do not use them up.

- The nightly rescan (FN5) is the one recurring cost: about 2 to 3 minutes per app per night, so roughly 450 minutes a month for 5 apps.
- Summary artifacts are a few kilobytes. The example jobs set `retention-days: 14` so old ones are not kept.
- Self-hosted runners (watched by headnode, D-83) use no minutes, if the limit is ever reached.
- An organisation on the free plan has its own minutes and storage, separate from the personal account's.

## Roles (OD-28, extended by OD-57)

Local auth + TOTP only (no SSO yet, OD-57). Global `admin` retains full access across all apps. Non-admin users are authorized via `canApp(user, appID, envScope, action)`:

| Role | Scope & Permissions |
|---|---|
| **viewer** | Read-only access to assigned apps, runs, releases (download APK), security counts, compliance, and History. |
| **operator** | Viewer permissions + press buttons, cancel/re-run failed jobs, and view Canvas (read-only) within their assigned `app_id` and `env_scope` (`staging` or `all`). Cannot press `production` buttons unless granted `production` scope. |
| **maintainer** | Operator permissions on assigned apps + edit Workflow Canvas (IR) and open PRs (subject to guardrails), without global user/system admin privileges. |
| **admin (global)** | Full access across all apps: manage users/scopes, GitHub Apps/tokens, OpenBao mappings, Global Deployment Freeze, break-glass overrides, protected secret names, and Config-as-Code import/export. |

One `can(user, action)` function on the server decides the global role; `canApp` narrows it per app and environment. The browser only hides buttons.

## Code layout

```text
workflow-node/ (was factory-node/ until FN-R)
  cmd/workflow-node/   main.go (serve), service.go, user.go, password*.go
  internal/store/      SQLite migrations (v1..v18), users, sessions, totp, rbac, accounts,
                       apps, buttons, dispatches, history, settings, openbao_mappings, workflows
  internal/github/     client.go (GitHub App JWT/installation token + PAT fallback, ETag cache),
                       webhooks.go, checks.go (Check Runs), runs.go (cancel/rerun/compare),
                       logs.go (bounded failed-step tail), dispatch.go, releases.go,
                       artifacts.go, summary.go, secrets.go (nacl/box), failures.go, pr.go
  internal/openbao/    client.go (thin net/http KV v2 + AppRole/token auth, zero SDK bloat)
  internal/workflow/   ir.go (IR schema + hash), compiler/ (IR -> deterministic YAML + go-udiff),
                       linter.go (actionlint + security rules + SHA pin check),
                       guardrails.go (branch protection + CODEOWNERS readiness), templates.go
  internal/web/        server.go, security.go, auth.go, permissions.go, sse.go, webhooks.go,
                       metrics.go, feed.go (for infra-node), apps.go, buttons.go, runs.go,
                       inbox.go, matrix.go, releases.go, security_summary.go, secrets.go,
                       openbao.go, compliance.go, gate.go, freeze.go, workflows.go,
                       config_io.go, users.go, history.go
  web/frontend/        Svelte 5 + TypeScript + Vite + Svelte Flow + Lucide SPA source (full UI, FN11+)
  web/static/dist/     Committed Vite production bundle embedded via web/embed.go
  docs/                roadmap.md, deploy.md, conventions.md
```

- **One package per thing that talks to the outside**: `store` (the database), `github` (the API), `openbao` (the secret store), `web` (the browser). No interfaces: tests of `internal/github` point the client's base URL at an `httptest.Server` that plays GitHub.
- **Go side copied, not shared**, from `infra-node`: `security.go`, login, sessions, TOTP, `can()`, `service install`, the History page, kept in step by `otherDashboard/kit/` (`kitcheck`, OD-36). The web pages step out of the kit's vanilla regions at FN11 (OD-60). The tools share no Go module, so each one can change without breaking the other (OD-23's reasoning).
- **IR, not arbitrary YAML, is what the canvas edits (OD-59).** The compiled `.github/workflows/*.yml` in the repository is the result; the IR JSON is committed beside it in `.workflow-node/`, and every compiled file carries its `ir_hash`. Legacy files that the canvas did not make stay readable, parsed with `actionlint`, and are escalated as PRs.

## Rules for every agent (on top of `plans/README.md` and `plans/07-workflow-node.md`)

- Work only in `otherDashboard/factory-node/` (`workflow-node/` at FN-R), and only on the active milestone. (Exception: FN-R/FN11 updates `otherDashboard/kit/kit.json` and `otherDashboard/logo/`.) Decisions go to `otherDashboard/decisions.md` (`OD-xx`). Never edit `headnode`, `infra-node`, `orchestra-node`, or shared `kit/` files.
- Read headnode's `CLAUDE.md`, `docs/principles.md` and `docs/design.md` as the style guide only.
- Do not run `go`, `git`, `npm`, `node`, or terminal commands. End each milestone with exact PowerShell/shell verification commands for the owner (`go vet ./...`, `go test -race ./...`, `npx svelte-check`, `npm run check:dist`, `kitcheck`) and the expected output.
- Every `/api/*` route except login and `POST /api/webhooks/github` (HMAC-verified, OD-56) checks session and Scoped RBAC. Every state-changing request checks `Origin` and `Sec-Fetch-Site`.
- No local commands at all: never execute local `gh`, `git`, or shell binaries from the Go server. All GitHub and OpenBao calls use `net/http`. Structured logging with Go stdlib `log/slog`.
- Tokens, GitHub App private keys, webhook secrets, OpenBao credentials, and OpenBao secret values are **never** written to SQLite, logs, History, errors, or API responses. Tests check this.
- **PR only, never a direct push to the default branch** from the canvas (OD-59). The compiler always emits least-privilege `permissions: {}` and 40-character SHA pins.
- Everything from GitHub is **data**: names, titles, release notes, workflow YAML fields and summaries are shown as text. In the Svelte app: no `{@html}`, no `eval`/`new Function`, and the CSP stays `default-src 'self'`.

## Dependencies

**Go (pure Go, no CGO):**
1. `golang.org/x/crypto` (`bcrypt`, `nacl/box` sealing)
2. `modernc.org/sqlite` (pure-Go SQLite)
3. `github.com/rhysd/actionlint` (workflow AST parsing and linting, FN13)
4. `go.yaml.in/yaml/v4` (deterministic YAML encoding/validation, FN13; fallback `goccy/go-yaml` if S1 requires)
5. `github.com/aymanbagabas/go-udiff` (unified diff generation for PR previews and manual-drift inspection, FN13)

GitHub and OpenBao are plain HTTPS and JSON: `net/http` and `encoding/json`. GitHub App JWTs: stdlib `crypto/rsa`. Zip files of artifacts (FN5): `archive/zip`. No `go-github`, `hashicorp/vault/api` / `openbao/api`, `prometheus/client_golang`, or `golang-jwt/jwt`.

**Frontend build-time only (`web/frontend/`, committed to `web/static/dist/`; VPS installs need Go only):**
6. `svelte` (5), `vite`, `@sveltejs/vite-plugin-svelte`, `typescript`, `svelte-check` (compile-time API/IR/SSE type safety)
7. `@xyflow/svelte`, `@dagrejs/dagre` (Workflow Canvas graph & layered layout)
8. `lucide-svelte` (tree-shaken SVG icons, pinned lockfile, `npm ci`)

---

## FN0 — Foundation
- [x] `go.mod` (`module factory-node`, Go 1.27.4 as `infra-node`)
- [x] `factory-node serve -data /var/lib/factory-node -listen 127.0.0.1:8100`. The data folder is created `0700`; an existing one with looser permissions gets a warning. A non-loopback `-listen` gets a warning, as in `infra-node`
- [x] The database at `<data>/factory-node.db`, with numbered migrations counted in `user_version` (as `infra-node`). The list is empty in FN0: each table arrives with the milestone that first uses it
- [x] `factory-node service install|uninstall`: a systemd unit running as user `factory-node`, not root
- [x] `start.sh` with `install`, `caddy DOMAIN`, `status` and `logs`, copied from `infra-node`'s and changed to this tool's names and port. `caddy` appends to an existing Caddyfile (after a backup) instead of replacing it, as `orchestra-node`'s does. (`admin` comes in FN1, with users.)
- [x] `go.mod` requires only what FN0 imports (`modernc.org/sqlite`); `golang.org/x/crypto` is added in FN1 with bcrypt. No `tools.go` placeholder
- [x] `deploy/Caddyfile` with the `factory.example.com` block
- [x] An empty page in headnode's style: sidebar, logo, "No apps yet"
- [x] `docs/deploy.md`: the DNS record, `start.sh`, adding the block to the Caddy that already serves headnode and `infra-node`, upgrade, a checklist

**Done when:** on the VPS, `sudo sh start.sh` starts the service, `sudo sh start.sh caddy factory.example.com` leaves headnode's and `infra-node`'s blocks working, `https://factory.example.com` shows the empty page, `ss -ltn` shows `127.0.0.1:8100` only, `/var/lib/factory-node` is `drwx------ factory-node factory-node`, and `go test ./...` passes.

## FN1 — Login, users, roles, TOTP, History
- [x] `factory-node user create --admin <name>`, the password asked on the terminal, and `sudo sh start.sh admin [NAME]` around it
- [x] Login, logout, cookie session (`HttpOnly`, `Secure`, `SameSite=Strict`), bcrypt, a login rate limit
- [x] Mandatory TOTP exactly as OD-22 (the same flow as headnode's D-71): set up at the first login with the Base32 key and `otpauth://` link, replay blocked, reset by an admin, by the user (password + code) and from the CLI (`factory-node user totp-reset`). Copied from `infra-node`'s `internal/store/totp.go`, issuer `factory-node`
- [x] **Users** (admin), **Profile** (own password, sessions, sign out elsewhere), **History**, with the guards of `infra-node`'s IM1 (nobody disables or demotes themselves, the last admin stays)

**Done when:** without login every `/api/*` answers 401; a viewer gets 403 on every change; disabling a user logs them out at once; the last admin cannot lose the role; each of these is in History.

## FN2 — GitHub accounts and apps (read only)
- [x] **Settings → GitHub accounts** (admin): add an account by its login, set its token (write-only), **Test token** (reachable repositories, expiry date, rate limit left)
- [x] The expiry banner 14 days before
- [x] **Apps** (admin): add an app as `owner/repo` (checked against GitHub when added), name, order, remove
- [x] **Overview**: one card per app with the latest run of each workflow on the default branch (status, conclusion, branch, age, link)
- [x] **App page**: the last 20 runs of the repository, filterable by workflow and branch, each linking to GitHub
- [x] `internal/github`: one `Get` with the ETag cache and the 10 s freshness; the browser's 10 s refresh only while the tab is visible

**Done when:**
- With two apps, the Overview shows their latest runs, and a run started on GitHub by hand appears within 10 s.
- Leaving the page open for a minute with nothing changing makes almost only `304`s (shown in Settings as requests made / `304`s).
- A wrong token says which repositories it cannot reach.
- The token never appears in an API answer, a log or History (tested).

## FN3 — Buttons and Run
- [x] **Buttons** on an app (admin): label, workflow (picked from `GET /repos/{o}/{r}/actions/workflows`), ref, inputs (fixed values, or *asked* with a pattern), who may press it, strong confirm. On save, the warning when the workflow text lacks `workflow_dispatch` or `request_id`
- [x] **Run**: the confirm dialog (with the API call it makes), the dispatch, and finding the run by `request_id` as described above
- [x] The card shows the pressed button's run live (3 s refresh while it runs), then its result
- [x] History: who pressed what, with which inputs, and the run it started (or *run not found*)
- [x] `docs/conventions.md` for the app repositories, with a complete example `deploy.yml`:
  - `workflow_dispatch` with a `request_id` input, used in `run-name:`
  - a `concurrency:` group per environment
  - the image labels `org.opencontainers.image.revision` and `version` (for headnode's Deployments, D-83)

**Done when:**
- "Deploy staging" pressed by an operator starts the run, the card shows it running and then ✓, and History links that press to that run.
- An operator cannot press "Deploy production" (403, in History).
- Pressing twice quickly starts one run.
- A workflow whose `run-name:` lacks the id ends as *run not found* with the hint.

## FN4 — Releases
- [x] The app page lists releases (`GET /repos/{o}/{r}/releases`): version, date, notes as plain text, files with size and SHA-256 digest when GitHub gives one
- [x] A **Release** button: not a new kind of button, only an FN3 button with an asked input `version` (pattern above), usually marked `admin`. The button editor offers a "Release" preset that fills that input. It dispatches the release workflow, which builds, signs and attaches the APK in Actions (the keystore stays in GitHub Secrets, OD-25)
- [x] **Download** for a logged-in viewer and up: the server asks GitHub for the file (`Accept: application/octet-stream`), and **redirects the browser to the short-lived address GitHub answers with** (OD-28), so the file comes straight from GitHub and never crosses the VPS. The token never leaves the server. Every download is in History
- [x] `docs/conventions.md` gains an example `release.yml` (build, sign with the keystore from secrets, `gh release create` with the APK)

**Done when:** Release v1.0.1 from the tool produces a GitHub Release with a signed APK, the card shows it, and a viewer without a GitHub account downloads and installs it.

## FN5 — Security summary
- [x] The **summary format**, written in `docs/conventions.md`. Each scan job uploads one workflow artifact named `security-summary-<tool>` holding `summary.json`:
  ```json
  {
    "schema": 1,
    "tool": "trivy-image",
    "target": "ghcr.io/owner/shop:v1.4.0",
    "commit": "3f9c2ab…",
    "scanned_at": "2026-12-05T02:00:00Z",
    "counts": { "critical": 0, "high": 2, "medium": 5, "low": 9 },
    "ignored": 3,
    "ignored_expiring_7d": 1
  }
  ```
  `tool` is one of `gitleaks`, `trivy-fs`, `trivy-image`, `android-lint`. Counting and the ignore lines are done in CI, so the tool only reads numbers.
- [x] Reading: `GET /repos/{o}/{r}/actions/artifacts?name=security-summary-<tool>&per_page=1`, the zip downloaded (at most 1 MB) and opened with `archive/zip`, the JSON read with `DisallowUnknownFields` and checked (known tool, counts ≥ 0). Parsed summaries are cached in memory by artifact id, since an artifact never changes
- [x] **Security** page: one table, app × tool, with critical / high / medium, *ignored (expiring)*, and the age of the summary. Older than 8 days is marked stale: the scheduled rescan did not run
- [x] `docs/conventions.md` gains the scan jobs (`gitleaks`, `trivy fs`, `trivy image`, Android lint) with the step that writes `summary.json`, the nightly `schedule:` rescan of the latest released image, and the ignore-file format (a reason and an expiry date on each line)

**Done when:** after one nightly rescan, the table shows every app's counts; adding a known-vulnerable package to a test branch raises its count on the next scan; a summary 9 days old is shown as stale; a malformed or oversized artifact is refused with a message, not a crash.

## FN6 — Secret inventory (optional)
- [x] With *Secrets: read* added to a token, `GET /repos/{o}/{r}/actions/secrets` per app: name and `updated_at` only (GitHub never returns values)
- [x] One table, with secrets not rotated for more than 180 days marked

**Done when:** the table lists every app's secret names with their age, and nothing in the tool can read or set a value.

---

## FN7 to FN9: what GitHub does not show (OD-29)

factory-node does not redraw what GitHub already shows well, such as a run's job graph or its logs. It shows what only a view **across workflows and repositories** can answer. The pipeline itself lives in the public `Sancaaa/pipelines` repository (plan `plans/05-pipelines-repo.md`), and these milestones read what it produces. FN8 and FN9 wait until Tomo uses `pipelines` (its P0 to P2).

## FN7: Why it failed, on the card
- [x] A failed run on a card, the App page or the pressed button's dispatch shows its **jobs as chips** (`test ✓ · build ✗ · deploy –`), from `GET /repos/{o}/{r}/actions/runs/{id}/jobs`. Each chip links to that job on GitHub.
- [x] The failed job's **first error**: GitHub's check-run annotations for that job (`GET /repos/{o}/{r}/check-runs/{job_id}/annotations`), filtered to level `failure`. The tool shows only the first message, cut to 300 characters, as text, plus "+N more" with a link to GitHub. Logs are never fetched (FN15's on-demand failed-step tail is bounded and memory-only; full archiving is "Not here, ever").
- [x] Both are asked **only for failed runs** and only when shown, through the ETag cache. A finished run never changes, so its jobs and annotations are kept in memory by run id, as FN5 keeps summaries.

**Done when:**
- A workflow made to fail in its `build` step shows `test ✓ · build ✗` and the error line on the card, without opening GitHub.
- A successful run makes no extra request.
- A failed run left open on the page for a minute makes no new requests after the first.

## FN8: Where each version is, and the trail of a commit
- [x] **What's running where**, on the App page and as one line on the card:
  - the latest release (Android);
  - for each environment, the version and commit of the last **successful** deploy run;
  - a version behind the newest release is marked "N behind".

  The environment is taken from the deploy run's `run-name:`, which `pipelines` fixes as `deploy <environment> <version> <request_id>`. This convention is written in `docs/conventions.md`, since the tool depends on it, as it does on `request_id`.
- [x] **Commit trail** on the App page *(removed in FN9b per OD-50 — commit history is not shown)*: the last 10 commits of the default branch that have runs. Each row shows the runs of that commit across all workflows, grouped by `head_sha`, in pipeline order:

  `3f9c2ab  security ✓ → container ✓ → release ✓ → deploy staging ✓ → deploy production ⏳`

  A missing or failed link is visible at once. Rows come from the run list the App page already reads (FN2), widened to 100 runs, so there are no new kinds of calls.

**Done when:**
- After Tomo's server is deployed to staging but not production, the App page shows staging on the new version and production "1 behind".
- The commit's row shows every workflow it went through.
- A deploy whose `run-name:` lacks the convention is listed as "unknown environment" instead of being guessed.

## ~~FN8b: The commit graph (branches, PRs, merges)~~ — Dropped (OD-50)
> **Dropped by OD-50 (2026-12-11):** commit history and commit graphs are not shown in `workflow-node`. Kept struck through below for reference only; do not implement.

FN8's commit trail, drawn as a graph instead of a list. The value is the layer GitHub's own network graph does not have: each commit's pipeline status, where each environment stands, and which PR is held up by which check.

```
main ──●────────●──────────────●─────────●   ← 3f9c2ab  [production v1.0.2]
       │ ✓      │ ✓            │ ✓  ╲     │ ⏳        [staging v1.0.4]
       │        ╰──●──╮        │     ╲    │
       │   PR #12  ✗  │ merged  │      ╲  │
       │   feat/login ╰──────▶●       ╰──●  PR #15 (open) fix/crash
                                          ✓ security  ✗ test
```

- [ ] **Data**, all read through the ETag cache:
  - the last 30 commits of the default branch, with their parents: `GET /repos/{o}/{r}/commits?sha=<default>&per_page=30`;
  - up to 10 open PRs: `GET …/pulls?state=open&per_page=10`;
  - up to 10 recently closed PRs, keeping only the merged ones: `GET …/pulls?state=closed&sort=updated&direction=desc&per_page=10`;
  - plus the run list FN8 already reads.
- [ ] **What is drawn.** The default branch is the main lane, and each commit on it is a node. Each PR is a short side lane with **only its head commit**, labelled with its number and branch:
  - an open PR ends in the air;
  - a merged PR joins its merge commit on the main lane;
  - a PR's own commits are not fetched, which would be one more call per PR.
  - Branches without a PR are not drawn.
  - The environment badges from FN8 sit on the commit each environment runs.
- [ ] **Colour.** A node's colour is the worst status of its runs: red when any failed, yellow when any is running, green when all passed, grey when it has none. Clicking a node shows its FN8 trail row under the graph.
- [ ] **Drawing.** Plain SVG built in `app.js`, with no library: fixed lanes (main, then one per PR, in PR order), a fixed column per main commit, and a PR head placed in the column of its base commit. There is no zoom, pan or drag. All text is set with `textContent`. The page reads the graph on open and on the normal visible-tab refresh.
- [ ] **Permission.** The token needs ***Pull requests: read-only***. Without it, the graph shows the main lane only, with the same kind of hint as the Secrets page (FN6). `docs/deploy.md` lists the permission.

**Done when:**
- On Tomo, an open PR with a failing test shows as a red side node labelled with its number.
- After merging, it joins the main lane at the merge commit.
- Staging and production badges sit on the right commits.
- A token without *Pull requests* shows the main lane and the hint.
- An unchanged page refreshed for a minute makes almost only `304`s.

## FN9: Compliance and the security gate
- [x] **Compliance** page, admin and viewer:
  - for each app, the `Sancaaa/pipelines` workflows it calls and at which version. The tool finds them in the app's workflow files (Contents read, FN3) by a text match on `uses: Sancaaa/pipelines/.github/workflows/<file>@<sha>  # <tag>`, with no YAML parser (FN13's compiler may later read it with `actionlint`; that is optional);
  - whether a newer `pipelines` release exists (`GET /repos/Sancaaa/pipelines/releases/latest`);
  - apps that do not call the standard `security.yml` are flagged.
- [x] **Security gate** on buttons:
  - A button can be marked *gated*. This is the one migration of this milestone: a column on `buttons`.
  - A gated press is refused when the app's FN5 summary has critical findings, or when it is stale or missing. CI already fails on critical findings (plan 05), so the gate's real job is the stale or missing summary.
  - An admin may override by typing a reason. The override and its reason go to History.

**Done when:**
- An app pinned to an old `pipelines` tag is shown as behind.
- An app without `security.yml` is flagged.
- A gated "Deploy production" is refused while the summary is 9 days old.
- An admin's override with a reason goes through, and History shows who, why and the summary it overrode.

---

## Revised plan: OD-56 to OD-61 (amend OD-50)

Milestones S0–S1, FN9b, FN-R keep their order. From FN10 on, the production-readiness revisions of **OD-56 to OD-61** replace OD-50's FN10–FN13: GitHub App and webhooks (OD-56), scoped RBAC and freeze (OD-57), OpenBao instead of the built-in vault (OD-58), IR + compiler + PR-only escalation (OD-59), a full Svelte SPA (OD-60), and daily DevOps QoL (OD-61). The spec text is `spec_workflow_node_v2.md`, not yet filed under `plans/`.

## S0 & S1 — Spikes (updated for OD-59 & OD-60)
Throw-away experiments in `spikes/` (separate `go.mod` / `package.json`), run by the owner and summarized in `spikes/REPORT.md`.
- [ ] **S0 (`spikes/s0-svelte-spa/`):** Svelte 5 + TypeScript + Vite SPA + `@xyflow/svelte` + `@dagrejs/dagre` + `lucide-svelte` embedded in Go with `internal/web/security.go`'s exact CSP (`default-src 'self'`), verifying zero CSP violations, `npx svelte-check`, SPA fallback routing, bundle size, `npm audit`, and build time.
- [ ] **S1 (`spikes/s1-ir-compiler/`):** Go IR JSON -> deterministic YAML compiler + `actionlint.Parse` / `actionlint.Lint` + `go.yaml.in/yaml/v4` + `go-udiff` across `docs/conventions.md` fixtures and `Sancaaa/pipelines` callers, listing `go mod graph` transitive modules.

**Done when:** S0 runs with zero CSP violations (`spikes/REPORT.md` records bundle size, `npm ls --all` count, `npm audit`, build time) and S1 proves deterministic compilation + `actionlint` validation + clean unified diffs with acceptable transitive dependencies, listing `go mod graph` modules for owner approval.

### FN9b — Remove FN8's commit trail
- [ ] Remove the commit trail section from the App page, its `head_sha` trail grouping/routes, tests, and doc references while keeping FN8's "Where it runs" (`/api/apps/{id}/versions`, environment/version line, "N behind").
- [ ] Re-narrow the App page run list if it was widened to 100 runs solely for the trail (keep the 100-run read for `/versions`).

**Done when:** the App page has no commit trail, "Where it runs" still works, and `go test -race ./...` passes.

### FN-R — Rename `factory-node` → `workflow-node` and migrate VPS install
- [ ] Rename folder, Go module (`workflow-node`), `cmd/workflow-node/`, binary, service user, systemd unit (`workflow-node.service`), data dir (`/var/lib/workflow-node`), DB (`workflow-node.db`), `TOTPIssuer` (`workflow-node`), logos (`workflow-node-*.svg`), `start.sh`, `deploy/Caddyfile`, and docs (OD-50).
- [ ] Keep the internal `factory_url` settings key and the `FN` milestone prefix unchanged.
- [ ] Update `otherDashboard/kit/kit.json` so Go backend kit checks report `0 to fix`.
- [ ] Add idempotent legacy migration in `start.sh` & `service install` (`factory-node` → `workflow-node`, moving `/var/lib/factory-node` and renaming `factory-node.db*`), plus `start.sh caddy-redirect factory.sanca.site workflow.sanca.site` (`301` for 30 days).

**Done when:** `go vet ./...`, `go test -race ./...`, and `kitcheck` pass; existing users/TOTP/History/tokens survive the VPS move; `factory.sanca.site` redirects `301` to `workflow.sanca.site`.

### FN10 — GitHub App authentication, inbound webhooks, SSE & `infra-node` event feed (OD-56)
- [ ] SQLite migration v13: extend `accounts` (`auth_type`, `app_id`, `installation_id`, `webhook_secret_set`).
- [ ] `internal/github/app_auth.go`: RS256 JWT generation (stdlib `crypto/rsa`), 1-hour installation token exchange & caching, write-only `.pem` and webhook secret storage (`0600`), seamless fallback to existing PAT accounts.
- [ ] `internal/web/webhooks.go`: `POST /api/webhooks/github` with strict HMAC-SHA256 verification (`X-Hub-Signature-256`) handling `workflow_run`, `workflow_job`, `deployment_status`, and `pull_request`; invalid signatures are `401` and land in History; instant `request_id` dispatch correlation and cache invalidation.
- [ ] `internal/web/sse.go`: authenticated `GET /api/events` SSE hub (`SetWriteDeadline(time.Time{})`, 25 s `: ping` heartbeat) broadcasting run/freeze/sync updates; browser polling slows to a 60 s fallback when SSE is connected.
- [ ] `internal/web/metrics.go` & `internal/web/feed.go`: plain-text Prometheus `/metrics` (zero external metrics SDK) and authenticated `/api/events/feed` for **`infra-node`'s separate notification bot** (failure, freeze, gate override events).

**Done when:** a GitHub App authenticates without a PAT, triggering a run on GitHub updates the dashboard in under 3 seconds via webhook + SSE with near-zero rate-limit burn, bad webhook signatures return `401`, and `infra-node`'s bot can read structured events from `/api/events/feed`.

### FN11 — Scoped RBAC, Global Deployment Freeze & Full Svelte 5 SPA cutover (OD-57, OD-60)
- [ ] SQLite migrations v14–v15: `user_app_roles` (`user_id`, `app_id`, `env_scope`, `role`), `buttons.env_scope`, and `settings` keys for Global Deployment Freeze (`freeze.*`). Existing non-admin users get an explicit mapping (or explicit global fallback) in `migrations.go`.
- [ ] `internal/web/permissions.go` & `internal/web/gate.go`: enforce `canApp(user, appID, envScope, action)` across all app/button/run endpoints and enforce Global Deployment Freeze on `production`-scoped buttons with audited admin break-glass override.
- [ ] Full Svelte 5 + TypeScript + Vite SPA in `web/frontend/` (with `lucide-svelte` icons and a Vite dev proxy to `:8100`) built to `web/static/dist/` (`npx svelte-check`, `npm run check:dist`, embedded via `web/embed.go`, SPA fallback in `server.go`), migrating all existing pages (Login/TOTP, Overview, App Detail, Buttons, Releases, Security, Compliance, Users, Profile, History, Settings + Freeze toggle) and subscribing to the `/api/events` SSE store.
- [ ] Remove legacy vanilla `app.js`, and take `workflow-node`'s web regions out of `otherDashboard/kit/kit.json` with a reason (OD-36/OD-60), keeping the Go backend entries at `0 to fix`.

**Done when:** an operator scoped to App A (`staging`) receives `403` on App B and on App A's `production` button; enabling Global Freeze blocks all production deploys with the freeze message until overridden by admin with a reason; `npx svelte-check` passes and the entire UI runs cleanly as a single Svelte 5 SPA embedded in the Go binary with zero CSP violations.

### FN12 — OpenBao KV v2 one-way secret & variable bridge (OD-58)
- [ ] SQLite migration v16: `openbao_mappings` and `openbao_sync_targets` (metadata only: mount, path, key, target type `actions|dependabot|variable`, `last_synced_version`, `pushed_at`, `synced_by`), plus the `vault.allow_protected` setting. No `vault_items` / `vault_targets` / `secrets/vault.key`.
- [ ] `internal/openbao/`: thin `net/http` client for OpenBao KV v2 read + metadata + AppRole/token auth (`<data>/secrets/openbao.*` `0600`, write-only).
- [ ] `internal/github/secrets.go`: `RepoPublicKey`, `PutSecret` (`nacl/box.SealAnonymous`), `DeleteSecret`, plus Actions Variables and Dependabot Secrets endpoints.
- [ ] Admin-only `/api/openbao/...` endpoints with password step-up, protected-name guard (`KEYSTORE`, `SIGNING`, `SIGN_KEY`, `GPG`, `PRIVATE_KEY`), per-target push results, drift status (**OpenBao newer**, **changed on GitHub**, **missing**), and a Svelte **Secrets / OpenBao** page linked from FN6.
- [ ] `docs/deploy.md`: OpenBao connection and a least-privilege read-only policy.

**Done when:** syncing a secret from OpenBao KV v2 pushes it to 3 target repos cleanly; updating the secret in OpenBao flags *OpenBao newer*; editing on GitHub flags *changed on GitHub*; protected names are blocked unless toggled on; tests verify zero plaintext secret values in SQLite, logs, History, API responses, or DOM.

### FN13 — Workflow IR, 3-Domain Compiler, Canvas Designer & PR-only escalation (OD-59)
- [ ] SQLite migration v17: `workflow_irs` (app, file, IR JSON, `ir_hash`, layout coordinates).
- [ ] `internal/workflow/`:
  - **IR Schema (`ir.go`):** typed triggers, jobs, `needs:` edges, reusable workflow callers, pinned action steps, and layout positions.
  - **Compiler (`compiler/`):** deterministic IR -> YAML with the `# Generated by workflow-node | ir_hash: sha256:...` header, unified diff via `go-udiff`, mandatory top-level `permissions: {}` (least-privilege per-job grants only), mandatory 40-char commit SHA pinning for third-party actions, and the *button-ready* switch (`workflow_dispatch`, `request_id`, `run-name:`, `concurrency:`).
  - **Linter & Guardrails (`linter.go`, `guardrails.go`):** `actionlint.Lint` + security rules (script injection `${{ github.event... }}` in `run:`, `write-all`, unpinned actions) + Repo Readiness Check (Branch Protection/Rulesets, Required Reviews, `.github/CODEOWNERS` for `/.github/workflows/`).
- [ ] `internal/github/pr.go`: branch creation (`workflow-node/<file>-<ts>`), commit YAML + `.workflow-node/<file>.ir.json`, and **Pull Request** creation with YAML diff + lint report (never direct push to default branch). Include manual-drift detection (`ir_hash` mismatch) and a one-click **"Bootstrap Guardrails PR"** for `.github/CODEOWNERS`.
- [ ] Svelte Flow Canvas page (`web/frontend/`): edit IR visually (jobs/edges/typed forms + plain-text unified diff preview + Repo Readiness badge). If Repo Readiness warnings exist on personal-account repos, explicit admin confirmation (logged to History) is required before opening the PR.
- [ ] Legacy unmanaged workflow files stay viewable (read-only, parsed with `actionlint`) and can be imported into IR or escalated as PRs.

**Done when:** designing a pipeline on the Canvas compiles valid, SHA-pinned, least-privilege YAML and opens a clean PR on GitHub; manual edits on GitHub trigger a *manual drift* warning with unified diff before overwriting; `actionlint` errors block PR creation; missing CODEOWNERS/Branch Protection shows a warning badge and requires admin confirmation.

### FN14 — Templates, `Sancaaa/pipelines` callers, bulk PR apply & PR Check Run validator (OD-59)
- [ ] SQLite migration v18: `workflow_templates` (admin-saved IR templates with declared parameters).
- [ ] Built-in IR templates (`ci-go`, `ci-node`, `ci-android`, `container-build-push`, `deploy-oidc`, and `Sancaaa/pipelines` thin callers `security` & `release-android` auto-resolved to the latest release 40-char SHA).
- [ ] **Bulk PR Apply:** apply a template or bump an outdated action / `Sancaaa/pipelines` SHA pin across multiple selected apps, previewing per-repo unified diffs and opening independent PRs per repo.
- [ ] **GitHub App Check Run Validator (`internal/github/checks.go`):** on `pull_request` webhooks touching `.github/workflows/**`, run server-side `actionlint` + security lint rules and publish a native GitHub Check Run (`workflow-node/validate`) with line annotations directly on the PR.

**Done when:** a new repository receives CI + security + container workflows via template PRs and runs green; bulk pin bump opens clean PRs across ticked repos; opening a PR with an unpinned action or script injection fails the `workflow-node/validate` Check Run on GitHub.

### FN15 — Daily DevOps QoL: Failure Inbox, Run Controls, Env Matrix, Quick Rollback & Config-as-Code (OD-61)
- [ ] **Run controls:** `POST /api/apps/{id}/runs/{run_id}/cancel` and `/rerun-failed` (Scoped RBAC).
- [ ] **Unified Failure Inbox & bounded log tail:** cross-repo view of all failed runs, repo filters, **Bulk Re-run Failed**, and an on-demand failed-step log viewer (`internal/github/logs.go`, memory-only with size cap, highlights `##[error]`, never persisted).
- [ ] **Environment & Drift Matrix + Quick Rollback:** cross-repo `App × Environment` table showing live version/commit, *"N commits ahead of Prod"* (GitHub Compare API, ETag-cached), and **Quick Rollback** button triggering the app's deploy workflow with the previous known-good version (respecting Strong Confirm, Scoped RBAC, and Freeze).
- [ ] **Command Palette (`Cmd+K`)** in Svelte for keyboard-first navigation and quick actions.
- [ ] **Config-as-Code (`workflow-node.yaml`):** admin export/import endpoint (`internal/web/config_io.go`) for `apps`, `buttons`, `user_app_roles`, and `openbao_mappings` (zero secrets/credentials exported).

**Done when:** failing runs across 2+ repos appear in the Failure Inbox with readable error logs and recover via Bulk Re-run; the Environment Matrix shows accurate commits-ahead counts and executes a Quick Rollback; exporting `workflow-node.yaml` and importing it into a fresh DB reproduces all apps, buttons, scopes, and OpenBao mappings cleanly.

---

## After the MVP (not scheduled)
- SSO / OIDC login (Google Workspace, GitHub OAuth, Okta) with external team-to-scope mapping (OD-57 defers it).
- Several apps in one repository (a monorepo), told apart by a path filter on their runs. Today two apps may point at the same repository, but each shows all of its runs.
- A merged **Runs** page: every app's runs in one timeline.
- GitHub Environments with required reviewers as a second gate for production, if the plan of the repositories allows it.
- A test-run dispatch button on a chosen branch.
- Multi-node High Availability (PostgreSQL + distributed lock/broker).
- Ready-made vulnerability tracking (Dependency-Track fed by `syft`), linked, not built (OD-25).
- Not here, ever: commit history in the UI, logs copied from GitHub, APKs stored by the tool, secret values stored at rest (OpenBao owns them), direct push to the default branch from the canvas, or built-in Slack/Discord/Telegram alerting (`infra-node`'s bot owns notifications).

---

## Answered by the owner (2026-12-03, OD-28; updated 2026-12-11, OD-50; updated 2026-12-13, OD-56 to OD-61)
1. **Hosting:** same VPS at `workflow.sanca.site` (moving there in FN-R; `workflow.example.com` in docs), `127.0.0.1:8100`, Caddy reverse proxy (now also forwarding `POST /api/webhooks/github`).
2. **GitHub integration:** GitHub App primary (installation tokens + webhooks + Check Runs), PAT kept as fallback; live UI updates via **SSE** alongside REST API.
3. APK downloads come from GitHub (a redirect to its short-lived address).
4. Personal account today; organisations supported through `accounts`, since the cost is small.
5. **Notifications:** handled by **`infra-node`'s separate bot** reading `workflow-node`'s `/api/events/feed` and `/metrics`.
6. Login, sessions and TOTP copied from `infra-node` and kept in sync via `otherDashboard/kit/` (Go side). TOTP follows OD-22. **Auth & RBAC:** local auth + TOTP (no SSO yet), extended with **Scoped RBAC** (per-app, per-env) and **Global Deployment Freeze**.
7. **Secrets:** **OpenBao (KV v2)** one-way sync bridge; `workflow-node` holds no secret values at rest.
8. **Workflow Canvas:** **IR + 3-domain separation** (Designer -> Compiler + `go-udiff` -> PR-only GitHub Integration) with compiler-enforced `permissions: {}` & SHA pinning, GitHub App Check Run validation, and Repo Readiness warnings (admin-confirmed escalation allowed for personal-account repos).
9. **Frontend:** full migration to **Svelte 5 + TypeScript + Vite SPA** (with `svelte-check` and `lucide-svelte`) embedded in the Go binary (stepping out of the vanilla web kit per OD-36/OD-60).
