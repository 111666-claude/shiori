#!/usr/bin/env bash
# Acceptance check for the authenticated, filterable HTTP Netscape export.
#
# Flow (fixed bookmark set in testdata/export/fixed-bookmarks.html, which
# contains title/URL/tag values with HTML-special characters and injection
# payloads):
#   1. Build the shiori binary.
#   2. Seed a source database with the fixed set via the real `shiori import`.
#   3. Start `shiori server`, log in (the first run creates shiori/gopher).
#   4. Call GET /api/v1/bookmarks/export (and the legacy /api/bookmarks/export)
#      without and with authentication, and with the existing keyword/tags/
#      exclude filters.
#   5. Re-import the HTTP export into a fresh database with `shiori import`.
#   6. Re-export both databases with the CLI and compare the documents.
#
# Usage: scripts/acceptance_export_import.sh
# Requirements: go, curl, grep, sed, bash.
set -uo pipefail

export TZ=UTC

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
SEED="$REPO_ROOT/testdata/export/fixed-bookmarks.html"

WORK="$(mktemp -d -t shiori-export-accept-XXXXXX)"
SHIORI="$WORK/shiori"
DATA1="$WORK/data1"
DATA2="$WORK/data2"
PORT="${ACCEPT_PORT:-$((20000 + RANDOM % 20000))}"
BASE="http://127.0.0.1:${PORT}"
SERVER_LOG="$WORK/server.log"
FAIL=0
SRV_PID=""

say() { printf '\n== %s ==\n' "$*"; }

check() {
	local desc="$1" expected="$2" actual="$3"
	if [ "$expected" == "$actual" ]; then
		printf 'PASS: %s (= %s)\n' "$desc" "$actual"
	else
		printf 'FAIL: %s: expected [%s], got [%s]\n' "$desc" "$expected" "$actual"
		FAIL=1
	fi
}

cleanup() {
	if [ -n "$SRV_PID" ]; then
		kill "$SRV_PID" 2>/dev/null || true
		wait "$SRV_PID" 2>/dev/null || true
	fi
	if [ "$FAIL" -eq 0 ]; then
		rm -rf "$WORK"
	else
		echo "Acceptance workspace kept at: $WORK"
	fi
}
trap cleanup EXIT

mkdir -p "$DATA1" "$DATA2"

say "build shiori binary"
if ! (cd "$REPO_ROOT" && go build -o "$SHIORI" .); then
	echo "build failed"
	exit 2
fi

say "seed source database via CLI import of the fixed set"
if ! "$SHIORI" --storage-directory "$DATA1" import "$SEED" </dev/null >"$WORK/import1.log" 2>&1; then
	echo "seed import failed"; cat "$WORK/import1.log"; exit 2
fi
"$SHIORI" --storage-directory "$DATA1" export "$WORK/cli1-seed.html" >/dev/null 2>&1
SEED_COUNT=$(grep -c '<DT><A ' "$WORK/cli1-seed.html" || true)
check "fixed seed set has 4 entries" "4" "$SEED_COUNT"

say "start HTTP server on port $PORT"
"$SHIORI" server --storage-directory "$DATA1" --port "$PORT" --address 127.0.0.1 --access-log=false \
	>"$SERVER_LOG" 2>&1 &
SRV_PID=$!

code=""
for _ in $(seq 1 50); do
	code=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/system/liveness" 2>/dev/null || true)
	[ "$code" == "200" ] && break
	sleep 0.2
done
check "liveness" "200" "$code"

say "login with the auto-created owner account shiori/gopher"
LOGIN=$(curl -s -X POST "$BASE/api/v1/auth/login" -H 'Content-Type: application/json' \
	-d '{"username":"shiori","password":"gopher"}')
TOKEN=$(printf '%s' "$LOGIN" | sed -n 's/.*"Token"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p')
if [ -n "$TOKEN" ]; then
	printf 'PASS: obtained auth token (%s chars)\n' "${#TOKEN}"
else
	echo "FAIL: login did not return a token: $LOGIN"
	cat "$SERVER_LOG"
	exit 2
fi

say "permission checks"
UNAUTH_CODE=$(curl -s -o "$WORK/unauth.html" -w '%{http_code}' "$BASE/api/v1/bookmarks/export")
check "GET /api/v1/bookmarks/export without token -> 401" "401" "$UNAUTH_CODE"
UNAUTH_CODE2=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/api/bookmarks/export")
check "GET /api/bookmarks/export without token -> 401" "401" "$UNAUTH_CODE2"

say "full export via the v1 API with Bearer token"
V1_CODE=$(curl -sS -D "$WORK/v1-headers.txt" -o "$WORK/http-export-v1.html" \
	-w '%{http_code}' -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/bookmarks/export")
check "authenticated v1 export -> 200" "200" "$V1_CODE"

if grep -qi '^content-type: text/html; charset=utf-8' "$WORK/v1-headers.txt"; then
	echo "PASS: Content-Type is text/html; charset=utf-8"
else
	echo "FAIL: missing/wrong Content-Type header"; cat "$WORK/v1-headers.txt"; FAIL=1
fi
if grep -qi '^content-disposition: attachment; filename="shiori-bookmarks.html"' "$WORK/v1-headers.txt"; then
	echo "PASS: Content-Disposition offers shiori-bookmarks.html as attachment"
else
	echo "FAIL: missing/wrong Content-Disposition header"; cat "$WORK/v1-headers.txt"; FAIL=1
fi

HTTP_COUNT=$(grep -c '<DT><A ' "$WORK/http-export-v1.html" || true)
check "HTTP export contains exactly the 4 fixed entries" "4" "$HTTP_COUNT"
grep -q '<!DOCTYPE NETSCAPE-Bookmark-file-1>' "$WORK/http-export-v1.html" \
	&& echo "PASS: Netscape document header present" || { echo "FAIL: missing header"; FAIL=1; }
tail -1 "$WORK/http-export-v1.html" | grep -q '</DL>' \
	&& echo "PASS: closing </DL> present (complete document)" || { echo "FAIL: missing footer"; FAIL=1; }

say "escaping and injection checks"
if grep -q '<A HREF="https://injected.example/extra">' "$WORK/http-export-v1.html"; then
	echo "FAIL: raw injected anchor found in export"; FAIL=1
else
	echo "PASS: no injected anchor markup"
fi
if grep -q '<script>alert(1)</script>' "$WORK/http-export-v1.html"; then
	echo "FAIL: raw script markup found in export"; FAIL=1
else
	echo "PASS: no raw script markup"
fi
grep -q '&lt;DT&gt;&lt;A HREF=&#34;https://injected.example/extra&#34;&gt;' "$WORK/http-export-v1.html" \
	&& echo "PASS: injection payload is HTML-escaped" || { echo "FAIL: escaped injection marker missing"; FAIL=1; }

say "legacy route with token cookie"
curl -sS -H "Cookie: token=$TOKEN" "$BASE/api/bookmarks/export" -o "$WORK/http-export-legacy.html"
LEGACY_COUNT=$(grep -c '<DT><A ' "$WORK/http-export-legacy.html" || true)
check "legacy /api/bookmarks/export with cookie -> 4 entries" "4" "$LEGACY_COUNT"
if cmp -s "$WORK/http-export-v1.html" "$WORK/http-export-legacy.html"; then
	echo "PASS: v1 and legacy export bodies are identical"
else
	echo "FAIL: v1 and legacy export bodies differ"; diff -u "$WORK/http-export-v1.html" "$WORK/http-export-legacy.html" | head -20; FAIL=1
fi

say "filters match the existing bookmarks search conditions"
curl -sS -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/bookmarks/export?tags=injection-test" -o "$WORK/filter-tag.html"
check "tags=injection-test -> 1 entry" "1" "$(grep -c '<DT><A ' "$WORK/filter-tag.html" || true)"
grep -q 'injected.example' "$WORK/filter-tag.html" && echo "PASS: tag filter returns the expected bookmark" || { echo "FAIL: tag filter returned wrong set"; FAIL=1; }

curl -sS -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/bookmarks/export?exclude=escape-me" -o "$WORK/filter-exclude.html"
check "exclude=escape-me -> 3 entries" "3" "$(grep -c '<DT><A ' "$WORK/filter-exclude.html" || true)"
if grep -q 'unicode' "$WORK/filter-exclude.html"; then
	echo "FAIL: excluded bookmark still present"; FAIL=1
else
	echo "PASS: excluded tag bookmark omitted"
fi

curl -sS -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/bookmarks/export?keyword=normal-bookmark" -o "$WORK/filter-kw.html"
check "keyword=normal-bookmark -> 1 entry" "1" "$(grep -c '<DT><A ' "$WORK/filter-kw.html" || true)"

curl -sS -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/bookmarks/export?tags=does-not-exist" -o "$WORK/filter-none.html"
check "non-matching tag -> 0 entries" "0" "$(grep -c '<DT><A ' "$WORK/filter-none.html" || true)"
grep -q '</DL>' "$WORK/filter-none.html" && echo "PASS: empty filtered export is still a complete document" || { echo "FAIL: empty export missing footer"; FAIL=1; }

say "re-import the HTTP export into a fresh database with the real CLI"
if ! "$SHIORI" --storage-directory "$DATA2" import "$WORK/http-export-v1.html" </dev/null >"$WORK/import2.log" 2>&1; then
	echo "re-import failed"; cat "$WORK/import2.log"; exit 2
fi
if grep -Ei 'skip|error|failed' "$WORK/import2.log" | grep -v '^$' | head -10; then
	echo "NOTE: import reported skip/error lines above (expected only for pre-existing URLs)"
fi

say "compare source and re-imported databases via CLI re-export"
"$SHIORI" --storage-directory "$DATA1" export "$WORK/reexport1.html" >/dev/null 2>&1
"$SHIORI" --storage-directory "$DATA2" export "$WORK/reexport2.html" >/dev/null 2>&1
if cmp -s "$WORK/reexport1.html" "$WORK/reexport2.html"; then
	echo "PASS: DATA1 and DATA2 CLI exports are byte-identical after export->import"
else
	echo "FAIL: roundtrip databases differ:"
	diff -u "$WORK/reexport1.html" "$WORK/reexport2.html" | head -40
	FAIL=1
fi

if cmp -s "$WORK/http-export-v1.html" "$WORK/reexport1.html"; then
	echo "PASS: HTTP export matches the CLI export of the same database"
else
	echo "NOTE: HTTP and CLI export differ (only expected if CLI title normalization changes data):"
	diff -u "$WORK/http-export-v1.html" "$WORK/reexport1.html" | head -40
fi

if [ "$FAIL" -eq 0 ]; then
	echo; echo "ACCEPTANCE RESULT: PASS"
	exit 0
fi
echo; echo "ACCEPTANCE RESULT: FAIL (workspace: $WORK)"
exit 1
