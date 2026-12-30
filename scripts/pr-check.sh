#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

echo "==> Go tests"
go test -count=1 ./internal/...

echo "==> Listener tests"
if [ -d listener ]; then
  node --test listener/*.test.mjs
fi

echo "==> Web typecheck, tests, and build"
if [ -d web-src ]; then
  (
    cd web-src
    npm run typecheck
    npm test
    npm run build
  )
fi

echo "==> All PR checks passed"
