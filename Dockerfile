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
ARG GH_VERSION=2.106.1
ARG GLAB_VERSION=1.136.0
ARG TEA_VERSION=0.16.0
ARG EXTRA_TOOLS=""
ARG TARGETARCH
ENV DEBIAN_FRONTEND=noninteractive
COPY --from=node-runtime /usr/local/bin/node /usr/local/bin/node
COPY --from=node-runtime /usr/local/lib/node_modules/npm /usr/local/lib/node_modules/npm
RUN set -eu; \
 for extra_tool in $EXTRA_TOOLS; do \
   case "$extra_tool" in gcloud|aws) ;; *) echo "Unknown EXTRA_TOOLS token: $extra_tool (supported: gcloud aws)" >&2; exit 1 ;; esac; \
 done; \
 apt-get update \
 && apt-get install -y --no-install-recommends tini acl passwd git bash util-linux procps ca-certificates libstdc++6 openssh-client curl jq ripgrep unzip make xz-utils \
 && case " $EXTRA_TOOLS " in *" gcloud "*|*" aws "*) apt-get install -y --no-install-recommends gnupg ;; esac \
 && ln -s /usr/local/lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
 && ln -s /usr/local/lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx \
 && npm install --global --no-audit --no-fund --allow-scripts=bun,omo-ai,esbuild,@google/genai,protobufjs "bun@1.2.21" "omo-ai@${OMO_VERSION}" \
 && cli_dir="$(mktemp -d)" \
 && case "$TARGETARCH" in amd64) cli_arch=amd64 ;; arm64) cli_arch=arm64 ;; *) echo "Unsupported TARGETARCH for developer CLIs: $TARGETARCH" >&2; exit 1 ;; esac \
 && gh_archive="gh_${GH_VERSION}_linux_${cli_arch}.tar.gz" \
 && glab_archive="glab_${GLAB_VERSION}_linux_${cli_arch}.tar.gz" \
 && tea_archive="tea-${TEA_VERSION}-linux-${cli_arch}.xz" \
 && curl -fsSL "https://github.com/cli/cli/releases/download/v${GH_VERSION}/gh_${GH_VERSION}_checksums.txt" -o "$cli_dir/gh-checksums.txt" \
 && curl -fsSL "https://github.com/cli/cli/releases/download/v${GH_VERSION}/${gh_archive}" -o "$cli_dir/$gh_archive" \
 && grep -E "^[[:xdigit:]]{64}  ${gh_archive}$" "$cli_dir/gh-checksums.txt" > "$cli_dir/gh.sha256" \
 && (cd "$cli_dir" && sha256sum -c gh.sha256) \
 && tar -xzf "$cli_dir/$gh_archive" -C "$cli_dir" \
 && install -m 0755 "$cli_dir/gh_${GH_VERSION}_linux_${cli_arch}/bin/gh" /usr/local/bin/gh \
 && curl -fsSL "https://gitlab.com/gitlab-org/cli/-/releases/v${GLAB_VERSION}/downloads/checksums.txt" -o "$cli_dir/glab-checksums.txt" \
 && curl -fsSL "https://gitlab.com/gitlab-org/cli/-/releases/v${GLAB_VERSION}/downloads/${glab_archive}" -o "$cli_dir/$glab_archive" \
 && grep -E "^[[:xdigit:]]{64}  ${glab_archive}$" "$cli_dir/glab-checksums.txt" > "$cli_dir/glab.sha256" \
 && (cd "$cli_dir" && sha256sum -c glab.sha256) \
 && tar -xzf "$cli_dir/$glab_archive" -C "$cli_dir" \
 && install -m 0755 "$cli_dir/bin/glab" /usr/local/bin/glab \
 && curl -fsSL "https://gitea.com/gitea/tea/releases/download/v${TEA_VERSION}/${tea_archive}" -o "$cli_dir/$tea_archive" \
 && curl -fsSL "https://gitea.com/gitea/tea/releases/download/v${TEA_VERSION}/${tea_archive}.sha256" -o "$cli_dir/tea.sha256" \
 && (cd "$cli_dir" && sha256sum -c tea.sha256) \
 && xz -dc "$cli_dir/$tea_archive" > /usr/local/bin/tea \
 && chmod 0755 /usr/local/bin/tea \
 && for extra_tool in $EXTRA_TOOLS; do \
   case "$extra_tool" in \
     gcloud) \
       curl -fsSL https://packages.cloud.google.com/apt/doc/apt-key.gpg | gpg --dearmor -o /usr/share/keyrings/cloud.gpg \
       && printf '%s\n' 'deb [signed-by=/usr/share/keyrings/cloud.gpg] https://packages.cloud.google.com/apt cloud-sdk main' > /etc/apt/sources.list.d/google-cloud-sdk.list \
       && apt-get update \
       && apt-get install -y --no-install-recommends google-cloud-cli ;; \
     aws) \
       printf '%s\n' \
         '-----BEGIN PGP PUBLIC KEY BLOCK-----' \
         '' \
         'mQINBF2Cr7UBEADJZHcgusOJl7ENSyumXh85z0TRV0xJorM2B/JL0kHOyigQluUG' \
         'ZMLhENaG0bYatdrKP+3H91lvK050pXwnO/R7fB/FSTouki4ciIx5OuLlnJZIxSzx' \
         'PqGl0mkxImLNbGWoi6Lto0LYxqHN2iQtzlwTVmq9733zd3XfcXrZ3+LblHAgEt5G' \
         'TfNxEKJ8soPLyWmwDH6HWCnjZ/aIQRBTIQ05uVeEoYxSh6wOai7ss/KveoSNBbYz' \
         'gbdzoqI2Y8cgH2nbfgp3DSasaLZEdCSsIsK1u05CinE7k2qZ7KgKAUIcT/cR/grk' \
         'C6VwsnDU0OUCideXcQ8WeHutqvgZH1JgKDbznoIzeQHJD238GEu+eKhRHcz8/jeG' \
         '94zkcgJOz3KbZGYMiTh277Fvj9zzvZsbMBCedV1BTg3TqgvdX4bdkhf5cH+7NtWO' \
         'lrFj6UwAsGukBTAOxC0l/dnSmZhJ7Z1KmEWilro/gOrjtOxqRQutlIqG22TaqoPG' \
         'fYVN+en3Zwbt97kcgZDwqbuykNt64oZWc4XKCa3mprEGC3IbJTBFqglXmZ7l9ywG' \
         'EEUJYOlb2XrSuPWml39beWdKM8kzr1OjnlOm6+lpTRCBfo0wa9F8YZRhHPAkwKkX' \
         'XDeOGpWRj4ohOx0d2GWkyV5xyN14p2tQOCdOODmz80yUTgRpPVQUtOEhXQARAQAB' \
         'tCFBV1MgQ0xJIFRlYW0gPGF3cy1jbGlAYW1hem9uLmNvbT6JAlQEEwEIAD4CGwMF' \
         'CwkIBwIGFQoJCAsCBBYCAwECHgECF4AWIQT7Xbd/1cEYuAURraimMQrMRnJHXAUC' \
         'akV0ygUJDqP4lQAKCRCmMQrMRnJHXFHjD/9eyZLYcKuQOlLvtqSDtUBiEZf6ZZjM' \
         'i3ygYH8rJNtuToUH+HvSpe819urJCquXhDrlK6N+aqW0hCLtNABJG/vsafIgvIYJ' \
         'hSGgpgtNnQyMV1jViRWqPjbouw8OkYKBThUfT1i2Y+wn58ifs6ODBCmTexWtXspA' \
         'Si+Gt49xDOW0APmbOPnI+a4HJW6tVEo6MWS0WjzpiBayR3d1A4pt4YrPfSdDgpLo' \
         'h2SLQqlRqvvVZJaWBjhkErNFpfsBA06sDcPEOb0G8LBUbR4WOcdvhe5LubJbZuxC' \
         'AG9kNPCVeQP1ixwjgjXKysaxeQ6rv0VzIQgRp6tLVLWhy6AKDNvLjFSsmXZ1Wl08' \
         'Y/RlOHXlzLuQMRE6sR1wOdRxc9TsrNWTGiBK65cvSWOy03JeBkQQ8pesqltiyxI9' \
         'U21kkgiXtTSKNGfKK8pO27D81YANhRqPK7iTp6kuFiY2WtOg90KTMNlIT+Ff85Y2' \
         'b1rHj6Z0SrCkJujhWk3IBPic/wJgz01LEc/OAdUPlby90RJZcIBhSlWhT7mXnXIO' \
         'c0HWlNQrns2s3CTyYwZSiSlYe9ApeLwhjDo8NhbFuCAy61l6O5UsR4AfZxx/rGKv' \
         '2wFb1/RN/P4gNe6vmxZAPjR0AQcwD3tc2McimOLr/22kmPz8IH3I0X7WoSFr0Biz' \
         'E91G7bb0hOb/cA==' \
         '=knv7' \
         '-----END PGP PUBLIC KEY BLOCK-----' > "$cli_dir/aws-cli-public-key.asc" \
       && test "$(gpg --show-keys --with-colons "$cli_dir/aws-cli-public-key.asc" | awk -F: '$1 == "fpr" {print $10; exit}')" = FB5DB77FD5C118B80511ADA8A6310ACC4672475C \
       && gpg --batch --import "$cli_dir/aws-cli-public-key.asc" \
       && case "$TARGETARCH" in amd64) aws_arch=x86_64 ;; arm64) aws_arch=aarch64 ;; *) echo "Unsupported TARGETARCH for AWS CLI: $TARGETARCH" >&2; exit 1 ;; esac \
       && curl -fsSL "https://awscli.amazonaws.com/awscli-exe-linux-${aws_arch}.zip" -o "$cli_dir/awscliv2.zip" \
       && curl -fsSL "https://awscli.amazonaws.com/awscli-exe-linux-${aws_arch}.zip.sig" -o "$cli_dir/awscliv2.zip.sig" \
       && gpg --batch --verify "$cli_dir/awscliv2.zip.sig" "$cli_dir/awscliv2.zip" \
       && unzip -q "$cli_dir/awscliv2.zip" -d "$cli_dir" \
       && "$cli_dir/aws/install" --install-dir /usr/local/aws-cli --bin-dir /usr/local/bin ;; \
   esac; \
 done \
 && rm -rf /root/.npm \
 && rm -rf "$cli_dir" /root/.gnupg \
 && rm -rf /var/lib/apt/lists/* \
 && groupadd --system omo-webchat \
 && useradd --system --home-dir /var/lib/omo-webchat --no-create-home --gid omo-webchat --shell /usr/sbin/nologin webchat \
 && install -d -o root -g omo-webchat -m 0750 /etc/omo-webchat /run/omo-webchat \
 && install -d -o webchat -g omo-webchat -m 0700 /run/omo-webchat/tmp \
 && install -d -o root -g root -m 0711 /home/omo \
 && install -d -o webchat -g omo-webchat -m 0750 /var/lib/omo-webchat \
 && install -d -o root -g omo-webchat -m 0711 /projects \
 && chmod 0755 /tmp /var/tmp /run/lock
COPY docker/ssh_known_hosts /etc/ssh/ssh_known_hosts
COPY --from=go-build /out/omo-webchat /usr/local/bin/omo-webchat
COPY --from=go-build /out/omo-webchat-supervisor /usr/local/bin/omo-webchat-supervisor
COPY docker/entrypoint.sh /usr/local/bin/omo-webchat-entrypoint
RUN chmod 0755 /usr/local/bin/omo-webchat /usr/local/bin/omo-webchat-supervisor /usr/local/bin/omo-webchat-entrypoint \
 && printf '[safe]\n\tdirectory = *\n' > /etc/gitconfig
VOLUME ["/var/lib/omo-webchat", "/home/omo", "/projects"]
EXPOSE 8080
ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/omo-webchat-entrypoint"]
