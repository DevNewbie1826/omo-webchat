#!/usr/bin/env bash
set -euo pipefail

if [[ ! ${GITHUB_REPOSITORY:-} =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]]; then
  printf '%s\n' 'GITHUB_REPOSITORY must be owner/repository' >&2
  exit 2
fi
if [[ ! ${TAG:-} =~ ^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$ ]]; then
  printf '%s\n' 'TAG contains invalid characters' >&2
  exit 2
fi
if [[ -z ${GHCR_TOKEN:-} || -z ${GHCR_USER:-} ]]; then
  printf '%s\n' 'GHCR credentials are required' >&2
  exit 2
fi

archive=release-artifacts/omo-webchat-image.tar
if [[ ! -r $archive || ! -s $archive ]]; then
  printf '%s\n' 'validated OCI archive is missing or empty' >&2
  exit 2
fi

image="ghcr.io/${GITHUB_REPOSITORY,,}"
printf '%s' "$GHCR_TOKEN" |
  skopeo login --username "$GHCR_USER" --password-stdin ghcr.io
skopeo copy --all \
  "oci-archive:$archive:release" \
  "docker://$image:$TAG"
