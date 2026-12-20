# Build stage: compile Go binary with CGO for SQLite
FROM golang:1.27-alpine AS builder

RUN apk add --no-cache gcc musl-dev

WORKDIR /app

# Dependencies first, as their own cached layer, and verified.
#
# `go mod download` + `go mod verify` replaces the `go mod tidy` this used to
# run, which was the wrong tool in a build:
#
#   - tidy *rewrites* go.mod/go.sum to match whatever the source happens to
#     import. Inside a container that is a no-op at best, and at worst it
#     silently repairs a go.sum that was wrong, so the image builds from
#     dependencies nobody audited.
#   - It needs network write access to the module files, and it hides the
#     actual failure mode we want: a go.sum that does not match go.mod should
#     fail the build, not be quietly fixed.
#
# `go mod verify` re-hashes every module in the cache against go.sum, so a
# corrupted or substituted download fails here rather than at runtime. And
# `-mod=readonly` (the default since Go 1.16, stated explicitly here so a
# stray GOFLAGS in a base image cannot change it) makes any import that is not
# already in go.mod a hard error instead of a silent addition.
COPY go.mod go.sum ./
RUN go mod download && go mod verify

# Source last, so an edit to a .go file does not invalidate the module layer.
COPY . .

# -trimpath strips the local filesystem paths out of the binary, which keeps the
# build reproducible (two builds of the same tree produce the same binary) and
# stops the build path leaking into panic traces.
RUN CGO_ENABLED=1 GOOS=linux go build -mod=readonly -trimpath -ldflags="-s -w" -o server ./cmd/server

# There is deliberately no second binary here any more.
#
# The image used to build ./cmd/adminpass as well, so a lost password could be
# reset on a deployed instance where no Go toolchain exists. That made
# ADMIN_PASSWORD a bootstrap-only value: editing it in .env changed nothing, and
# the recovery path (a CLI the operator has to remember, that bypasses the
# server's own config check) was the *only* documented way back in. The failure
# it caused was an operator editing the password in .env, restarting, and being
# told "wrong password" for the value they had just set, with nothing in the log
# to explain it.
#
# The server now reconciles the admin account with ADMIN_USERNAME /
# ADMIN_PASSWORD on every start instead — see ensureAdminUser in
# cmd/server/main.go. So .env is now the single source of truth for the admin
# credentials, and recovery is "edit .env, docker compose up -d", which needs no
# extra binary, no extra Docker image layer, and no privileged shell.


# Runtime stage: minimal Alpine image
FROM alpine:3.25

RUN apk add --no-cache ca-certificates tzdata ffmpeg

# An unprivileged account, fixed uid so the host-side bind mount can be chowned
# to a known number (see the data/ note in README.md).
#
# `adduser -u` on Alpine also creates a matching group, and `-H` is what keeps
# BusyBox from writing a copy of the account into /home. The uid is deliberately
# 10001 rather than 1000: 1000 is the first ordinary user on most Linux hosts,
# so a bind mount owned by uid 1000 would accidentally match the host account
# running the stack.
RUN adduser -D -u 10001 -H -h /app gmv

WORKDIR /app

COPY --from=builder /app/server /app/server

# The binaries are world-readable and world-executable, which is all the
# unprivileged account needs. Nothing here has to be writable: the container runs
# with a read-only root filesystem (read_only: true in docker-compose.yml), so
# anything that tries to write here should fail loudly rather than succeed.
# /app/remux-tmp is pre-created with uid 10001 ownership so Docker initializes
# the named remux_tmp volume writable by the unprivileged server process.
RUN chown -R root:root /app && chmod 0755 /app /app/server \
    && mkdir -p /app/remux-tmp && chown 10001:10001 /app/remux-tmp && chmod 0750 /app/remux-tmp

USER 10001:10001

EXPOSE 8080

# The graceful shutdown in cmd/server/main.go has a shared 35s budget for in-flight
# requests and background work before closing the database. That is why docker-compose.yml sets
# stop_grace_period: 40s: Docker's default is 10s, so without it Compose sends
# SIGKILL at 10s, the deferred db.Close() never runs, and SQLite is left with a
# hot WAL that has to be recovered on the next start.
STOPSIGNAL SIGTERM

CMD ["/app/server"]
