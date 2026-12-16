#!/bin/bash
# One-shot fresh start of the pixel-startup docker stack (pixelnet).
set -euo pipefail
cd "$(dirname "$0")/.."

docker rm -f pixel-startup pixel-mail pixel-minio 2>/dev/null || true
docker network inspect pixelnet >/dev/null 2>&1 || docker network create pixelnet

# Mail leg: greenmail with the seeded office accounts (same config as before).
docker run -d --name pixel-mail --network pixelnet \
  -e "JAVA_OPTS=-Dgreenmail.users=owner@pixelstartup.local:changeme2026,investments@pixelstartup.local:changeme2026,operations@pixelstartup.local:changeme2026,accounts@pixelstartup.local:changeme2026,contact@pixelstartup.local:changeme2026,helpdesk@pixelstartup.local:changeme2026,notify@pixelstartup.local:changeme2026,notification@pixelstartup.local:changeme2026,openproject@pixelstartup.local:changeme2026,filtering@pixelstartup.local:changeme2026 -Dgreenmail.setup.test.all -Dgreenmail.hostname=0.0.0.0 -Dgreenmail.tls.keystore.file=/home/greenmail/greenmail.p12 -Dgreenmail.tls.keystore.password=changeit -Dgreenmail.auth.disabled" \
  greenmail/standalone:2.1.2

# Object store: same root creds + same named volume (data survives the restart).
docker run -d --name pixel-minio --network pixelnet \
  -p 9000:9000 -p 9001:9001 \
  -v pixel-minio-data:/bitnami/minio/data \
  -e MINIO_ROOT_USER=minioadmin -e MINIO_ROOT_PASSWORD=minioadmin \
  -e MINIO_SERVER_CONSOLE_ADDRESS=:9001 \
  bitnamilegacy/minio:latest

# Office: current image, .env injected (owner password + session secret apply).
docker run -d --name pixel-startup --network pixelnet \
  -p 19000:19000 \
  --env-file .env \
  pixel-startup:latest

sleep 8
docker ps --filter name=pixel- --format '{{.Names}}\t{{.Status}}'
