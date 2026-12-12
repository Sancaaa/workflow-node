# workflow-node (was `factory-node`) — Roadmap

> **Rename in progress (OD-50):** until milestone **FN-R** is done, the folder (`otherDashboard/factory-node/`), Go module, binary, systemd unit, `/var/lib/factory-node` path and `factory.sanca.site` domain keep the old names. `FN0`–`FN13` keep the `FN` prefix.

**Status: FN0 to FN6 are done (checked by the owner, 2026-12-04). FN7, FN8 and FN9 are written but not yet checked by the owner. FN8b is dropped (OD-50). Next under OD-50 (`plans/07-workflow-node.md`): spikes S0–S1, then FN9b, FN-R, FN10, FN11, FN12, FN13.** The original plan is **OD-25** in `otherDashboard/decisions.md` (and headnode's D-83 for what headnode does instead); the first hosting/dependency/token choices are **OD-28**; the pipeline repo is **OD-29**; the canvas editor, secret vault and rename to `workflow-node` are **OD-50**.

Each milestone is a **vertical slice**: it ends with a demo that runs end to end. Work through them in order, and don't start the next one until the owner has checked every done criterion of the current one.

| Stage | Milestones |
|---|---|
| — (foundation) | FN0, FN1 |
| 1. Run (test and deploy) | FN2, FN3 |
| 2. Releases | FN4 |
| 3. Security summary | FN5, FN6 (optional) |
| After the MVP: control plane over the shared pipeline (OD-29) | FN7, FN8 (trail removed in FN9b), ~~FN8b (dropped)~~, FN9 |
| Canvas editor, encrypted vault, rename (OD-50, `plans/07-workflow-node.md`) | S0–S1 (spikes), FN9b, FN-R, FN10, FN11, FN12, FN13 |

---

## The idea

`workflow-node` (was `factory-node`, OD-50) manages **apps** — each app is one GitHub repository — across three jobs that share one control panel:

- **Run and watch workflows:** one card per app with the latest runs, pinned **buttons** (`Test`, `Deploy staging`, `Deploy production`, `Release`), latest release (FN4), security counts (FN5), failure annotations (FN7), environment versions (FN8) and `Sancaaa/pipelines` compliance + security gate (FN9).
- **Edit workflows on a canvas (OD-50, FN11–FN13):** each `.github/workflows/*.yml` file opens as a graph (jobs as nodes, `needs:` as edges) with forms and templates, while **the YAML in the repository stays the source of truth** (read via Contents API, validated with `actionlint`, diff-previewed, written back with SHA check; commit history is never shown).
- **One-way secret vault (OD-50, FN10):** repeating secrets and variables are stored encrypted once in the tool and pushed to selected app repositories via GitHub's Actions/Dependabot/Variables APIs.

GitHub stays the engine and the store for code, runs, logs and releases; the tool links to them.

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

| | |
|---|---|
| Machine | the same **VPS** as headnode and `infra-node` (Debian or Ubuntu, systemd) |
| Address | **`https://factory.example.com`**: a DNS `A` record pointing at the VPS |
| Listens on | **`127.0.0.1:8100`** only (headnode 8080, `orchestra-node` 8085, drill trainer 8090, `infra-node` 8095) |
| Door | the VPS's one **Caddy**, one more block in its Caddyfile, with HSTS as in headnode's `deploy/Caddyfile` |
| Service | `/etc/systemd/system/factory-node.service`, running as its own user **`factory-node`**, not root |
| Program | `/usr/local/bin/factory-node`, with the web page embedded |
| Data | `/var/lib/factory-node`, `0700`: the only thing to back up (OD-27) |
| Firewall | nothing new: 22, 80 and 443 only, as now |

**Installing and updating** is a `start.sh` in the tool's folder, the same commands as `infra-node`'s, run from a git clone on the VPS:

```
sudo sh start.sh                          build, install and (re)start the service
sudo sh start.sh admin [NAME]             the first administrator (asks for a password)
sudo sh start.sh caddy factory.example.com adds the Caddy block, keeps the others, reloads
sh start.sh status                        is it running?
sh start.sh logs                          follow the log
```

`start.sh caddy` backs up `/etc/caddy/Caddyfile` and **appends** the `factory.example.com` block when the file already holds headnode's and `infra-node`'s blocks, as `orchestra-node`'s does. It never installs a second Caddy. The block it adds:

```
factory.example.com {
	reverse_proxy 127.0.0.1:8100

	header Strict-Transport-Security "max-age=31536000"
}
```

The tool only makes **outgoing** HTTPS calls to `api.github.com`. No webhook, no GitHub App, no public endpoint without a login (OD-25).

## How it works inside

```
                     browser
                        │  HTTPS (Caddy) + login + TOTP
┌───────────────────────▼──────────────────────────────────┐
│ factory-node  (one Go binary, systemd, user factory-node)│
│                                                          │
│  Data: /var/lib/factory-node                       0700  │
│    factory-node.db   users, sessions, TOTP, accounts,    │
│                      apps, buttons, dispatches, history  │
│    secrets/github-<account>.token                  0600  │
│                                                          │
│  Memory only (lost on restart, rebuilt from GitHub)      │
│    response cache    URL → ETag + body + fetched at      │
│    summary cache     artifact id → parsed summary        │
│                                                          │
│  internal/github  → api.github.com (net/http, JSON)      │
└──────────────────────────────────────────────────────────┘
```

### What is stored, and what is not

Stored today (FN0–FN9): **buttons, users, apps, accounts and the audit**. Under OD-50 (FN10–FN13), the tool also stores **encrypted vault items/targets** and **canvas layouts/templates** — **never a copy of workflow YAML** (the repository's `.yml` stays the source of truth). Everything else is read from GitHub when it is shown.

| Table | Holds |
|---|---|
| `users`, `sessions`, `totp` | as in `infra-node` |
| `accounts` | a GitHub account or organisation the tool can reach (`login`), and when its token was last set. The token itself is a file in `secrets/`, never in the database |
| `apps` | name, `owner/repo`, display order |
| `buttons` | app, label, workflow file, ref, inputs (JSON, see below), who may press it (`operator` or `admin`), *strong confirm* (type the app name, for production), and `gated` (FN9) |
| `dispatches` | who pressed which button, when, with which inputs and ref, the `request_id`, GitHub's answer, and the run it led to (`run_id`, URL), once found |
| `history` | every change and every refusal: logins, users, tokens, apps, buttons, dispatches, downloads, vault/workflow writes |
| `vault_items`, `vault_targets` | *(FN10, OD-50)* vault secrets (AES-256-GCM ciphertext; master key `secrets/vault.key` `0600`) and variables, plus per-app push targets and state |
| `workflow_layouts`, `workflow_templates` | *(FN11, FN13, OD-50)* saved canvas node coordinates per file/job and admin-saved reusable job fragments |

### Reading GitHub: polling with ETag, only while someone looks

- Every GET goes through one function, `github.Get(url)`. It sends the last `ETag` as `If-None-Match`. A `304` costs nothing against the rate limit and returns the cached body.
- A response younger than **10 s** is served from memory without asking GitHub at all, so ten open tabs cost one request.
- There is **no background poller** in FN2–FN3. The browser refreshes what it shows every 10 s while the tab is visible (`document.visibilityState`), and every 3 s for a run that is `queued` or `in_progress`. Nobody looking means no calls.
- The remaining rate limit (`X-RateLimit-Remaining`) is shown in Settings, and the tool slows down to 60 s refreshes below 10 %.

Budget, for the record: 10 apps refreshed every 10 s is 3 600 requests an hour at worst, under the 5 000 of a token, and most of them are `304`s.

### Starting a run and finding it again

GitHub's dispatch call answers `204 No Content`: it does not say which run it started. OD-25's convention closes that gap:

1. The server makes a random `request_id` (16 hex characters) and stores the dispatch.
2. `POST /repos/{owner}/{repo}/actions/workflows/{file}/dispatches` with `{"ref": <button's ref>, "inputs": {…, "request_id": <id>}}`.
3. The workflow puts `${{ inputs.request_id }}` in its `run-name:`, which GitHub returns as the run's **`display_title`**.
4. The server looks at `GET …/workflows/{file}/runs?event=workflow_dispatch&created=>=<press time − 1 min>` every 3 s, for up to 2 minutes, and keeps the run whose `display_title` contains the id. The dispatch row gets its `run_id` and URL.
5. Not found after 2 minutes: the dispatch is marked *run not found*, with the hint "does the workflow's `run-name:` use `inputs.request_id`?".

### Safety of a button press

- **Ref and inputs are fixed by the admin** when the button is made. An operator never types a ref.
- An input may instead be **asked at press time**, with a pattern it must match (a release version: `^v?[0-9]+\.[0-9]+\.[0-9]+$`). The server checks the pattern, not the browser.
- Every press has a confirm dialog listing app, workflow, ref and inputs. A button with **strong confirm** asks for the app's name to be typed (production deploys).
- A second press of the same button is refused while its previous dispatch has not found its run yet (a double click). Real overlap between two deploys is prevented by the workflow's own `concurrency:` group (OD-25), not by the tool.
- GitHub's own refusal (an unknown input, a ref that does not exist, a workflow without `workflow_dispatch`) is shown in plain words, and lands in History.

### The token

- A **fine-grained personal access token**, limited to the selected repositories:
  - **FN2–FN9 (current):** Actions read/write, Contents read, Metadata read, Secrets read (FN6), Checks read (FN7).
  - **FN10–FN13 (OD-50):** Actions read/write, **Contents read/write**, **Workflows read/write**, **Secrets read/write**, **Variables read/write**, Metadata read, Checks read, plus **Dependabot secrets read/write** if Dependabot targets are used. Without a write permission the matching vault/canvas write shows a hint and everything else works.
- A fine-grained token belongs to **one** resource owner: a user or an organisation. Today every app is under the owner's personal account (private repositories included: a fine-grained token reaches the private repositories it is given). Organisations are supported from the start because it costs one small table: `accounts` holds one row per owner, each with its own token file, and an app's `owner` picks the token. Adding an organisation later is a row and a token, not a code change.
  - For an organisation, its settings must **allow fine-grained tokens**, and may require an organisation owner to **approve** each one. Until then, GitHub answers `403`/`404` and Test token says so.
- Write-only in Settings, a `0600` file in `secrets/`. Never in the database, a log, History or an API answer (tested, as in `infra-node`).
- **Test token** calls `GET /repos/{owner}/{repo}` for each app of that account and shows which ones it can reach. GitHub sends the token's expiry date in the `GitHub-Authentication-Token-Expiration` header; Settings shows it, and every page shows a banner 14 days before it.

### What it costs on GitHub

The tool itself costs nothing on GitHub: its API calls are free, and `304`s do not even count against the rate limit. What costs is the **work the workflows do in private repositories**, which GitHub's free plan limits per account (at the time of writing about **2 000 Actions minutes a month** and **500 MB** of artifact and package storage; check *Settings → Billing* for the current numbers). Public repositories do not use them up.

- The nightly rescan (FN5) is the one recurring cost: about 2 to 3 minutes per app per night, so roughly 450 minutes a month for 5 apps.
- Summary artifacts are a few kilobytes. The example jobs set `retention-days: 14` so old ones are not kept.
- Self-hosted runners (watched by headnode, D-83) use no minutes, if the limit is ever reached.
- An organisation on the free plan has its own minutes and storage, separate from the personal account's.

## Roles (confirmed by the owner, 2026-12-03, OD-28)

Three roles, no separate *tester* role: a tester is a viewer.

| Role | Can |
|---|---|
| **viewer** | See apps, runs, releases, security counts and History. Download release files (FN4), so a tester without a GitHub login is a viewer. |
| **operator** | Everything a viewer can, plus press buttons marked `operator` (tests, staging, builds). |
| **admin** | Everything, plus buttons marked `admin` (production, releases), apps and buttons, GitHub accounts and tokens, users. |

One `can(user, action)` function on the server decides. The browser only hides buttons.

## Code layout

```
factory-node/ (becomes workflow-node/ at FN-R)
  cmd/factory-node/   (cmd/workflow-node/ at FN-R) main.go (serve), service.go, user.go, password*.go
  internal/store/     SQLite: migrations, users, sessions, totp, accounts, apps, buttons, dispatches, history
                      + vault_items/vault_targets (FN10), workflow_layouts (FN11), workflow_templates (FN13)
  internal/github/    client.go (token per account, ETag cache, rate limit), runs.go, dispatch.go,
                      releases.go (FN4), artifacts.go + summary.go (FN5), secrets.go (FN6, extended FN10),
                      failures.go (FN7), contents write / runners (FN12)
  internal/vault/     AES-256-GCM vault + nacl/box sealing (FN10)
  internal/workflow/  actionlint + yaml/v4 parser, AST editor, secret scan, templates (FN11–FN13)
  internal/web/       server.go, security.go, auth.go, permissions.go, apps.go, buttons.go,
                      runs.go, releases.go, security_summary.go, secrets.go, compliance.go, gate.go,
                      vault.go (FN10), workflows.go (FN11–FN13), settings.go, users.go, history.go
  web/canvas/         Svelte 5 + Svelte Flow island source (FN11–FN13, built to web/static/canvas/)
  web/static/         index.html, app.js, style.css (headnode's style), canvas/ (committed built bundle)
  docs/               roadmap.md, deploy.md, conventions.md
```

- **One package per thing that talks to the outside**: `store` (the database), `github` (the API), `web` (the browser). No interfaces: tests of `internal/github` point the client's base URL at an `httptest.Server` that plays GitHub.
- **Copied, not shared**, from `infra-node`: `security.go`, login, sessions, TOTP, `can()`, `service install`, the History page, kept in step by `otherDashboard/kit/` (`kitcheck`, OD-36). The tools share no Go module, so each one can change without breaking the other (OD-23's reasoning).
- **YAML in the repository is the source of truth (OD-50).** From FN11 onwards, workflow files are parsed server-side with `actionlint` + `go.yaml.in/yaml/v4` (replacing OD-28's earlier "No YAML parser" rule); the DB stores only node layout positions and templates, never a copy of workflow YAML.

## Rules for every agent (on top of `plans/README.md` and `plans/07-workflow-node.md`)

- Work only in `otherDashboard/factory-node/` (`workflow-node/` at FN-R), and on the active milestone only. (Exception: FN-R updates `otherDashboard/kit/kit.json` and `otherDashboard/logo/` as listed in `plans/07-workflow-node.md`.) Decisions go to `otherDashboard/decisions.md` (the next free `OD-xx`). Never edit headnode, `infra-node`, `orchestra-node`, or shared `kit/` files.
- Read headnode's `CLAUDE.md`, `docs/principles.md` and `docs/design.md` as the style guide only.
- Do not run `go`, `git`, `npm`, `node` or other terminal commands. End each milestone with the exact PowerShell commands for the owner, and what they should print (including spikes and canvas island builds).
- Every `/api/*` route except login checks the session and the role. Every change checks `Origin` and `Sec-Fetch-Site`.
- No local commands at all: the tool runs no `gh`, `git` or shell. GitHub is reached only through `net/http`.
- Tokens and vault secret values are never written to the database (plaintext), a log, History, an error or an API answer. Tests check this.
- Everything from GitHub is **data**: names, titles, release notes, workflow YAML fields and summaries are shown as text (`textContent`, never `{@html}` or `innerHTML`).

## Dependencies

**Base (OD-28):**
1. **`golang.org/x/crypto`** for `bcrypt` (and `nacl/box` sealing in FN10).
2. **`modernc.org/sqlite`** for storage (pure Go, no cgo).

**Approved for OD-50 (subject to spikes S0 and S1 passing):**
3. **`github.com/rhysd/actionlint`** for server-side workflow parsing, positions, and validation (FN11–FN12).
4. **`go.yaml.in/yaml/v4`** (`github.com/yaml/go-yaml`) for comment-preserving YAML AST edits and encoding (FN11–FN12; fallback `goccy/go-yaml` or surgical byte-range patch if S1 requires).
5. **Canvas island npm dev dependencies** (`web/canvas/` only; built bundle committed to `web/static/canvas/`, so VPS `start.sh` needs Go only): `svelte` (5), `vite`, `@xyflow/svelte`, `@dagrejs/dagre`.

GitHub's API is plain HTTPS and JSON: `net/http` and `encoding/json`. Zip files of artifacts (FN5): `archive/zip`.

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
- [x] The failed job's **first error**: GitHub's check-run annotations for that job (`GET /repos/{o}/{r}/check-runs/{job_id}/annotations`), filtered to level `failure`. The tool shows only the first message, cut to 300 characters, as text, plus "+N more" with a link to GitHub. Logs are never fetched (After the MVP: "Not here, ever").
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
  - for each app, the `Sancaaa/pipelines` workflows it calls and at which version. The tool finds them in the app's workflow files (Contents read, FN3) by a text match on `uses: Sancaaa/pipelines/.github/workflows/<file>@<sha>  # <tag>`, with no YAML parser;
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

## OD-50: Canvas workflow editor, encrypted secret vault, and rename to `workflow-node` (`plans/07-workflow-node.md`)

Full implementation details, data schemas, API routes and constraints live in [`otherDashboard/plans/07-workflow-node.md`](../../plans/07-workflow-node.md) and **OD-50** in [`otherDashboard/decisions.md`](../../decisions.md).

## S0 & S1 — Spikes (before anything else)
Throw-away experiments in `spikes/` (separate `go.mod` / `package.json`), run by the owner and summarized in `spikes/REPORT.md`.
- [ ] **S0 (`spikes/s0-canvas/`):** Vite + Svelte 5 + `@xyflow/svelte` + `@dagrejs/dagre` (6 job nodes, `needs` edges, custom node with `nodrag` inputs, side panel) embedded in a Go server with `internal/web/security.go`'s exact CSP (`default-src 'self'`).
- [ ] **S1 (`spikes/s1-yaml/`):** `actionlint.Parse` + `go.yaml.in/yaml/v4` (vs `goccy/go-yaml`) no-op round trip, single-field edits, and `actionlint.Lint` across `docs/conventions.md` examples and the owner's workflow fixtures.

**Done when:** S0 runs with zero CSP violations (`spikes/REPORT.md` records bundle size, `npm ls --all` count, `npm audit`, build time), and S1 passes round-trip/edit checks (or proposes fallback) and lists `go mod graph` transitive modules for owner approval.

## FN9b — Remove FN8's commit trail
- [ ] Remove the commit trail section from the App page, its extra `head_sha` grouping/routes, tests, and doc references while keeping FN8's "Where each version is" (`/api/apps/{id}/versions`, environment/version line, "N behind", deploy `run-name:` parsing).
- [ ] Re-narrow the App page run list if it was widened to 100 runs solely for the trail (keep the 100-run read for `/versions`).

**Done when:** the App page has no commit trail, "Where each version is" and "N behind" still work, and `go test ./...` passes.

## FN-R — Rename `factory-node` → `workflow-node` and migrate existing VPS install
- [ ] Rename folder, Go module (`workflow-node`), `cmd/workflow-node/`, binary, service user, systemd unit (`workflow-node.service`), data dir (`/var/lib/workflow-node`), DB (`workflow-node.db`), `TOTPIssuer` (`workflow-node`), logos (`workflow-node-*.svg`), `start.sh`, `deploy/Caddyfile`, docs (`workflow.example.com` / `workflow.sanca.site`). Keep internal `factory_url` settings key and `FN` milestone prefix unchanged.
- [ ] Update `otherDashboard/kit/kit.json` (the only file outside this tool touched here) so `kitcheck` reports `0 to fix`.
- [ ] Add idempotent legacy migration in `start.sh` & `service install` (`factory-node` → `workflow-node`, moving `/var/lib/factory-node` and renaming `factory-node.db*`), plus `start.sh caddy-redirect factory.sanca.site workflow.sanca.site` (`301` redirect for 30 days).

**Done when:** `go vet ./...`, `go test ./...`, and `kitcheck` (`0 to fix`) pass; `grep -ri factory` in this tool's folder shows history notes only; on the VPS (or copy), existing users/TOTP/History/tokens survive the move and `factory.sanca.site` redirects `301` to `workflow.sanca.site`.

## FN10 — Encrypted one-way secret & variable vault
- [ ] Migrations for `vault_items` (secrets encrypted via AES-256-GCM with `<data>/secrets/vault.key` `0600` created at first use; variables plaintext), `vault_targets` (`actions` / `dependabot`), and `vault.allow_protected` setting; protected-name guard (`KEYSTORE`, `SIGNING`, `SIGN_KEY`, `GPG`, `PRIVATE_KEY`) refused by default.
- [ ] `internal/github`: `RepoPublicKey`, `PutSecret`, `DeleteSecret` (using `golang.org/x/crypto/nacl/box.SealAnonymous`), plus Actions Variables and Dependabot secrets endpoints.
- [ ] Admin-only `GET/POST/PUT/DELETE /api/vault/...` with password re-check on every change, sequential per-target push, drift detection (`changed on GitHub` / `missing` via FN6 `updated_at` vs `pushed_at`), History logging (names/targets only), and **Vault** UI page + links from FN6 Secrets page.

**Done when:** a secret pushed once to three apps works in GitHub Actions across all three; one failing repo doesn't block others; manual edit on GitHub flags *changed on GitHub* and *Push* restores it; protected names are refused unless toggled on; tests verify ciphertext uniqueness, AAD binding, and zero secret values in API/DB/logs/History/DOM.

## FN11 — Workflow YAML parser and read-only canvas
- [ ] Pure `internal/workflow` package (`Parse`, secret/var expression scan ignoring `GITHUB_TOKEN`, layered `needs:` auto-layout) tested against S1 fixtures in `testdata/`.
- [ ] `GET /api/apps/{id}/workflows`, `GET /api/apps/{id}/workflows/{file}`, and `PUT .../layout` (`workflow_layouts` table, admin) with FN7 run-status overlay and vault/FN6 secret status chips (`present`/`missing`).
- [ ] Svelte 5 + Svelte Flow island (`web/canvas/` → committed `web/static/canvas/`, `npm run check:dist`) loaded only on App → Workflows: read-only graph, node details & raw job YAML box, parse-error display with line numbers, and drag-to-save-layout only.

**Done when:** real repo workflows render matching GitHub's job graph, manual edits on GitHub appear on reload, broken YAML shows its line error, run overlay colours the latest run, missing secrets link to the vault, and idle tabs make only `304`s.

## FN12 — Canvas editing, `actionlint`, diff preview & repo write
- [ ] Server-side AST edit operations (`set_job_field`, `add_job`, `remove_job`, `rename_job`, `set_needs`, step CRUD/reorder, `set_trigger`, raw job/file) guarded by read `sha`, validated by `actionlint.Lint` (errors block, warnings shown) + OD-29 security lint warnings.
- [ ] `POST .../write` verifying previewed text hash and writing via Contents API `PUT` with automatic message (`chore(workflow-node): update <file>`) — no commit history in UI; `409` reloads canvas; first-write password re-check; History `workflow.write` (no file text).
- [ ] Full job/step/call forms (`action.yml` input discovery with fallback, `workflow_call` forms, runner label dropdown, SHA pin/bump helpers, and *button-ready* switch for FN3 `request_id`/`run-name:`/`concurrency:`).

**Done when:** form edits on a test repo produce minimal diffs, write cleanly, and run green on GitHub; concurrent edits on GitHub are rejected (`409`) and reloaded; invalid `needs` is blocked by `actionlint`; FN3 buttons still work with *button-ready* enabled.

## FN13 — Templates, new workflows & multi-repo apply
- [ ] Embedded templates (`ci-go`, `ci-node`, `ci-android`, `container-build-push`, `deploy-ssh`, and `Sancaaa/pipelines` callers `release-android` & `security` resolved to latest release SHA), plus admin **Save as template** (`workflow_templates` table) and **New workflow** picker for empty repos.
- [ ] Bulk apply across selected apps (**Add a template** and **Bump a pin everywhere**) with per-repo diff checkboxes and independent `PUT` results.

**Done when:** a new repo gets CI + security + container workflows from templates and runs green; bulk pin bump updates ticked repos cleanly while leaving unticked ones untouched; saved custom templates insert with prompted parameters.

---

## After the MVP (not scheduled)
- Rerun and cancel buttons (OD-25 left them out of stage 1).
- Several apps in one repository (a monorepo), told apart by a path filter on their runs. Today two apps may point at the same repository, but each shows all of its runs.
- A merged **Runs** page: every app's runs in one timeline.
- GitHub Environments with required reviewers as a second gate for production, if the plan of the repositories allows it.
- Pull-request write mode (for branch-protected repositories) and a test-run dispatch button on a chosen branch (OD-50).
- Ready-made vulnerability tracking (Dependency-Track fed by `syft`), linked, not built (OD-25).
- Not here, ever: commit history in the UI, logs copied from GitHub, APKs stored by the tool, notifications (headnode's Builds alerts, D-83).

---

## Answered by the owner (2026-12-03, OD-28; updated 2026-12-11, OD-50)
1. Hosting like headnode, `infra-node` and `orchestra-node`, at `factory.sanca.site` (moving to `workflow.sanca.site` in FN-R; `workflow.example.com` in docs); port `127.0.0.1:8100`.
2. Base dependencies (`golang.org/x/crypto`, `modernc.org/sqlite`), extended under OD-50 (subject to S0–S1) with `actionlint`, `go.yaml.in/yaml/v4`, and dev-only npm packages for the Svelte canvas island.
3. APK downloads come from GitHub (a redirect to its short-lived address).
4. Personal account today; organisations supported through `accounts`, since the cost is small. Some repositories are private, which a fine-grained token handles.
5. Three roles (viewer, operator, admin); a tester is a viewer (canvas requires `operator` or `admin`; editing and the vault require `admin`).
6. Login, sessions and TOTP copied from `infra-node` and kept in sync via `otherDashboard/kit/`: agreed. TOTP follows OD-22.
7. YAML in each repository stays the source of truth; the canvas edits it via server-side AST + `actionlint`, and the encrypted vault pushes secrets/variables one way to GitHub (OD-50).
