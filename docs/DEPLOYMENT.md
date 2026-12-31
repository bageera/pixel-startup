# Deploying Pixel Office (pixel-startup-go)

Production host: gamma k3s (namespace `pixel-office`, release `pixel-office`).
Ingress: `https://pixel.blacktech.dev` (Traefik websecure + cloudns resolver).
Image follows the org digest-pin discipline: releases ride `ghcr.io` digests;
local dev lanes ride `docker.io/library/pixel-startup-go:<tag>` with
`imagePullPolicy: Never`.

## Lanes

### 1. Helm (canonical)

```bash
# after a GHCR release (image.digest set in values override):
helm upgrade --install pixel-office deploy/pixel-office \
  --namespace pixel-office --create-namespace \
  --set image.repository=ghcr.io/bageera/pixel-startup-go \
  --set image.digest=sha256:<pinned> \
  --set image.pullPolicy=Always
```

Verify: `kubectl -n pixel-office rollout status deploy/pixel-office-backend`
and `curl https://pixel.blacktech.dev/api/v1/version`.

### 2. Local build import (no registry needed — used for 2.2.8b/2.2.9)

```bash
cd /home/bageera/pixel-startup-go-build
docker build --platform linux/amd64 -t pixel-startup-go:2.2.9 .
docker save -o /tmp/px.tar pixel-startup-go:2.2.9
sudo k3s ctr images import /tmp/px.tar
sudo kubectl set image deploy/pixel-backend-go backend-go=docker.io/library/pixel-startup-go:2.2.9 -n pixel-office
sudo kubectl rollout status deploy/pixel-backend-go -n pixel-office
```

Gotchas: the container name is **backend-go** (not pixel-backend-go);
`imagePullPolicy: Never` keeps the local tag in control.

### 3. CI (GHCR on tag v*)

Tag runs `go test ./...` + trivy (fixable HIGH/CRITICAL + secrets) and pushes
`ghcr.io/bageera/pixel-startup-go:<semver>` + `commit-<sha>`. The write
requires repo workflow packages permissions read+write (Settings → Actions).

## Secrets (pre-provisioned, referenced by chart)

| Secret | Feeds |
|---|---|
| `pixel-office-secrets` | PIXEL_API_TOKEN, PIXEL_SESSION_SECRET, PAPERLESS_URL |
| `pixel-provider-keys` | MATTERMOST_* (incl. CHANNELS allowlist), MINIO_*, CHROMA_*, OPENCLAW_GATEWAY_URL/TOKEN/DEFAULT_MODEL |
| `email-creds` | EMAIL_USER/HOST/PORT/PASSWORD, MAIL2_HOST/USER |
| `infra-creds` | RUNDECK_*, ODOO_*, HOMEASSISTANT_URL, GRAFANA_URL, GITHUB_URL, FRESHRSS_URL, CALENDAR_URL |
| `litellm-key` | LITELLM_API_KEY |
| `ssh-key` | GAMMA SSH key for gamma-host exec lane (init-fixed to 0600/1001) |

## Employee grants (capability execution 403s)

Capability execution is gated by employee `authorization_context`. Adding new
capabilities (2.2.9: `email.archive`, `email.classify`) requires re-onboarding
the employee with the expanded grant list (`POST /api/v1/office/onboard`).
Note: re-onboarding REBINDS the employee — the returned `binding_id` is the
one later execute calls must use.

## Post-deploy verification

1. `/api/v1/version` — expect the deployed version.
2. Pod `Running`, rollout history sane.
3. `GET /readyz` 200 (probe path).
4. Office state: employees bound + grants present.
5. Capability smoke: `email.classify` (read-only) then, only with an owner
   go, an `email.archive` on test ids.
