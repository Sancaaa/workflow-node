<!-- Modelled on infra-node docs/deploy.md (copied 2026-12-03), trimmed and updated for workflow-node. -->

# Deploying `workflow-node` (was `factory-node`) on the VPS

`workflow-node` (renamed from `factory-node` in **FN-R**, OD-50) runs as a systemd service on the same small Linux VPS as headnode and `infra-node` (Debian or Ubuntu), behind the Caddy that is already there. It listens on `127.0.0.1:8100` only, so Caddy is the one door in from the internet.

If you are upgrading an existing `factory-node` VPS installation, see [Moving from `factory-node` to `workflow-node` (FN-R)](#moving-from-factory-node-to-workflow-node-fn-r) below.

You need: the VPS with `sudo`, the repository cloned on it, and the DNS record (`workflow.example.com`). The firewall needs nothing new: 22, 80 and 443 are already open.

The page needs a login (FN1): users, roles, a mandatory authenticator app (TOTP) and History. The apps page starts empty ("No apps yet") until a GitHub account, its token and an app are added (step 5).

## 1. The DNS record

At the DNS provider of `example.com`, add an `A` record: name `workflow`, value the VPS's IPv4 address (the same one headnode's name points at). Wait until it resolves:

```sh
dig +short workflow.example.com
```

Caddy cannot get its certificate before this answers with the VPS's address.

## 2. Install the service

On the VPS, in a git clone of the project (the folder with `go.mod` and `start.sh`):

```sh
sudo sh start.sh
```

It installs Go if there is none, builds the program (no C compiler needed), migrates any legacy `factory-node` installation if present, and runs `workflow-node service install`, which says what it does, in this order:

1. creates the system user `workflow-node` (no login shell, no password),
2. creates `/var/lib/workflow-node`, mode `0700`, owned by that user,
3. copies the program to `/usr/local/bin/workflow-node`,
4. writes `/etc/systemd/system/workflow-node.service` (it runs as `workflow-node`, **not root**) and starts it.

It ends with "workflow-node is running as a service". The service listens on `127.0.0.1:8100`.

Check it:

```sh
sh start.sh status
ls -ld /var/lib/workflow-node           # drwx------ ... workflow-node workflow-node
ss -ltn | grep 8100                    # 127.0.0.1:8100, not 0.0.0.0
curl -s http://127.0.0.1:8100/ | head -3
```

## 3. The first administrator

```sh
sudo sh start.sh admin            # or: sudo sh start.sh admin alice
```

It asks for a password twice (10 to 72 characters; the typing is not shown) and runs `workflow-node user create --admin` as the service user, never as root, so the database files keep the right owner. It makes only the first admin: everybody else is created on the **Users** page, with a role (`viewer`, `operator` or `admin`).

**Two-factor authentication is mandatory.** At the first login the page shows a Base32 key and an `otpauth://` link (no QR code). Add the key to an authenticator app, type the 6-digit code, and you are in. After that every login asks for a code, and a code can be used once.

A lost phone: another admin uses **Users → Reset OTP** (it ends that person's sessions, and they enrol again at the next login), or, on the VPS:

```sh
sudo -u workflow-node workflow-node user totp-reset -data /var/lib/workflow-node NAME
```

(`sudo -u workflow-node` and not plain `sudo`: the command refuses to run as root, so the database files stay owned by the service user.) The last admin, if locked out, is reset this way too. A user can also reset their own authenticator on **Profile** with their password and a current code.

## 4. HTTPS with the VPS's Caddy

```sh
sudo sh start.sh caddy workflow.example.com
```

Caddy already serves headnode and `infra-node`, so this **adds** a block and never installs a second Caddy. It:

- backs up `/etc/caddy/Caddyfile` as `Caddyfile.bak.<date-time>`,
- appends the block below, keeping every other block (the file is replaced only when there is none, or when it is Caddy's default `:80` example),
- does nothing if the file already has a block for that domain,
- runs `caddy validate` and puts the backup back if the new file is not valid, so the other sites are never left behind a broken file,
- reloads Caddy.

The block (`deploy/Caddyfile` has it with its comment):

```
workflow.example.com {
	reverse_proxy 127.0.0.1:8100

	header Strict-Transport-Security "max-age=31536000"
}
```

Caddy passes the `Host` header on unchanged, which the tool's cross-site check relies on: it compares a request's `Origin` with the `Host` it was sent to. Do not change `Host` in the proxy.

Open `https://workflow.example.com`: the login page. After logging in, the sidebar with the logo and "workflow-node", and **No apps yet**.

Doing it by hand instead: add the block to `/etc/caddy/Caddyfile`, run `sudo caddy validate --config /etc/caddy/Caddyfile`, then `sudo systemctl reload caddy`.

## 5. GitHub accounts, tokens and apps

The tool reads GitHub with one **fine-grained personal access token** for each account (a user or an organisation) that owns repositories. Nothing else is installed on GitHub: no webhook, no app, and the tool only makes outgoing HTTPS calls to `api.github.com`.

**Make the token** on GitHub, in *Settings → Developer settings → Personal access tokens → Fine-grained tokens → Generate new token*:

- **Resource owner**: the personal account (or the organisation) that owns the repositories. A fine-grained token belongs to exactly one owner, so an organisation needs its own token, and the organisation must allow fine-grained tokens (and may need an owner to approve it).
- **Repository access**: *Only select repositories*, and pick the ones you will add as apps. Private repositories are reachable this way.
- **Repository permissions**:
  - **Today (FN2–FN9b):** **Actions: Read and write**, **Contents: Read-only**, **Metadata: Read-only** (GitHub adds Metadata by itself). *Actions: Read and write* is what lets the buttons (FN3) start workflows; *Contents: Read-only* is how the tool reads workflow files, lists releases and asks GitHub for a release file (FN4). Add **Secrets: Read-only** for the **Secrets** page (FN6, admins only) and **Checks: Read-only** for the error line of a failed run (FN7). Without those two optional permissions the tool shows a hint and everything else works. Logs are never read. The repositories need the workflow conventions of [conventions.md](conventions.md) before their buttons work.
  - **Expanded permissions (FN10–FN15, OD-56/OD-59):** upgrade **Contents: Read and write**, **Workflows: Read and write**, **Secrets: Read and write**, **Variables: Read and write**, **Pull requests: Read and write**, and add **Dependabot secrets: Read and write** if Dependabot secret targets are used (keep **Metadata: Read-only**, **Actions: Read and write**, **Checks: Read-only**). Check the exact permission names against GitHub's current fine-grained PAT UI when generating the token (or use the GitHub App integration in FN10). Without a write permission, the matching action shows a hint and everything else works.
- **Expiration**: pick one (GitHub's own default is fine). The tool shows the date in Settings and warns admins on every page for the last 14 days.

**Add it** in the tool, as an admin:

1. **Settings → GitHub accounts → Add account**: the GitHub login of the owner (`octocat`).
2. In the account's `⋯` menu, **Set token…** and paste it. It is written to `/var/lib/workflow-node/secrets/github-<login>.token` (the folder is `0700`, the file `0600`, owned by `workflow-node`), and it is never shown again, never in the database, History or the log. To change it, use **Replace token…**.
3. **Test token** asks GitHub for each of the account's apps and says which ones the token can reach, when it expires and how many calls are left. A repository it cannot reach is reported as *the token cannot reach owner/repo (is the repository selected in the token?)*: add that repository to the token on GitHub.
4. **Settings → Apps → Add app**: `owner/repo`, an optional name and position. The owner must be an account added in step 1, and GitHub is asked about the repository right away.

The **Apps** page then shows one card per app, and its name opens the last 20 runs, filterable by workflow and branch. While SSE (`/api/events`) is connected, updates arrive immediately via webhook pushes and fallback polling slows to 60 seconds; in Settings the *calls to GitHub* column should show mostly *not modified (304)*, which GitHub does not count against the rate limit.

### GitHub App & Webhooks (FN10, OD-56)

Instead of a long-lived PAT, an account can authenticate as a **GitHub App** with short-lived installation tokens:

1. In GitHub (*Developer settings → GitHub Apps*), create an App with the repository permissions above, install it on the owner/selected repos, and note the **App ID** and **Installation ID** plus a generated private key (`.pem`).
2. In **Settings → GitHub accounts → `⋯` → Configure GitHub App…**, enter the App ID, Installation ID, and `.pem` key (stored write-only in `/var/lib/workflow-node/secrets/github-app-<login>.pem`, mode `0600`).
3. For real-time run updates (`< 3s` correlation via `request_id`) without polling: set a random **Webhook secret** via **Set webhook secret…** (stored in `/var/lib/workflow-node/secrets/github-webhook-<login>.secret`, `0600`), and configure the GitHub webhook to POST `application/json` events (`workflow_run`, `workflow_job`, `deployment_status`, `pull_request`) to `https://workflow.example.com/api/webhooks/github` verified with `X-Hub-Signature-256`.
4. Loopback Prometheus scraping (`127.0.0.1:8100/metrics`, or external via an admin session) and the authenticated notification feed (`/api/events/feed`) for `infra-node` are active out of the box.

### OpenBao KV v2 Bridge (FN12, OD-58)

`workflow-node` can push secrets and variables one-way from an OpenBao KV v2 engine to multiple GitHub repositories using NaCl Curve25519 sealed boxes without ever persisting secret values to SQLite or disk:

1. Create a least-privilege **read-only OpenBao policy** (e.g. `workflow-node-ro`):
   ```hcl
   path "secret/data/*" {
     capabilities = ["read"]
   }
   path "secret/metadata/*" {
     capabilities = ["read", "list"]
   }
   path "auth/token/lookup-self" {
     capabilities = ["read"]
   }
   ```
2. Issue an AppRole (`role_id` + `secret_id`) or periodic read-only token attached to `workflow-node-ro`.
3. In **Secrets → OpenBao Connection**, enter the HTTPS OpenBao URL and credentials (stored in `/var/lib/workflow-node/secrets/openbao.*`, mode `0600`, write-only). Protected names (`KEYSTORE`, `SIGNING`, `SIGN_KEY`, `GPG`, `PRIVATE_KEY`) stay blocked unless explicitly enabled with admin password confirmation.

## Updating

```sh
cd <the clone> && git pull && sudo sh start.sh
```

It rebuilds, replaces the program (atomically, by rename) and restarts the service. The data is not touched, and database changes are applied when the service starts. Logs: `sh start.sh logs`.

## Removing

```sh
sudo workflow-node service uninstall
```

It stops and removes the service, and leaves the program, the user and `/var/lib/workflow-node` where they are (the data is the one thing that cannot be rebuilt, so deleting it is your decision). It prints the command that removes them too. The Caddy block stays: remove it from `/etc/caddy/Caddyfile` by hand.

## Moving from `factory-node` to `workflow-node` (FN-R)

When upgrading an existing VPS install from `factory-node` (`otherDashboard/plans/07-workflow-node.md`, OD-50):

1. **DNS:** add an `A` record for `workflow` (`workflow.sanca.site`) pointing at the VPS IPv4 address, and wait until `dig +short workflow.sanca.site` answers.
2. **Migrate and install:** `cd <the clone> && git pull && sudo sh start.sh` (stops `factory-node.service`, creates user `workflow-node` if missing, moves `/var/lib/factory-node` to `/var/lib/workflow-node` with `secrets/` and `0700` permissions intact, renames `factory-node.db*` to `workflow-node.db*`, installs and starts `workflow-node.service`, and removes `/etc/systemd/system/factory-node.service` and `/usr/local/bin/factory-node`).
3. **Caddy and 30-day redirect:**
   ```sh
   sudo sh start.sh caddy workflow.sanca.site
   sudo sh start.sh caddy-redirect factory.sanca.site workflow.sanca.site
   ```
   The old domain keeps answering `301` to `https://workflow.sanca.site` for 30 days.
4. **Verify:** log in at `https://workflow.sanca.site` (the session cookie name changed from `factory_session` to `workflow_session`, so users sign in once again; existing TOTP authenticators keep working without re-enrolling); check **History** for older rows and run **Settings → GitHub accounts → Test token** to confirm all apps are reachable.
5. **Update dashboard links:** in `headnode`, `infra-node`, and `orchestra-node`, open **Settings → Other dashboards** and update this tool's URL to `https://workflow.sanca.site`.
6. **Cleanup after 30 days:** remove the `factory.sanca.site` block from `/etc/caddy/Caddyfile` (`sudo caddy validate --config /etc/caddy/Caddyfile && sudo systemctl reload caddy`), delete the `factory` DNS record, and remove the old system user with `sudo userdel factory-node`.

## Backups

The whole `/var/lib/workflow-node` folder (was `/var/lib/factory-node` before FN-R) is the data (OD-27). The database is in WAL mode, so stop the service for a moment before copying it (`sudo systemctl stop workflow-node`, or use `sqlite3 ... ".backup ..."`). It includes `secrets/`, which holds the GitHub tokens: keep the backup as private as the folder itself.

## Checklist

- [ ] `go test -race ./...` passes (on your computer, or on the VPS in the clone).
- [ ] `systemctl status workflow-node` says `active (running)`, and the process runs as `workflow-node`: `ps -o user= -p $(systemctl show -p MainPID --value workflow-node)`.
- [ ] `ls -ld /var/lib/workflow-node` shows `drwx------ ... workflow-node workflow-node`.
- [ ] `ss -ltn` shows port 8100 on `127.0.0.1` only. The firewall still allows only 22, 80 and 443.
- [ ] `https://workflow.example.com` shows the login page, and `http://` redirects to it.
- [ ] `sudo sh start.sh admin` makes the first admin; the first login asks for the authenticator key and a code; the second login asks for a code only.
- [ ] A viewer made on the Users page can open History but gets "Your role is not allowed to do that" on anything that changes. History shows the refusal.
- [ ] `https://headnode...` and the `infra-node` address still work (`sudo grep -c '^[^ #].* {' /etc/caddy/Caddyfile` counts the blocks: one more than before).
- [ ] After a token is set: `ls -l /var/lib/workflow-node/secrets` shows `-rw------- ... workflow-node workflow-node` (and the folder is `drwx------`), and `sudo grep -r '<the token>' /var/lib/workflow-node/workflow-node.db` finds nothing (it is only in the file under `secrets/`).
- [ ] Settings → Test token says every app is reachable; the Apps page shows each app's latest runs, and a run started by hand on GitHub appears within about 10 seconds.
- [ ] `curl -s https://workflow.example.com/api/x` prints `{"error":"Log in first."}` (and `curl -sI` shows `Strict-Transport-Security`).

## If something does not work

- **"this needs root"**: put `sudo` in front.
- **"the service did not stay up"**: `journalctl -u workflow-node -n 30` says why. A common cause is another program already using port 8100: change it with `sudo workflow-node service install -listen 127.0.0.1:9000` (and the `reverse_proxy` line in Caddy).
- **`status=217/USER`** in the log: the user `workflow-node` does not exist. Run `sudo sh start.sh` again.
- **"do not run this as root"** from `workflow-node user ...`: run it as the service user, as `start.sh admin` does.
- **Logging in over plain `http://` from another machine does nothing**: the session cookie is `Secure`, so the browser drops it over http. Use the `https://` address (Caddy). `http://127.0.0.1:8100` on the same machine works, because browsers treat it as secure.
- **"unable to open database file"**: the data folder belongs to someone else (a test run of `serve` as root, say). `service install` fixes the owner; so does `sudo chown -R workflow-node:workflow-node /var/lib/workflow-node`.
- **"the database is at schema version N, but this workflow-node only knows M"**: the program is older than the database. Update the clone and run `sudo sh start.sh`.
- **Caddy says the new file is not valid and puts the old one back**: look at what `caddy validate --config /etc/caddy/Caddyfile` printed, and fix the block by hand.
- **Caddy cannot get a certificate**: the DNS record does not point at this VPS yet (step 1), or ports 80 and 443 are closed.
- **The page loads without styling**: a proxy that rewrites or caches `/style.css`. Caddy as above does not.
