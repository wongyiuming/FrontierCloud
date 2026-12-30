#!/usr/bin/env bash
# Called only by the serialized publish job after both CI checks succeed.
set -euo pipefail
cd "$(dirname "$0")/.."

[[ "$GITHUB_EVENT_NAME" == push ]]
[[ "$GITHUB_REF" == refs/heads/main || "$GITHUB_REF" == refs/heads/pre-release ]]
[[ "$GITHUB_SHA" =~ ^[a-f0-9]{40}$ && "$(git rev-parse HEAD)" == "$GITHUB_SHA" ]]
branch=${GITHUB_REF#refs/heads/}
source="https://github.com/$GITHUB_REPOSITORY"
registry="ghcr.io/${GITHUB_REPOSITORY,,}"
version="sha-$GITHUB_SHA"

# The queue order can differ from the push order, including on reruns.
check_head() {
  local head
  head=$(gh api "repos/$GITHUB_REPOSITORY/git/ref/heads/$branch" --jq .object.sha)
  if [[ "$head" != "$GITHUB_SHA" ]]; then
    echo "Skipping superseded commit $GITHUB_SHA on $branch"
    exit 0
  fi
}

check_head
printf '%s\n' "$GH_TOKEN" | docker login ghcr.io --username "$GITHUB_ACTOR" --password-stdin
trap 'docker logout ghcr.io >/dev/null' EXIT

# GHCR can deny a manifest lookup before the first push of a new package.
# Require a 404 for this exact user-owned package before attempting creation.
missing_package() {
  local repo=${GITHUB_REPOSITORY,,} response
  if response=$(gh api --silent "users/${repo%/*}/packages/container/${repo#*/}-$1" 2>&1); then
    return 1
  fi
  [[ "$response" == *"(HTTP 404)"* ]]
}

# A rerun or promotion may already have one or both revision tags.
# Only an absent manifest permits a build. Authentication and network errors fail.
declare -A built ids
format='{{.Os}}/{{.Architecture}}'
format+=' {{index .Config.Labels "org.opencontainers.image.source"}}'
format+=' {{index .Config.Labels "org.opencontainers.image.revision"}}'
format+=' {{index .Config.Labels "frontiercloud.revision"}}'
format+=' {{index .Config.Labels "frontiercloud.component"}}'
for component in web nginx; do
  image="$registry-$component:$version"
  if error=$(docker manifest inspect "$image" 2>&1 >/dev/null); then
    docker pull "$image"
  else
    case "$error" in
      *"no such manifest"*|*"manifest unknown"*|*"name unknown"*|*"$image: not found"*) ;;
      *denied*) missing_package "$component" || { echo "Cannot confirm $image is absent" >&2; exit 1; } ;;
      *) echo "Cannot inspect the manifest for $image" >&2; exit 1 ;;
    esac
    file=Dockerfile
    if [[ "$component" == nginx ]]; then file=nginx/Dockerfile; fi
    docker build --platform linux/amd64 --provenance=false --file "$file" \
      --build-arg "REVISION=$GITHUB_SHA" \
      --label "org.opencontainers.image.source=$source" \
      --label "org.opencontainers.image.revision=$GITHUB_SHA" \
      --tag "$image" .
    built[$component]=yes
  fi
  metadata=$(docker image inspect --format "$format" "$image")
  if [[ "$metadata" != "linux/amd64 $source $GITHUB_SHA $GITHUB_SHA $component" ]]; then
    echo "Unexpected platform or labels on $image" >&2
    exit 1
  fi
  echo "$image $metadata"
  ids[$component]=$(docker image inspect --format '{{.Id}}' "$image")
done

# Verify both revision tags before moving either branch tag. Web is the
# discovery pointer and moves last, after the matching Nginx is available.
for tag in "$version" "$branch"; do
  check_head
  for component in nginx web; do
    image="$registry-$component:$tag"
    if [[ "$tag" == "$branch" ]]; then
      docker tag "$registry-$component:$version" "$image"
    fi
    if [[ "$tag" == "$branch" || -n "${built[$component]:-}" ]]; then
      docker push "$image"
      docker pull "$image"
    fi
    if [[ "$(docker image inspect --format '{{.Id}}' "$image")" != "${ids[$component]}" ]]; then
      echo "Unexpected image ID after pulling $image" >&2
      exit 1
    fi
    docker image inspect --format "$image verified at {{index .RepoDigests 0}}" "$image"
  done
done
