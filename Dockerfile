# Pixel Startup v2.0 (Go) — production image. Non-root, /app/data volume,
# port 19000, framework graceful SIGTERM. Views/migrations are embedded in
# the binary; frontend/dist (vendored v1 built UI), office art (assets/) and
# the root html pages ride the image. Target arch follows the k8s nodes
# (v1 backend image is linux/amd64 — build with --platform linux/amd64).

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
ENV CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -trimpath -ldflags "-s -w -X main.Version=2.2.10" -o /out/office .

FROM alpine:3.21
# Trivy gate: explicit busybox set upgrade to fixed 1.37.0-r15
# (CVE-2026-140044, busybox httpd info disclosure - HIGH, fixable).
RUN apk add --no-cache ca-certificates tzdata \
    && apk upgrade --no-cache busybox busybox-binsh ssl_client \
    && adduser -D -H -u 1001 pixel
COPY --from=build --chown=pixel:pixel /out/office /app/office
COPY --from=build --chown=pixel:pixel /src/frontend /app/frontend
COPY --from=build --chown=pixel:pixel /src/assets /app/assets
COPY --from=build --chown=pixel:pixel /src/index.html /src/dashboard.html /app/
COPY --from=build --chown=pixel:pixel /src/public /app/public
# v1 uvicorn binds 0.0.0.0 (framework default is 127.0.0.1).
ENV APP_ENV=production SERVER_HOST=0.0.0.0
WORKDIR /app
USER pixel
EXPOSE 19000
# The org store applies its forward-only migrations on first open
# (orgstore.Default -> DB.Migrate, idempotent), so the server boots straight
# into readiness; exec so SIGTERM reaches the framework's graceful shutdown.
CMD ["/app/office"]
