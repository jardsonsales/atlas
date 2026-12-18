---
name: atlas-app
description: Prepare an application and its deploy pipeline for a server managed by Atlas (terminal Domain Control Plane). Use when making an app Atlas-ready (PORT/.env contract, loopback binding, .env.example), adding .atlas.json metadata, choosing between reverse proxy and PHP/static models, or writing a deploy pipeline that detects the first deploy and ends with atlas --restart.
---

# Atlas-ready application

You are the agent responsible for **one application**. Atlas owns the whole server side:
web server, ports, vhosts, TLS, systemd units, certificates and databases. Your job is to
leave the app **ready to be wired** and to write a deploy pipeline that respects the contract
below.

Applicability: the target server runs Atlas (`command -v atlas` succeeds there). The domain is
the app's folder name under `/var/www/<domain>` — folder name == domain name.

## 1. Scope — never leave the app folder

This is a hard boundary, not a suggestion:

- On the server, read/write **only inside `/var/www/<domain>/`**. Never touch `/etc`, `/var/run`,
  systemd directories, other domains' folders, or any system path.
- **Never configure the VPS.** Do not install or configure nginx/Apache/certbot/databases, do not
  write vhosts, do not run `systemctl` (use `atlas --restart` instead), do not create users, cron
  jobs or global packages for server wiring. Atlas does all of it.
- **Never install or operate a database.** Do not install, configure or manage a database
  server. The app only **relies on the existence of one**, using the connection configured
  in `.env` (e.g. `DATABASE_URL`). Running the app's own schema migrations during a deploy
  is still part of the workflow (§4).
- The app **waits for a state and trusts the configuration**: the operator authors the real
  `.env`, Atlas installs the unit and assigns the port. If the expected state is missing
  (no `.env`, no unit, restart failed), **stop and report** — never try to create, fix or
  work around server configuration yourself.
- Never generate, overwrite or commit the real `.env` (see §3).

## 2. Runtime contract (reverse proxy models)

Traffic flows: `Internet → nginx/Apache (80/443) → http://127.0.0.1:<PORT> → your binary`.

- The app is a **long-running HTTP server** that reads `PORT` from its environment / `.env`
  (e.g. `godotenv`, `dotenv`, `os.environ`) and binds to **`127.0.0.1:<PORT>`** — never
  `0.0.0.0` and never a hardcoded port. The web server is the only public listener.
- Atlas auto-assigns the operation port (starting at `4000`) and writes it to
  `/var/www/<domain>/.env` as `PORT=<port>`. It creates the file with just that line when
  missing and otherwise **only touches the `PORT` key**; every other entry and comment is
  preserved. Treat `PORT` as the single source of truth for the listening port.
- The binary is the systemd entry point (`ExecStart`). Ship it **relative to the domain root**
  (e.g. `bin/<app>`) or as an absolute path; Atlas resolves it to an absolute `ExecStart`
  (no shell). The unit's `EnvironmentFile` defaults to the domain `.env`, so `PORT` and the
  rest of the configuration reach the process.
- Atlas forwards `Host`, `X-Real-IP`, `X-Forwarded-Proto`, `X-Forwarded-For` and supports
  WebSocket upgrades. A standard HTTP server needs no extra proxy config. Only trust
  `X-Forwarded-*` when the operator enables the "Behind a proxy" option in Atlas.

## 3. Files to deliver

```
/var/www/<domain>/            # folder name == domain name (hostname-safe)
├── .env.example              # committed template of the runtime config  (you provide)
├── .env                      # real runtime config, incl. PORT            (human writes it)
├── .atlas.json               # optional metadata                          (you may provide)
├── bin/<app>                 # entry point binary (reverse proxy models)
└── public/                   # document root (static / PHP models)
```

- Folder name must be **hostname-safe**: labels of `[A-Za-z0-9]` separated by `.` or `-`,
  max 253 chars. No `/`, spaces or `..` (Atlas rejects path traversal).
- **`.env.example`** documents every variable, including `PORT`. Commit it; keep `.env` in
  `.gitignore`. The **real `.env` is authored by a human (DevOps)** on the server — never by
  you, never by the pipeline. An auto-written file would hide required configuration and leak
  secrets.

  ```dotenv
  # Assigned by Atlas (reverse proxy models) — the app MUST bind to this port.
  PORT=4001

  # Application configuration
  APP_ENV=production
  DATABASE_URL=postgres://user:pass@localhost:5432/app
  ```

- **`.atlas.json`** (optional) — all fields optional; defaults are inferred when absent:

  ```json
  {
    "description": "Short human-readable description of the app",
    "environment": "production",
    "status": "ACTIVE"
  }
  ```

  `status` is one of `ACTIVE`, `MAINTENANCE`, `INACTIVE`. Marker files in the domain folder
  override it: `.maintenance` → `MAINTENANCE`, `.disabled` → `INACTIVE`.

## 4. Deploy pipeline

**Before writing the pipeline, ask how artifacts will be delivered to production.** The
delivery mechanism is the programmer/DevOps's decision — never assume one. Ask, for example:
"How will the CI/CD send the files to the server — rsync/scp directly from the workflow, a git
pull on the server, a webhook that triggers the deploy, or something else?" The rules below
apply regardless of the answer.

Detect the first deploy by checking for `/var/www/<domain>/.env` — **absent means first deploy**:

- **First deploy (`.env` missing):** ship **only the essential artifacts** — the entry point
  (reverse proxy) or the app files such as `public/` (PHP/static), plus `.env.example` — then
  stop and wait for the operator to provision the domain in the Atlas TUI and author the real
  `.env`. Do **not** run migrations, seeders, cache warmups or anything that needs real
  configuration.
- **Subsequent deploys (`.env` exists):** run the full workflow (dependencies, build,
  migrations, asset compilation) and finish with the restart below.

The snippet below is **an example, not a literal requirement** — adapt it to your pipeline's
language and structure. What is mandatory is the behavior: detect the first deploy via the
missing `.env`, ship only the essentials in that case, and end every later deploy with
`atlas --restart <domain>`.

```sh
DOMAIN="<domain>"   # the app's folder name under /var/www

if [ -f "/var/www/${DOMAIN}/.env" ]; then
  # Configured: full workflow.
  # ... install deps, build, migrate, compile assets ...
  atlas --restart "${DOMAIN}"
else
  # First deploy: ship essential artifacts + .env.example only, then stop.
  :
fi
```

Restart rules:

- Every (re-)deploy of a reverse-proxy app ends with **`atlas --restart <domain>`** (run as
  root). The running process keeps serving the old binary until restarted.
- **Never call `systemctl` yourself** — Atlas owns the unit.
- `atlas --restart` restarts only the backend unit (vhost, TLS and `.env` untouched), prints
  the step result and **exits non-zero on failure**, so the pipeline aborts when the service
  does not come back up.
- A domain without an installed unit (e.g. PHP-FPM socket models) reports the restart as
  **skipped**, not failed — safe to call for any domain.

## 5. Static / PHP apps

For **PHP-FPM socket** and **mod_php / static** models there is no binary and no systemd unit:

- Put the document root in `public/` with `index.php` (socket/PHP) and/or `index.html` (static).
- The PHP-FPM socket model targets `unix:/var/run/php/php<version>-fpm.sock`.
- The deploy workflow (§4) applies here too: PHP apps often have dependency, build and
  migration steps that need real configuration. First deploy ships only the app files +
  `.env.example`; later deploys run the full workflow.
- `atlas --restart` is a harmless no-op (reported as skipped).

## 6. Done when — verify before reporting ready

Reverse proxy apps:

- [ ] Binary reads `PORT` from environment/`.env` and binds to `127.0.0.1:$PORT`
      (prove it: run with `PORT=4999` and `curl -sf http://127.0.0.1:4999/` responds;
      confirm nothing listens on `0.0.0.0`).
- [ ] `.env.example` is committed and documents every variable the app reads, including `PORT`.
- [ ] `.env` is gitignored; no script, pipeline step or committed file generates the real `.env`.
- [ ] Entry point path is relative to the domain root (e.g. `bin/<app>`) or absolute, and the
      binary is executable.
- [ ] Pipeline detects the first deploy via missing `.env` and ships only entry point +
      `.env.example` in that case.
- [ ] Every subsequent deploy ends with `atlas --restart <domain>`; no direct `systemctl`,
      vhost, certbot or `/etc` writes anywhere in the pipeline.

Static / PHP apps:

- [ ] `public/` contains the entry file (`index.php` / `index.html`).
- [ ] If the app needs runtime configuration: `.env.example` is committed, and the pipeline
      detects the first deploy via missing `.env`, shipping only the app files + `.env.example`
      in that case (no migrations or builds that need real configuration).
- [ ] No pipeline step configures the web server, PHP-FPM or TLS.
