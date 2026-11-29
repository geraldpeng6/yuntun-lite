#!/usr/bin/env bash
# Tests deploy/install.sh's pairing-code repair and proxy port range without
# touching a host. Run from anywhere: ./install_test.sh
set -euo pipefail

HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)

# shellcheck source=/dev/null
source <(sed -n '/^new_code()/,/^}/p;/^ensure_pairing_code()/,/^}/p' "$HERE/install.sh")

tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT

fail() { printf 'FAIL: %s\n' "$*" >&2; exit 1; }

# An empty value (as .env.example ships) must be replaced with a code.
printf 'YUNTUN_PAIRING_CODE=\nYUNTUN_COOKIE_SECURE=1\n' >"$tmp"
code=$(ensure_pairing_code "$tmp")
[[ $code =~ ^[A-Z2-7]{4}-[A-Z2-7]{4}$ ]] || fail "generated code shape: $code"
grep -qx "YUNTUN_PAIRING_CODE=$code" "$tmp" || fail "code not written"
grep -qx 'YUNTUN_COOKIE_SECURE=1' "$tmp" || fail "other keys lost"

# A re-run keeps the stored code.
again=$(ensure_pairing_code "$tmp")
[ "$again" = "$code" ] || fail "code rotated on rerun: $again"

# A missing key is appended.
printf 'YUNTUN_COOKIE_SECURE=1\n' >"$tmp"
code=$(ensure_pairing_code "$tmp")
grep -qx "YUNTUN_PAIRING_CODE=$code" "$tmp" || fail "missing key not appended"

# The serve loop must cover the whole 9451-9499 slot range.
grep -qx 'PROXY_LAST=9499' "$HERE/install.sh" || fail "proxy port range drifted"

echo "install.sh checks passed"
