# Pixel Office — Digital Business Continuity Plan (BCP)

**Version:** 1.0 | **Date:** 2026-12-27 | **Owner:** Jb | **Prepared by:** Charon
**Status context:** Pixel Office is **pre-live / seed stage** ("still working to bring it live"): single Go backend pod (`pixel-startup-go:2.0.0`), dormant since Dec-14 (last delegation), real employees = 6 OpenClaw agents with verified bindings. Continuity posture must match maturity: protect the **seed data and the bring-live momentum**, add redundancy only as the office takes on real work.

---

## 1. Service Definition & Criticality

| Item | Value |
|---|---|
| Service | Pixel Office digital business platform (pixel.blacktech.dev) |
| Runtime | Single pod `pixel-backend-go` on gamma k3s, ns `pixel-office`, port 19000 |
| Critical data | `pixel_startup.sqlite3` (~200KB, 17 tables), `crm.db` (~479KB, 13 tables), config JSONs — on PVC `pixel-office-data` (1Gi, local-path, **bound to gamma**) |
| Criticality tier (today) | **T3 pilot** — data integrity HIGH (irreplaceable seed/CRM data), availability MEDIUM (no live business flow yet) |
| Tier at live ops | Upgrade to **T2** when first delegated business tasks run daily |

## 2. Dependencies (failure → effect)

| Dependency | Role | Failure effect |
|---|---|---|
| gamma host + UPS | Runs everything (k3s, PV, gateway) | **Total outage** — observed 16h dark window Dec-26→27 |
| OpenClaw gateway | Binding verification, delegation execution | Delegation/capability exec fails; office can't act |
| LiteLLM (wakanda) | AI provider (`/api/ai/*`) | Advisory/chat features fail |
| rustfs S3 (wakanda docker :9000) | Backup target | Backups fail (data survives; risk accrues slowly) |
| Mattermost | Comms provider + incident channel | Notification path degraded |
| Traefik edge (gamma :241 / LB .241) | Ingress pixel.blacktech.dev | External reach lost |

## 3. Risk Register (evidence-dated)

| # | Risk | Evidence | Severity |
|---|---|---|---|
| R1 | **Host power instability** — single-node gamma lost to freeze series | 6 boots/36h; 2-min boot lifetimes; 16h dark window Dec-26 21:51Z→Dec-27 14:06Z; empty pstore/clean journals = power-loss signature; UPS battery documented bad Dec-5, unfixed | **High** |
| R2 | **Backups are gamma-coupled** — daily 08:30Z + weekly Sun 09:00Z cron runs ON gamma; no catch-up after missed window | **Both missed today** (freeze window covered 08:30Z+09:00Z Sunday). Last good: daily Dec-26 08:30Z, weekly Dec-20 | High (data) / resolved per-incident |
| R3 | **PV tied to one node + reclaim `Delete`** | `pixel-office-data` local-path on gamma; PV reclaim policy Delete — deleted PVC = zero-copy data loss | High |
| R4 | Small RPO granularity — SQLite only snapshotted daily | No WAL shipping/task-journal between snapshots | Medium (dormant) → High (live) |
| R5 | **No rollback anchor** — image reports `0.0.0+local`, no version metadata | `GET /api/v1/version` | Medium |
| R6 | Drift/entropy in the stack | `pixel-legacy-node` svc: endpoints <none>; 2 routes 404 on Go backend; stored runbook (charon pixel-office-api skill) describes dead Python/Node architecture | Medium |
| R7 | Restore path never exercised | No recorded restore drill of `.mdr`/raw SQLite → pod | Medium |
| R8 | Dormancy masks outages | No real work since Dec-14 — failures wouldn't be noticed by business signals | Low-Medium |

## 4. Objectives — RPO / RTO by phase

| Phase | Trigger | RPO (max data loss) | RTO (max downtime) |
|---|---|---|---|
| **P0 — pilot (now)** | | ≤ 24h (daily snapshot + catch-up after outage) | ≤ 4h manual restore |
| **P1 — live ops** | ≥ 1 real delegated task/day | ≤ 1h (add task-journal/WAL export to rustfs between snapshots) | ≤ 30min scripted redeploy+restore |
| **P2 — scaled** | multi-employee live workloads | ≤ 5min | ≤ 15min multi-node HA |

## 5. Continuity Strategies

**Prevent (highest leverage, owner-gated):**
- Fix gamma UPS/power (R1) — this single fix removes the dominant loss driver. Then enable pstore/kdump crash capture so future freezes leave evidence.
- Migrate k3s/docker LVs off USB `sda` (carry-over exposure from Dec storage incident).

**Prepare (charon-executable):**
- **B1 — Backup catch-up after outages:** post-boot stale-check; any missed daily/weekly re-runs automatically. Until scripted: charon heartbeat checks rustfs backup freshness (<26h) and re-runs the script (`/home/bageera/pixel-office-backups/pixel-office-backup.sh`, `--weekly` for MDR3) after any gamma outage.
- **B2 — PVC reclaim `Retain`:** patch both `pixel-office-data` and `pixel-data` reclaim policies.
- **B3 — Restore drill (quarterly):** restore latest `.mdr` snapshot into a scratch namespace pod, run smoke (`/healthz`, `/api/v1/auth/check`, office state), record time achieved vs RTO.
- **B4 — Version anchor:** require a real version string in the Go build (`-ldflags "-X main.version=..."`) at next deploy; pin image digest in manifests.
- **B5 — Runbook:** recovery sequence (§6) kept beside the manifests (k3s-manifests repo) + updated pixel-office-api skill (Go architecture).
- **B6 — Cleanup:** delete endpoint-less `pixel-legacy-node` svc; log route drift (2× 404).

**Respond (degraded modes):**
- Gamma down → office tasks queue (no dispatcher); business keeps moving via direct OpenClaw delegation in sessions (manual mode), noting tasks in Mattermost `nocturnalbusiness`.
- Gateway down but host up → capability exec fails; onboard/binding state survives in SQLite — nothing lost, retry on gateway return.
- Restore-from-backup mode → scratch-namespace bring-up while primary diagnosis continues; DNS flip only when smoke passes.

## 6. Recovery Runbook (outline — expand into full runbook during P1)

1. Reclaim environment: confirm host boot, k3s Ready, `kubectl get pods -n pixel-office`.
2. Verify PV/PVC survived (local-path hostPath `/var/lib/rancher/...`); if PVC lost → B2 Retain copy or rustfs restore.
3. Redeploy: manifests repo (`/home/bageera/k3s-manifests` on wakanda clone → apply to gamma) — image digest pinned per B4.
4. Restore data if needed: latest `openclaw-memory/pixel-office/backups/YYYY/MM/*.mdr` → unpack (mdrc) → raw SQLite → `kubectl cp` into pod `/app/data/` → `chown` fix.
5. Smoke: `/healthz` (in + external), `/api/v1/auth/check`, `office/state` roster binding_verified=true, one capability dry-run.
6. Catch-up backup immediately after restore (B1) so recovery point is re-anchored.
7. Announce recovery + outage summary to Mattermost; log incident in daily memory.

## 7. Testing & Maintenance Schedule

| Test | Frequency | Next |
|---|---|---|
| Backup freshness alarm (<26h) | heartbeat, automatic | standing |
| Backup catch-up run | after every gamma outage | as-occur |
| Restore drill (B3) | quarterly | ~Mar 2027 (first: P0, this month) |
| BCP review / tier re-assessment | when office goes live + semiannual | at live-ops cutover |

## 8. Roles

- **Owner (Jb):** power/UPS fixes (R1), tier changes, P1/P2 cutover approvals.
- **Charon:** heartbeat alarms, catch-up backups, drift cleanup, drill execution, plan updates.
- **Wardog (when staffed):** external probe `pixel.blacktech.dev/healthz` + gateway reachability alerts.

## 9. Immediate P0 Actions

1. Backup catch-up (daily + weekly) — pending owner go-ahead. The Dec-27 freeze window missed both scheduled backup runs (daily 08:30Z, weekly 09:00Z); the §5 B1 catch-up procedure covers re-running them after any gamma outage.
2. Patch PVCs to reclaim `Retain` (B2) — pending owner nod (state change).
3. Owner: UPS/power remediation on gamma (R1).
4. Delete dead `pixel-legacy-node` service (B6) — pending owner nod.
5. Restore drill #1 within 30 days (B3).
