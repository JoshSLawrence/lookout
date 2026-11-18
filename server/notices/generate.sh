#!/usr/bin/env bash
# Prints the third-party notices for the lookout binary: every Go package it
# links, other than Lookout's own, with its licence text (go-licenses), then
# the Go standard library's licence. The server image's build runs it, so
# the notices can't drift from the binary; `mise run notices` runs it too.
#
# Set GOOS and GOARCH to the binary's target: the packages linked depend on
# them. Fails if a package's licence can't be identified.
#
# Usage: notices/generate.sh > THIRD_PARTY_NOTICES   (from server/)
set -euo pipefail

cd "$(dirname "$0")/.."
command -v go-licenses >/dev/null 2>&1 || {
  echo "go-licenses not found: run 'mise install', or install the version mise.toml pins with 'go install'." >&2
  exit 1
}

module="$(go list -m)"
# go-licenses exits non-zero, naming each package, when it can't identify a
# licence.
report="$(go-licenses report ./cmd/lookout --ignore "$module" --template notices/notices.tmpl)" || {
  echo "go-licenses failed: it couldn't identify the licence of the packages named above, or couldn't load them. Check each one's licence by hand before shipping it, then rerun." >&2
  exit 1
}

printf '%s\n' "$report"
printf '\n%s\n' "================================================================================"
printf 'The Go standard library and runtime %s\nLicense: BSD-3-Clause\n\n' "$(go env GOVERSION)"
cat "$(go env GOROOT)/LICENSE"
