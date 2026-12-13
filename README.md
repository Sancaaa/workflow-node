# workflow-node (was `factory-node`)

A small web panel to manage, run and watch **GitHub Actions** workflows and secrets for your apps: one card per app, pinned buttons ("Test", "Deploy staging", ...), links to what GitHub did, and (planned in [OD-50](../decisions.md) / [Plan 07](../plans/07-workflow-node.md) and [OD-56 to OD-61](../decisions.md)) a visual workflow canvas compiling typed IR JSON into `.github/workflows/*.yml` via Pull Requests plus an OpenBao KV v2 secret bridge. GitHub stays the engine and the store; `workflow-node` (was `factory-node`, renamed in FN-R) runs as one Go binary backed by SQLite as a systemd service on the VPS behind Caddy at `https://workflow.sanca.site` (`https://workflow.example.com` in the docs).

It is built in milestones. **FN0** is the foundation (the service, the database with its migration runner, the Caddy block). **FN1** adds the login: users with three roles, a mandatory authenticator app (TOTP) and History. **FN2** reads GitHub: accounts with write-only tokens, apps, the Overview with each app's latest runs, and an App page with the last 20 runs. **FN3** adds the buttons: an admin fixes a workflow, a ref and its inputs; an operator presses it after a confirm dialog that shows the exact API call; the tool finds the run it started and shows it live on the card. **FN4** adds releases: the App page lists them (notes, files, SHA-256), the Overview card shows the latest one, a "Release" preset in the button editor makes the release button, and a viewer downloads a file straight from GitHub (the server only redirects to GitHub's short-lived address). **FN5–FN6** add the Security summary and Secret inventory; **FN7–FN9** add failed-job error annotations, environment versions, and `Sancaaa/pipelines` compliance + the security gate; **FN9b** removes FN8's commit trail; **FN-R** completes the rename from `factory-node` and legacy VPS migration. Next under **OD-56 to OD-61**: **FN10–FN15** (GitHub App, webhooks, SSE, scoped RBAC, Global Freeze, Svelte 5 SPA, OpenBao secret bridge, Workflow IR Canvas + PR escalation, and DevOps QoL).

- Plan and milestones: [docs/roadmap.md](docs/roadmap.md) and [../plans/07-workflow-node.md](../plans/07-workflow-node.md)
- Installing on the VPS (and migrating from `factory-node`): [docs/deploy.md](docs/deploy.md)
- What an app repository must do for its buttons to work (a `request_id` input used in `run-name:`, a `concurrency:` group, image labels), with a complete `deploy.yml`: [docs/conventions.md](docs/conventions.md)

## Run it locally

```powershell
go run ./cmd/workflow-node serve -data ./data
```

Make the first admin once (it asks for a password twice), in the same `data` folder:

```powershell
go run ./cmd/workflow-node user create --admin -data ./data alice
```

Then open <http://127.0.0.1:8100>, log in, and set up an authenticator app with the Base32 key shown (the first login). The session cookie is `Secure`; browsers keep it for `127.0.0.1` over plain http, so this works locally. The `data` folder (the database) is made on the first start and is ignored by git. Stop the server with Ctrl+C. A lost authenticator: `go run ./cmd/workflow-node user totp-reset -data ./data alice`.

To see GitHub in it, log in as the admin, open **Settings**, add the GitHub account, set its fine-grained token (how to make it: [docs/deploy.md](docs/deploy.md), step 5) and add an app as `owner/repo`. The token is written to `data/secrets/github-<login>.token` and is never shown again or stored in the database. The Apps page and the App page refresh every 10 seconds while the tab is visible (every 3 seconds while a button's run is not finished). To make a button, open the app's page as an admin and press **Add button**; the repository needs the workflow described in [docs/conventions.md](docs/conventions.md).

```powershell
go test -race ./...
```

## Commands

```
workflow-node serve [-data DIR] [-listen ADDR]
workflow-node service install [-listen ADDR]     (Linux, root)
workflow-node service uninstall
workflow-node user create --admin [-data DIR] NAME   (asks for the password)
workflow-node user totp-reset [-data DIR] NAME
workflow-node version
```

## CI/CD Auto-Deploy (`start.sh deploy-wrapper`)

GitHub Actions (`.github/workflows/release.yml` → `deploy.yml`) builds `workflow-node-linux-amd64` on `v*.*.*` tags, uploads the binary + `SHA256SUMS` to the VPS via SSH as a restricted `deployer` user, and invokes `/usr/local/sbin/deploy-service` for SHA-256 verification, atomic swap, systemd restart, healthcheck, and automatic rollback.

1. Ensure the initial systemd service (`workflow-node.service`) is already installed (`sudo sh start.sh`).
2. Install the root-owned deploy wrapper from [scripts/deploy-service.sh](scripts/deploy-service.sh):
   ```sh
   sudo sh start.sh deploy-wrapper
   ```
3. Create the restricted `deployer` user on the VPS (once, shared with `infra-node`) with SSH key auth and allow only the wrapper in `/etc/sudoers.d/deployer`:
   ```sh
   sudo useradd --create-home --shell /bin/bash deployer
   sudo passwd -l deployer
   # Add your CI public key to /home/deployer/.ssh/authorized_keys (0600)
   echo 'deployer ALL=(root) NOPASSWD: /usr/local/sbin/deploy-service *' | sudo tee /etc/sudoers.d/deployer
   sudo chmod 0440 /etc/sudoers.d/deployer && sudo visudo -cf /etc/sudoers.d/deployer
   ```
4. Set GitHub Secrets (`VPS_HOST`, `VPS_PORT`, `VPS_USER=deployer`, `HEALTH_PORT=8100`, `VPS_SSH_KEY`, `VPS_KNOWN_HOSTS`). Never allow `deployer` to overwrite `/usr/local/sbin/deploy-service`; only a human sudo admin should run `sudo sh start.sh deploy-wrapper`.
