#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/../.."
export GOWORK=off CGO_ENABLED=0
packages=(./x/privacy/client/sdk/wallet ./x/privacy/client/sdk/identity ./x/privacy/protocol/... ./x/privacy/circuit ./x/privacy/client/sdk/internal/auditcore ./x/privacy/client/sdk/localprover)
for target in js/wasm android/arm64 ios/arm64; do
  export GOOS="${target%/*}" GOARCH="${target#*/}"
  deps="$(go list -mod=readonly -deps "${packages[@]}")"
  if grep -E '^(cosmossdk.io/|github.com/(cosmos/(cosmos-sdk|cosmos-db)|cometbft/|cockroachdb/pebble|syndtr/goleveldb))' <<<"$deps"; then
    echo "$target wallet packages must not import chain or node dependencies" >&2
    exit 1
  fi
  go build -mod=readonly "${packages[@]}"
  go build -tags=clairveil_wallet -mod=readonly "${packages[@]}"
  echo "PASS $target (default, clairveil_wallet)"
done
