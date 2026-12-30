#!/usr/bin/env bash
# Print the selected changelog entry. A supplied commit must be tagged on main.
set -euo pipefail

version=${1:?expected a release version}
if [[ ! $version =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
  echo "Expected a stable semantic version" >&2
  exit 1
fi
if [[ -n ${2:-} ]]; then
  tag="refs/tags/$version"
  if [[ $(git cat-file -t "$tag") != tag ]]; then
    echo "Expected an annotated tag" >&2
    exit 1
  fi
  candidate=$(git rev-parse --verify "$tag^{commit}")
  expected=$(git rev-parse --verify "$2^{commit}")
  if [[ $expected != "$candidate" || $candidate != "$(git rev-parse HEAD)" ]]; then
    echo "Tag, event and checkout must identify the same commit" >&2
    exit 1
  fi
  git merge-base --is-ancestor "$candidate" refs/remotes/origin/main
fi

awk -v v="$version" '
  /^## / { printing = ($2 == v); if (printing) matches++; next }
  printing { print; if (NF) lines++ }
  END { if (matches != 1 || lines == 0) exit 1 }
' CHANGELOG.md
