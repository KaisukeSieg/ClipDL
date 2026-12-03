#!/usr/bin/env bash
# Publie les fichiers compiles sur la branche "builds" (sous-dossier $1), avec plusieurs essais
# si l'autre compilation pousse en meme temps.
set -euo pipefail
SUB="$1"; shift
SRC="$1"
REPO_URL="https://x-access-token:${GH_TOKEN}@github.com/${GITHUB_REPOSITORY}"
for attempt in 1 2 3 4 5; do
  rm -rf /tmp/builds && mkdir /tmp/builds && cd /tmp/builds
  git init -q && git remote add origin "$REPO_URL"
  git config user.name "github-actions[bot]"
  git config user.email "41898282+github-actions[bot]@users.noreply.github.com"
  if git fetch -q --depth 1 origin builds; then git checkout -q -b builds FETCH_HEAD; else git checkout -q --orphan builds; fi
  rm -rf "$SUB" && mkdir -p "$SUB" && cp -r "$SRC"/. "$SUB"/
  git add -A
  git commit -q -m "build $SUB ${GITHUB_SHA::7}" || { echo "rien a publier"; exit 0; }
  if git push -q origin builds; then echo "publie dans builds/$SUB"; exit 0; fi
  sleep $((attempt * 5))
done
exit 1
