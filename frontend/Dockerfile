# Host mimarisinde ($BUILDPLATFORM) yerel koşar; statik dist hedef mimariden bağımsızdır.
FROM --platform=$BUILDPLATFORM node:20-alpine AS builder
WORKDIR /app
COPY package*.json ./
RUN npm ci --no-audit --fund=false
COPY . .
RUN npm run build && find dist/assets -type f \( -name '*.js' -o -name '*.css' \) -exec gzip -9 -k {} \;

FROM nginx:alpine
RUN apk upgrade --no-cache
# nginx.conf is copied first so the snippet it `include`s is not missing while it
# would still be a cache hit... and more importantly, so an include typo fails
# `nginx -t` inside the build rather than at container start, with a log line
# nobody is watching. Order does not affect correctness here (both land in
# different paths), but keeping the config and its dependency adjacent makes the
# pair obvious to read.
COPY nginx-security-headers.conf /etc/nginx/snippets/security-headers.conf
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=builder /app/dist /usr/share/nginx/html

# Generates /etc/nginx/snippets/server_name.conf (and, when APP_SERVER_NAMES is
# set, the 444 catch-all) and the Kratos snippets at container start. nginx.conf only `include`s them, so
# the config file itself stays static and reviewable.
#
# The scripts in /docker-entrypoint.d run automatically, in version-sorted
# order, before nginx starts. The path is /docker-entrypoint.d, not
# /etc/nginx/docker-entrypoint.d — the entrypoint never looks in the second one,
# so a script copied there is silently ignored and the container starts with
# whatever config happened to be baked in.
#
# It also runs once here so the `nginx -t` below has every include to resolve: an
# include of a missing file is a startup error, and catching it at build time is
# the point of that check.
COPY docker-entrypoint.d/ /docker-entrypoint.d/
RUN chmod +x /docker-entrypoint.d/10-server-name.sh /docker-entrypoint.d/20-kratos.sh && \
    /docker-entrypoint.d/10-server-name.sh && \
    /docker-entrypoint.d/20-kratos.sh

# Fail the build, not the deployment. A malformed security-headers include, or a
# typo in one of the add_header directives, would otherwise only surface when
# someone curls the running container and notices the CSP is missing.
#
# `nginx -t` needs to resolve the `app` upstream in the upstream block, and
# at build time there is no compose network, so it aborts with
# "host not found in upstream \"app\"". Two ways out, and the obvious one is wrong:
#
#   RUN echo "127.0.0.1 app" >> /etc/hosts && nginx -t
#
# That is what this used to do, and it worked on a development machine while
# failing on a real host with
#
#     /bin/sh: can't create /etc/hosts: Read-only file system
#
# Docker bind-mounts /etc/hosts into the build container, and on rootless
# Docker, BuildKit and Docker-in-Docker that mount is read-only. A check added to
# catch a config typo was itself the thing that broke the build, for exactly the
# users running the stack rather than editing it.
#
# So `app` is made resolvable the way it is actually resolvable: by pointing a
# throwaway copy of the config at 127.0.0.1. `nginx -t` still parses every line
# of the real file -- the security-headers include, the generated snippets, the
# add_header inheritance, the two proxy_pass blocks -- because the copy differs
# only in which address the upstream resolves to. Nothing outside /tmp is
# touched, so the build depends on no file it does not own.
#
# Only the copy is tested. Re-testing the restored config would fail for the same
# reason the first version did: at build time there is no `app` to resolve, and
# that is correct -- it resolves on the compose network at run time, where nginx
# validates the real config again on start and refuses to boot if it is bad.
RUN set -eu; \
    sed -e 's|server app:8080;|server 127.0.0.1:8080;|g' \
        /etc/nginx/conf.d/default.conf > /tmp/nginx-test.conf; \
    sed -i 's|include /etc/nginx/conf.d/\*\.conf;|include /tmp/nginx-test.conf;|' \
        /etc/nginx/nginx.conf; \
    nginx -t; \
    sed -i 's|include /tmp/nginx-test.conf;|include /etc/nginx/conf.d/*.conf;|' \
        /etc/nginx/nginx.conf; \
    rm -f /tmp/nginx-test.conf

EXPOSE 80
