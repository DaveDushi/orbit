# Fork: the Go server image (first built in S2c, 2026-12-07; Dockerfile since the Go cutover, S10). Build:
# orbit-deploy image <id> <commit> (git archive of the commit, --build-arg ORBIT_BUILD_REVISION=<full sha>, tag orbit:<sha>).
ARG ORBIT_BUILD_REVISION=container
# The Orbit server image.
# The web and Go stages run on the build machine; Go cross-compiles for TARGETARCH, so an arm64 image needs no arm host.
FROM --platform=$BUILDPLATFORM oven/bun:1.4.4-alpine AS web
WORKDIR /src
COPY package.json bun.lock bunfig.toml ./
COPY apps/web/package.json apps/web/
COPY apps/mobile/package.json apps/mobile/
COPY packages/api/package.json packages/api/
COPY packages/editor/package.json packages/editor/
COPY packages/database/package.json packages/database/
RUN bun install --frozen-lockfile --filter web
COPY packages/api/ packages/api/
COPY packages/editor/ packages/editor/
COPY packages/database/ packages/database/
COPY apps/web/ apps/web/
# Fork: the catalog of the team agent's cards, shared with the sidecar (apps/agent).
COPY apps/agent/src/ui-catalog.ts apps/agent/src/
WORKDIR /src/apps/web
ARG ORBIT_BUILD_REVISION
RUN ORBIT_BUILD_REVISION=${ORBIT_BUILD_REVISION} bun run build

# The Go version of go.mod, newest patch release (security fixes). 1.27.5 has no Alpine 3.23 image; the
# binary is static, so the build stage's Alpine does not matter. The module download is its own layer: it changes only with go.mod and go.sum.
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine3.24 AS server
WORKDIR /src
COPY go.mod go.sum ./
COPY server/third_party/ server/third_party/
RUN go mod download
COPY server/ server/
# The files that the Go packages outside server/ embed.
COPY apps/server/migrations/ apps/server/migrations/
COPY packages/api/embed.go packages/api/
COPY packages/api/src/generated/openapi.json packages/api/src/generated/
COPY apps/web/embed.go apps/web/embed_none.go apps/web/
COPY --from=web /src/apps/web/dist/ apps/web/dist/
# Fork: the version is main.version (server/cmd/orbit/main.go, = apps/web/package.json); the revision must match the web build's orbit-build.json.
ARG ORBIT_BUILD_REVISION TARGETOS TARGETARCH
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -tags webdist \
      -ldflags "-s -w -X main.revision=$ORBIT_BUILD_REVISION" -o /orbit ./server/cmd/orbit

FROM alpine:3.23
RUN apk add --no-cache bash ca-certificates tzdata postgresql-client sqlite \
    && mkdir -p /var/lib/orbit /var/backups/orbit \
    && chown -R 65532:65532 /var/lib/orbit /var/backups/orbit
COPY --from=server /orbit /orbit
# No ORBIT_TRUSTED_PROXIES default: production refuses to start until it lists the reverse proxy addresses.
# The HEALTHCHECK works without it: the health probes answer over plain HTTP.
ENV ORBIT_ENV=production \
    ORBIT_BIND=0.0.0.0 \
    ORBIT_DATABASE_PATH=/var/lib/orbit/orbit.sqlite \
    ORBIT_ATTACHMENTS_PATH=/var/lib/orbit/attachments \
    ORBIT_BACKUPS_PATH=/var/backups/orbit
USER 65532:65532
VOLUME ["/var/lib/orbit", "/var/backups/orbit"]
# Fork: no 2525, the fork's server has no mail (SMTP listener off).
EXPOSE 8080
HEALTHCHECK --interval=5s --timeout=3s --start-period=5s --retries=10 CMD ["/orbit", "healthcheck"]
ENTRYPOINT ["/orbit"]
CMD ["serve"]
