<div align="center">

[English](README.en.md) · [中文](README.md)

<img src="frontend/public/logo-mark.webp" width="88" alt="Axivow">

# Axivow

### Open-source, self-hosted AIDR (AI Detection & Response) for AI agents

**Protect AI agents, skills, MCP integrations, and prompts: AI BOM discovery, skill/MCP security scanning, runtime policy enforcement, AI Gateway DLP, and audit — one Control Plane from development to production.**

Axivow is a unified AI security platform designed to protect agents, skills, MCP integrations, and prompts.

### 🌐 Website · 47s demo: **[axivow.io](https://axivow.io)**

[![GitHub stars](https://img.shields.io/github/stars/UzJu/Axivow?style=social&label=Star)](https://github.com/UzJu/Axivow/stargazers)
[![Release](https://img.shields.io/github/v/release/UzJu/Axivow?color=green)](https://github.com/UzJu/Axivow/releases)
[![License](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.26.11-00ADD8?logo=go&logoColor=white)](go.mod)
[![Node.js](https://img.shields.io/badge/Node.js-%E2%89%A5%2022-339933?logo=node.js&logoColor=white)](frontend/package.json)
[![Docker Compose](https://img.shields.io/badge/Docker%20Compose-v2-2496ED?logo=docker&logoColor=white)](deployments/docker/compose.yaml)
[![Agent](https://img.shields.io/badge/Agent-macOS%20%7C%20Windows%20%7C%20Linux-lightgrey)](#supported-products)

**[30-second overview](#30-second-overview) · [Screenshots](#screenshots) · [Core capabilities](#core-capabilities) · [Quick start](#quick-start) · [Deployment](#deployment) · [Architecture](#architecture) · [Documentation](#documentation) · [FAQ](#faq)**

</div>

## 30-second overview

AI coding agents (Claude Code, Codex, Cursor, …) can read files, run commands, and call MCP tools and skills — but they ship without a unified security boundary. Axivow has three parts:

- **Endpoint agent** — integrates through each product's native hooks/mods, allows or blocks synchronously on the host, and reports events to the Control Plane.
- **Control Plane** — AI BOM discovery, skill/MCP scanning, runtime session replay and alerts, policy, and audit; every console view drills down to raw evidence.
- **AI Security Gateway (optional)** — full request/response DLP for model traffic that passes through the gateway, covering what endpoints cannot see.

```bash
git clone https://github.com/UzJu/Axivow.git axivow && cd axivow
bash scripts/deploy-local.sh   # Docker Engine + Compose v2; then open http://localhost
```

> First login: `admin / 123456` (password change enforced). Unobservable fields are marked unknown; policy delivery, gateway acknowledgement, and endpoint enforcement are recorded separately.

## Demo

![Axivow console demo](docs/product/screenshots/2026-12/axivow-demo.gif)

▶ [47-second product video](https://axivow.io/axivow-intro.mp4) · [Interactive demo](https://axivow.io/#demo) · [Product guide (all screenshots)](docs/product/axivow-product-guide.md)

## Why Axivow

AI agents are taking over development and operations, but agents, skills, MCP, and prompts lack a unified security boundary. Axivow brings discovery, assessment, runtime protection, and governance for these components into one Control Plane while preserving each product's native integration model.

- **Unified Control Plane** — Assets, sessions, events, policies, DLP, and audit share a common domain model. Claude Code is the first supported product; Codex, Cursor, Cline, Kilo Code, OpenClaw, Qoder, WorkBuddy, Hermes, and DeepSeek Harness are also supported.
- **Endpoint and gateway defense in depth** — The endpoint agent collects runtime events and enforces policy; the AI Security Gateway performs full DLP on model requests and responses that pass through it. The console clearly shows what each layer can and cannot see.
- **Honest coverage gaps** — Fields that cannot be observed are marked unknown or unchecked. Policy delivery, gateway acknowledgement, and actual endpoint enforcement are recorded separately; only actual endpoint enforcement is reported as a successful block.
- **Governable assessment pipeline** — Skill static and AI analysis and sandbox evidence (runc or Kata) are bound to content hashes, with human review and audit connected end to end.
- **Self-hosted first** — One Docker Compose command brings up the Control Plane. All service configuration is strictly validated YAML; secrets are referenced only through controlled secret files.

## Screenshots

<table>
<tr>
<td align="center" width="50%"><img src="docs/product/screenshots/2026-12/02-overview.jpg" alt="Security overview" width="420"><br>Security overview</td>
<td align="center" width="50%"><img src="docs/product/screenshots/2026-12/04-assets.jpg" alt="AI agent assets" width="420"><br>AI agent assets (AI BOM)</td>
</tr>
<tr>
<td align="center"><img src="docs/product/screenshots/2026-12/08-runtime-sessions.jpg" alt="Runtime session replay" width="420"><br>Runtime session replay</td>
<td align="center"><img src="docs/product/screenshots/2026-12/09-runtime-alerts.jpg" alt="Runtime alerts" width="420"><br>Runtime alerts</td>
</tr>
<tr>
<td align="center"><img src="docs/product/screenshots/2026-12/18-protection-sensitive-data.jpg" alt="Sensitive-data protection" width="420"><br>Sensitive-data protection</td>
<td align="center"><img src="docs/product/screenshots/2026-12/19-protection-runtime.jpg" alt="Runtime AI triage" width="420"><br>Runtime AI triage</td>
</tr>
<tr>
<td align="center"><img src="docs/product/screenshots/2026-12/10b-data-event-evidence.jpg" alt="Sensitive-data events" width="420"><br>Sensitive-data events</td>
<td align="center"><img src="docs/product/screenshots/2026-12/14-detection-mcp.jpg" alt="MCP security detection" width="420"><br>MCP security detection</td>
</tr>
<tr>
<td align="center"><img src="docs/product/screenshots/2026-12/13-detection-skills.jpg" alt="Skill security detection" width="420"><br>Skill security detection</td>
<td align="center"><img src="docs/product/screenshots/2026-12/21-gateway-apps.jpg" alt="AI Gateway" width="420"><br>AI Security Gateway</td>
</tr>
</table>

More page-level screenshots and descriptions: [Product guide](docs/product/axivow-product-guide.md).

## Core capabilities

| Capability | Description | Console path |
| --- | --- | --- |
| Security overview | AI agent assets, risks, active sessions, assessment tasks, and pending responses, with drill-down on every card | `/overview` |
| AI BOM | Discovery, ownership, and risk governance for endpoints, agent releases, AI agents, skills, MCP servers, and AI models | `/inventory` |
| Runtime security | Session replay, alerts, sensitive-data events, observability, and response actions | `/runtime` |
| Security detection | Skill and MCP detection, static/AI stages, sandbox runtime, and evidence | `/detection` |
| Security protection | Sensitive-data detection, runtime AI triage, and model access control | `/protection` |
| AI Gateway | Model traffic ingress, routing, request records, observability, and usage; optional standalone deployment | `/gateway` |
| System management | Users and roles, OpenAPI keys, system configuration, and audit logs | `/system` |

## Supported products

| Agent product | Integration |
| --- | --- |
| Claude Code | Settings Hooks + Mods plugin |
| Codex | `hooks.json` |
| Cursor | `hooks.json` |
| Cline | File-based hook scripts |
| Kilo Code | Plugin / hook integration |
| OpenClaw | Plugin with version capability negotiation |
| Qoder, WorkBuddy, Hermes | Product adapter |
| DeepSeek Harness | Product adapter |

Per-product and per-event capabilities and verification scope are defined in [agent/README.md](agent/README.md) and the corresponding adapter documentation. Claude Code is the first supported product; the shared policy, asset, and event core is decoupled from specific products through adapters and can extend to other agent products.

## Quick start

### One-command deployment (recommended)

Prerequisites: Docker Engine + Docker Compose v2, `openssl`, and `curl`. On Debian/Ubuntu the script checks for missing dependencies and installs them with apt (including Go 1.26.11 when agents need to be packaged). Use `--no-install-deps` to disable automatic installation, or `--check-deps` to only check.

```bash
git clone https://github.com/UzJu/Axivow.git axivow
cd axivow

bash scripts/deploy-local.sh        # or: make deploy-local
```

The script performs the following automatically:

1. Generates missing secrets (database password and policy signing key); existing files are never overwritten.
2. Builds and starts `web`, `api`, `worker`, and `postgres`.
3. Waits for the API health check and prints the console address.

After startup, open **http://localhost** (port 80). On a fresh data volume, the first login is `admin / 123456`, and you must change the password immediately. For an existing volume, use the existing administrator account.

| Service | Host port | Description |
| --- | --- | --- |
| `web` | `80` → container `8080` | Console entry point (NGINX); the management API is reverse-proxied on the same origin |
| `api` | `9443` | Agent gRPC (per-agent Bearer token authentication) |
| `postgres` | not published | Reachable only on the Compose internal network |
| `gateway` (optional) | `8443` | Present when `compose.gateway.yaml` is layered in |

Stop the deployment (data volumes are preserved):

```bash
bash scripts/deploy-local.sh --down
```

By default the script syncs the latest local build from `agent-releases/` in the repository root (and builds it if no artifacts exist). It also supports `--project NAME`, `--with-agent` (force a full-platform agent rebuild from source), `--with-gateway` (enable optional Gateway), `--with-sandbox` (enable single-host Skill sandbox), `--agent-bundle PATH` (import a prebuilt release bundle), `--agent-version VER`, `--grpc-tls` (TLS terminated at the proxy; the install script generates TLS configuration for agents), and `--secure-cookies` (console accessed over HTTPS). Reuse the same parameters as the initial deployment when updating; see [deployments/docker/README.md](deployments/docker/README.md) for the complete reference.

> The default Compose stack targets local machines or controlled internal networks and uses plaintext HTTP/gRPC. When exposing it externally, TLS must be terminated at the CLB/proxy: use `--grpc-tls --secure-cookies` to generate the corresponding configuration. Certificates and private keys are managed by the CLB/proxy.

### Install the endpoint agent

In the console, go to **AI BOM → Endpoints → Register and install agent**. The drawer lets you choose an organization or department and reads the matching install key, then shows an install command that embeds it:

```bash
curl -fsSL http://localhost/api/v1/install/agent.sh | sudo sh -s -- --install-key <install-key>
```

The default one-command deployment syncs the latest agent artifacts (the local build in `agent-releases/`, or an automatic build when none exist), so the install command works immediately. You can also force a rebuild with `deploy-local.sh --with-agent`, import a release bundle with `--agent-bundle`, or upload a release bundle in the console. Artifacts are public read-only resources; the install key is a reusable enrollment credential and must only be copied from the console to the target machine (or read via hidden prompt), never placed in URLs or environment variables. When passed as `--install-key`/`-InstallKey` it appears in the command line, shell history, and process list; on shared machines use the hidden prompt or `--enrollment-code-file` (0400/0600 file) instead.

> **macOS production builds must be signed with a stable certificate identity**: unsigned ad-hoc artifacts lose Full Disk Access after every upgrade and require the user to re-grant it. See the [deployment and maintenance runbook](docs/operations/production-deployment.md) for certificate generation, rcodesign/macOS self-signed/unsigned packaging, console publishing, and the first-migration authorization steps. The first switch from an older build to a signed build still requires one re-grant; subsequent upgrades signed with the same certificate do not.

### Local development

Prerequisites: Go 1.26.11 and Node.js ≥ 22 (npm). Local development uses fixed ports: Backend HTTP `8080`, Agent gRPC `9444`, and console `8000`.

```bash
make frontend-install        # install frontend dependencies once (npm ci)
make build                   # build agent, backend, worker, and frontend

cd frontend && npm run dev   # dev server at http://localhost:8000; npm start enables Pro mock
go run ./agent/cmd/axivow-agent --config configs/agent.yaml
go run ./backend/cmd/axivow-backend --config configs/backend.yaml
```

## Deployment

- **Local / controlled internal network**: use the one-command script above; the console is at `http://localhost`.
- **Production**: domain → CLB/reverse proxy (HTTPS termination) → `web:80`. For Agent gRPC `9443`, the recommended setup is TLS termination at the proxy with plaintext backhaul and `deploy-local.sh --grpc-tls` (certificates stay at the proxy). If the proxy can only pass TCP through to `9443`, manually enable backend `grpc_tls` in `deployments/docker/backend.yaml` and place certificates in `deployments/docker/secrets/`; the deployment script does not generate that certificate configuration. The security group should allow only the load balancer to reach `80`/`9443`. NGINX forwards `X-Forwarded-Proto`, and the install command uses it to generate `https://<domain>`.
- **Linux secret permissions**: the API/Worker run as distroless nonroot (uid `65532`), so bind-mounted secrets must be owned accordingly:

  ```bash
  chown -R 65532:65532 deployments/docker/secrets
  ```

- **Optional Gateway**: `bash scripts/deploy-local.sh --with-gateway` generates `gateway-control-token`, exports `bundle.pub`, and starts the Gateway alongside the Control Plane. To add it manually:

  ```bash
  docker compose -p axivow -f deployments/docker/compose.yaml \
    -f deployments/docker/compose.gateway.yaml --profile gateway up -d gateway
  ```

  Before starting it manually, prepare `gateway-control-token`, `bundle.pub`, and other secrets as described in the Gateway section of [deployments/docker/README.md](deployments/docker/README.md).
- **Production hardening**: layer [`compose.production.yaml`](deployments/docker/compose.production.yaml) to enable `no-new-privileges` and `cap_drop: ALL` for api/worker, enable `no-new-privileges` for web, and apply unified log rotation. `deploy-local.sh` and `upgrade-control-plane.sh` do not load this file automatically, so keep it explicit after enabling it:

  ```bash
  docker compose -p axivow -f deployments/docker/compose.yaml \
    -f deployments/docker/compose.production.yaml up -d
  ```

- **Backup and upgrade**:

  ```bash
  bash scripts/backup-control-plane.sh     # pg_dump custom format; writes to out/backups by default
  bash scripts/upgrade-control-plane.sh    # back up, rebuild, restart, and check service status
  ```

  Restore with `scripts/restore-control-plane.sh --file <backup>`. Back up `deployments/docker/secrets/`, the `install_state` and `models_config` volumes, and `release_uploads` when console uploads are used, as described in the deployment documentation. `--secure-cookies`/`--grpc-tls`/`--with-sandbox` generate runtime configuration; the upgrade script loads `deployments/docker/compose.runtime.yaml` and detects enabled Gateway / single-host Skill sandbox services. If that file is missing, parameters change, or `Dockerfile.eval` changed, re-run `deploy-local.sh` with the full parameter set used for the initial deployment. The upgrade script does not load a manually layered `compose.production.yaml`. See the [deployment and maintenance runbook](docs/operations/production-deployment.md) for the complete procedure.
- **Untrusted assessment**: Sandbox Manager/Worker run on separate isolated nodes (runc by default, Kata optional) and are not part of the Control Plane Compose stack. See the [Sandbox Runtime operations guide](docs/operations/sandbox-runtime.md).

Before a production release, pin image digests through the release pipeline (backend images must reference digests provided by the release registry). For the complete topology, port boundaries, and secret flow for TLS, backup/rollback, and upgrade acceptance, see the [self-hosted container deployment architecture](docs/architecture/deployment.md).

## Architecture

```text
Endpoint Agent (native service on macOS / Windows / Linux)
  ├─ Per-user helper (localhost loopback HTTP, synchronous hook decisions)
  ├─ Product adapters (Claude Code / Codex / Cursor / …)
  ├─ Local state (encrypted event queue, identity, health snapshot)
  └─ gRPC control plane (event upload, ACK, policy/command delivery)
        │
Backend Control Plane (Go)
  ├─ REST API (browser console)
  ├─ Agent gRPC (registration, event stream, policy distribution, upgrade, sync triage)
  ├─ Worker (asynchronous assessment, triage, cleanup, and other jobs)
  ├─ Gateway (model request/response security proxy, optional)
  └─ PostgreSQL (metadata, events, policies, audit)
        │
Sandbox Manager / Worker (separate isolated nodes)
  ├─ Manager: lifecycle, scheduling, heartbeat reconciliation
  └─ Worker: runc containers or Kata microVMs; no network by default
        │
Web Console (React + Ant Design Pro)
```

Agent and Backend run, build, and release independently, and cooperate only through versioned protocols in `api/`. Axivow services have a single configuration source: strictly validated YAML.

## Project structure

```text
Axivow/
├── agent/          # Endpoint agent: adapters, discovery, runtime, event upload, platform probes
├── backend/        # Control Plane: REST API, Agent gRPC, Worker, Gateway, storage
├── api/            # Versioned protocols: Protobuf/gRPC, OpenAPI, shared event schemas
├── frontend/       # Ant Design Pro 6 console (Umi Max + antd 6)
├── deployments/    # Self-hosted Docker Compose deployment definitions and configuration
├── configs/        # Local development configuration samples
├── docs/           # Product, architecture, design, operations, and frontend documentation
├── scripts/        # Build, packaging, deployment, and verification scripts
└── test/           # Agent-Backend/Gateway/Assessment integration tests
```

Module boundaries and development conventions are defined in [CLAUDE.md](CLAUDE.md), [agent/CLAUDE.md](agent/CLAUDE.md), [backend/CLAUDE.md](backend/CLAUDE.md), and [frontend/CLAUDE.md](frontend/CLAUDE.md).

## Documentation

Most repository documentation is currently written in Chinese; the links below point to the source documents.

| Document | Contents |
| --- | --- |
| [Blog](https://axivow.io/blog/) | Release notes and technical deep dives: AIDR positioning, synchronous hook policy, coverage gaps, gateway DLP, and sandboxing |
| [Documentation index](docs/README.md) | Entry point for product, architecture, design, operations, performance, and planning docs |
| [Product guide](docs/product/axivow-product-guide.md) | Page-by-page feature guide with real console screenshots from 2026-12 |
| [Administrator guide](docs/product/axivow-admin-guide.md) | Task-oriented console operations, endpoint onboarding, detection handling, Gateway, and routine inspection |
| [Product documentation index](docs/product/README.md) | Product guides, operations manual, and public reports |
| [Performance report](docs/product/axivow-performance-report.md) | Capacity stress tests and 24-hour soak results |
| [Self-hosted deployment architecture](docs/architecture/deployment.md) | Topology, image baseline, network, secrets, upgrade, and backup |
| [Deployment and maintenance runbook](docs/operations/production-deployment.md) | First-time deployment, routine updates/backup/restore, agent signing modes (unsigned, macOS self-signed, rcodesign), and macOS FDA authorization |
| [Docker deployment guide](deployments/docker/README.md) | One-command script, ports, CLB topology, agent artifacts, and Gateway |
| [Agent manual acceptance](docs/operations/agent-manual-test.md) | Three-platform installation, permissions, upgrade/uninstall, and probe behavior |
| [Gateway operations](docs/operations/gateway-runbook.md) | Bundle/LKG, credentials, and KEK operations |
| [Sandbox Runtime operations](docs/operations/sandbox-runtime.md) | Node preparation, troubleshooting, upgrade, and scaling |
| [Development workflow](docs/architecture/development-workflow.md) | File ownership, contract-first development, and integration conventions |

## Security notes

- Axivow services take all business configuration from strictly validated YAML; environment variables, `.env`, and Compose `environment:` are reserved for third-party components; real secrets are referenced through controlled secret files, and the repository contains only placeholder examples.
- Do not expose `80` or `9443` directly to the public internet: `80` can be used to forge `X-Forwarded-Proto` and bypass protocol checks, and a plaintext `9443` deployment must terminate TLS at the boundary.
- Fields that the Agent/Probe cannot observe are marked unknown or as coverage gaps. Policy delivery, Gateway acknowledgement, and actual endpoint enforcement are recorded separately; only actual endpoint enforcement is described as a successful block.
- Skills, prompts, agent names, tool arguments, and event bodies are treated as untrusted content. Untrusted code runs only in a sandbox with isolation, resource limits, and cleanup mechanisms.

## FAQ

<details>
<summary><b>Port already in use at startup</b></summary>

`deploy-local.sh` checks `80` and `9443` before building. Stop the container that holds the port. If it belongs to another Compose project, use `--project NAME` to assign a separate project name.

</details>

<details>
<summary><b>Login fails / password forgotten</b></summary>

On a fresh data volume, the first login is `admin / 123456`, and you must change the password immediately. For an existing volume, use the existing administrator account. Five consecutive failures trigger login rate limiting (a 10-minute window with a 15-minute lockout). Wait for the window to end or ask another administrator to help; do not edit the password directly in the database.

</details>

<details>
<summary><b>Console says no agent artifacts have been published</b></summary>

Re-running `bash scripts/deploy-local.sh` syncs the latest build from `agent-releases/` in the repository root by default. Use `--with-agent` to force a full-platform rebuild from source, `--agent-bundle PATH` to import a release bundle, or upload a release bundle in the console. Artifacts with the same version/os/arch replace older entries.

</details>

<details>
<summary><b>API fails to start on Linux with a secret read error</b></summary>

The API/Worker run as uid `65532`, and bind mounts preserve host ownership:

```bash
sudo chown -R 65532:65532 deployments/docker/secrets
sudo chmod 600 deployments/docker/secrets/postgres-password deployments/docker/secrets/policy-signing-key.pem
```

</details>

<details>
<summary><b>How to confirm service status after the deployment script finishes</b></summary>

The script waits for the API via `http://localhost/api/v1/health` and checks that all four containers (`api`, `worker`, `web`, and `postgres`) are running. If any service restarts repeatedly, the script fails and points to the logs. A healthy endpoint means only that the API process is alive; database and agent connectivity still need to be verified according to the deployment documentation. For routine troubleshooting, use `docker compose -p axivow ps` and `docker compose -p axivow logs -f api worker`.

</details>

<details>
<summary><b>Gateway <code>/readyz</code> keeps returning 503 after startup</b></summary>

The Gateway needs to pull a signed Bundle from the Backend. Check that `deployments/docker/secrets/gateway-control-token` matches the Backend's `gateway.token_file`, that `bundle.pub` was exported from `policy-signing-key.pem`, and that the Backend has published the policy. A missing Bundle means the Gateway is not ready.

</details>

## Tech stack

### Frontend (Console)
- React 19 + TypeScript
- Ant Design Pro 6 / Umi Max 4 (`@umijs/max`)
- Ant Design 6 + ProComponents 3 + Ant Design X 2
- TanStack Query 5
- Tailwind CSS 4
- React Bits (GridScan visual component, ported source; see [THIRD_PARTY_NOTICES](frontend/THIRD_PARTY_NOTICES.md))
- d3, @xyflow/react, and @ant-design/plots (charts, relationship graphs, and topology)
- Biome, Vitest, and Playwright (linting, unit tests, and end-to-end tests)

### Backend and data
- Go 1.26.11: gRPC/Protobuf, pgx/v5, goose, tree-sitter
- PostgreSQL 18
- Docker Engine + Compose v2
- Nginx Unprivileged (console static assets and reverse proxy)

### Endpoint agent
- Native Go service (macOS / Windows / Linux)

## Contributing

- If Axivow helps you, please **star the repository** so more teams can find it.
- Questions or feature ideas: open an Issue. Report vulnerabilities privately via [SECURITY.md](.github/SECURITY.md).
- Before contributing, read [CONTRIBUTING.md](CONTRIBUTING.md) and the [development workflow](docs/architecture/development-workflow.md).

## License

Axivow is released under the [MIT](LICENSE) License (© 2026 Axivow). `frontend/src/components/GridScan/` is ported from React Bits and separately licensed under the MIT + Commons Clause License Condition v1.0 (Copyright (c) 2026 David Haz). See [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) for third-party sources and licenses.
