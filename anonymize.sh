#!/usr/bin/env bash
set -euo pipefail

export GIT_AUTHOR_NAME=guest \
  GIT_AUTHOR_EMAIL=guest@localhost.localdomain \
  GIT_AUTHOR_DATE="1970-01-01T00:00:00 +0000" \
  GIT_COMMITTER_NAME=guest \
  GIT_COMMITTER_EMAIL=guest@localhost.localdomain \
  GIT_COMMITTER_DATE="1970-01-01T00:00:00 +0000"

tree="$(git rev-parse "HEAD^{tree}")"
new="$(git commit-tree "$tree" -m "initial commit")"
git update-ref HEAD "$new"
