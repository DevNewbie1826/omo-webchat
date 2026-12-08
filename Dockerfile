FROM node:22-bookworm-slim AS frontend
WORKDIR /src
COPY frontend/package.json frontend/package-lock.json ./frontend/
RUN npm ci --prefix frontend
COPY frontend/ ./frontend/
COPY contract/fixtures/ ./contract/fixtures/
COPY internal/session/testdata/ ./internal/session/testdata/
RUN npm run build --prefix frontend

FROM golang:1.26-bookworm AS go-build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend /src/frontend/dist ./frontend/dist
ARG TARGETOS=linux
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/omo-webchat ./cmd/server \
 && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/omo-webchat-supervisor ./cmd/omo-webchat-supervisor

FROM node:24-bookworm-slim AS node-runtime

FROM debian:stable-slim AS runtime
ARG OMO_VERSION=5.1.4
ENV DEBIAN_FRONTEND=noninteractive
COPY --from=node-runtime /usr/local/bin/node /usr/local/bin/node
COPY --from=node-runtime /usr/local/lib/node_modules/npm /usr/local/lib/node_modules/npm
RUN apt-get update \
 && apt-get install -y --no-install-recommends tini acl passwd git bash util-linux procps ca-certificates libstdc++6 \
 && ln -s /usr/local/lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
 && ln -s /usr/local/lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx \
 && npm install --global --no-audit --no-fund --allow-scripts=bun,omo-ai,esbuild,@google/genai,protobufjs "bun@1.2.21" "omo-ai@${OMO_VERSION}" \
 && rm -rf /root/.npm \
 && rm -rf /var/lib/apt/lists/* \
 && groupadd --system omo-webchat \
 && useradd --system --home-dir /var/lib/omo-webchat --no-create-home --gid omo-webchat --shell /usr/sbin/nologin webchat \
 && install -d -o root -g omo-webchat -m 0750 /etc/omo-webchat /run/omo-webchat \
 && install -d -o webchat -g omo-webchat -m 0700 /run/omo-webchat/tmp \
 && install -d -o root -g root -m 0711 /home/omo \
 && install -d -o webchat -g omo-webchat -m 0750 /var/lib/omo-webchat \
 && install -d -o root -g omo-webchat -m 0711 /projects \
 && chmod 0755 /tmp /var/tmp /run/lock
COPY --from=go-build /out/omo-webchat /usr/local/bin/omo-webchat
COPY --from=go-build /out/omo-webchat-supervisor /usr/local/bin/omo-webchat-supervisor
COPY docker/entrypoint.sh /usr/local/bin/omo-webchat-entrypoint
RUN chmod 0755 /usr/local/bin/omo-webchat /usr/local/bin/omo-webchat-supervisor /usr/local/bin/omo-webchat-entrypoint \
 && printf '[safe]\n\tdirectory = *\n' > /etc/gitconfig
VOLUME ["/var/lib/omo-webchat", "/home/omo", "/projects"]
EXPOSE 8080
ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/omo-webchat-entrypoint"]
