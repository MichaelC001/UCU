#!/bin/bash
# Downloads the browser fixtures for `make e2e` into test/e2e/.cache (git-ignored).
set -euo pipefail
cd "$(dirname "$0")"
mkdir -p .cache/electron
npx -y @puppeteer/browsers install chrome@stable --path "$PWD/.cache/chrome"
cd .cache/electron
[ -f package.json ] || npm init -y >/dev/null
npm install electron@latest --no-audit --no-fund
node node_modules/electron/install.js
