# Provider sidecar image.
#
# Build context is sidecar/:
#
#   docker build -f sidecar/Dockerfile sidecar
#
# Ships zero pre-bundled extensions. Operators configure manifests in the admin
# panel and the API pushes them to POST /registry/sync at runtime.

# --- dependencies ----------------------------------------------------------
# A separate stage so `npm ci` is cached across source edits. `--omit=dev`
# keeps runtime dependencies minimal (only cheerio). `npm ci` obeys
# package-lock.json strictly.
FROM node:24-alpine AS deps
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --omit=dev

# --- runtime ---------------------------------------------------------------
FROM node:24-alpine

# ca-certificates is required for outbound HTTPS requests to configured
# manifests, addons, and media origins.
RUN apk add --no-cache ca-certificates tzdata

# Unprivileged account with a fixed uid (10002; 10001 belongs to the Go API).
# -H keeps BusyBox from creating a home directory.
RUN adduser -D -u 10002 -H -h /app gmv

WORKDIR /app

COPY --from=deps /app/node_modules ./node_modules
COPY package.json ./package.json
COPY src ./src
# Automated check scripts copied so CI or an operator can verify SSRF guard,
# globals fence, registry sync, adapter, and NDJSON streaming inside the image.
COPY *-check.mjs ./

# /app must be writable by uid 10002: at startup the sidecar writes
# ./config.json, and every panel sync writes bundles into /app/registry/gen-<n>/.
# Do not set `read_only: true` for this service without writable mounts for
# /app/config.json and /app/registry.
RUN mkdir -p /app/registry && chown -R gmv:gmv /app && chmod -R u+rwX,go-w /app

USER 10002:10002

ENV PROVIDER_PORT=8090
# Every connection resolves its host with getaddrinfo, and libuv runs those on at most
# half of this pool. With the default of 4, two unresponsive domains stall all lookups.
ENV UV_THREADPOOL_SIZE=64
EXPOSE 8090

STOPSIGNAL SIGTERM

# The Permission Model denies extensions child processes, worker threads, native addons
# and files outside /app; src/isolation.js refuses to start without it. Keep the flags in
# step with "start" in package.json (guard-check.mjs compares them).
CMD ["node", "--permission", "--allow-fs-read=/app", "--allow-fs-write=/app/registry", "--allow-fs-write=/app/config.json*", "src/server.js"]
