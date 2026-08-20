#!/bin/sh
set -e

TEST_ROOT=$(mktemp -d "${TMPDIR:-/tmp}/pockettv-test.XXXXXX")
trap 'rm -rf "$TEST_ROOT"' 0

APP_DIR="$TEST_ROOT/app"
SYS_DIR="$TEST_ROOT/sys"
MIYOO_DIR="$TEST_ROOT/miyoo"
mkdir -p "$APP_DIR/defaults" "$APP_DIR/lib" "$APP_DIR/data/catalog" "$SYS_DIR/bin" "$MIYOO_DIR/lib"
printf 'stream_profile=auto\nauto_fallback=1\n' >"$APP_DIR/defaults/settings.conf"
: >"$APP_DIR/defaults/sources.txt"

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
. "$SCRIPT_DIR/../lib/common.sh"
. "$SCRIPT_DIR/../lib/m3u.sh"

GLOBAL_TSV="$TEST_ROOT/streams.tsv"
GLOBAL_INDEX="$TEST_ROOT/logical.tsv"
cat >"$GLOBAL_TSV" <<'EOF'
http://one.test/live	One raw				one.test	
http://one-alt.test/live	One alt				one.test	
http://one-third.test/live	One third				one.test	
http://one-fourth.test/live	One fourth				one.test	
http://news.test/live	News raw				news.test	
http://world.test/live	Dünya Haber				world.test	fixture
http://unrelated.test/live	Unrelated Channel				hiddenneedle.test	fixture
http://fox-blank.test/live	FOX Sports					fixture
http://fox-mapped.test/live	FOX Sports				FoxSports.ar	fixture
EOF
cat >"$GLOBAL_INDEX" <<'EOF'
1	One TV	one.test
5	News TV	news.test
6	Dünya Haber	world.test
7	Unrelated Channel	hiddenneedle.test
8	FOX Sports
9	FOX Sports	FoxSports.ar
10	TRT 1	TRT1.tr
11	TRT Haber	TRTHaber.tr
12	RTRTV	RTRTV.ru
EOF

assert_eq() {
  [ "$1" = "$2" ] || { printf 'expected [%s], got [%s]\n' "$1" "$2" >&2; exit 1; }
}

# The launcher and native UI must agree on playlist indexes even when the
# source file was edited on Windows and contains comments/blank lines.
printf '# comment\r\n\r\n  Home TV|https://lists.test/home.m3u  \r\nSports|https://lists.test/sports.m3u\r\n' >"$DATA_DIR/sources.txt"
assert_eq 'Home TV|https://lists.test/home.m3u' "$(playlist_source_at 0)"
assert_eq 'Sports|https://lists.test/sports.m3u' "$(playlist_source_at 1)"
if playlist_source_at 2 >/dev/null 2>&1; then
  printf 'out-of-range playlist lookup should fail\n' >&2
  exit 1
fi

record=$(favorite_record_for_line 1)
assert_eq "one.test${TABC}One TV${TABC}http://one.test/live" "$record"
# Exact visible-name fallback repairs stale/incorrect menu payloads.
assert_eq "$record" "$(favorite_record_for_line 999 'One TV')"
assert_eq added "$(favorite_toggle_line 1)"
favorite_has_line 1

all="$TEST_ROOT/all.tsv"
decorated="$TEST_ROOT/decorated.tsv"
all_channels_from_index "$GLOBAL_INDEX" "$all"
decorate_channel_menu "$all" "$decorated"
grep -q "^1${TABC}\* One TV$" "$decorated"

results="$TEST_ROOT/results.tsv"
search_logical_index "$GLOBAL_INDEX" '  nEwS  ' "$results"
assert_eq "5${TABC}News TV" "$(cat "$results")"

# Search must use the exact ASCII-normalized name visible in All Channels,
# while preserving the original canonical name in its result payload.
assert_eq "Dunya Haber" "$(ascii_display 'Dünya Haber')"
assert_eq "BBC News - HD" "$(ascii_display 'BBC News - HD')"
search_logical_index "$GLOBAL_INDEX" 'dUnYa' "$results"
assert_eq "6${TABC}Dünya Haber" "$(cat "$results")"

# Hidden tvg-id values must not produce apparently unrelated channel results.
search_logical_index "$GLOBAL_INDEX" 'hiddenneedle' "$results"
assert_eq "" "$(cat "$results")"

# Every visible name containing TRT must be returned; BusyBox-compatible
# printable filtering must not erase ASCII letters during normalization.
search_logical_index "$GLOBAL_INDEX" 'trt' "$results"
assert_eq "10${TABC}TRT 1
11${TABC}TRT Haber
12${TABC}RTRTV" "$(cat "$results")"

candidates="$TEST_ROOT/candidates.tsv"
build_candidates "$GLOBAL_TSV" 1 "$candidates"
assert_eq 3 "$(wc -l <"$candidates" | tr -d ' ')"

assert_eq removed "$(favorite_toggle_line 1)"
if favorite_has_line 1; then
  printf 'favorite should have been removed\n' >&2
  exit 1
fi

# An unmapped favorite is identified by its exact URL. A mapped channel with
# the same visible name must neither be considered a favorite nor show a star.
assert_eq added "$(favorite_toggle_line 8)"
favorite_has_line 8
if favorite_has_line 9; then
  printf 'same-name mapped channel should not be a favorite\n' >&2
  exit 1
fi
decorate_channel_menu "$all" "$decorated"
grep -q "^8${TABC}\* FOX Sports$" "$decorated"
grep -q "^9${TABC}  FOX Sports$" "$decorated"
assert_eq removed "$(favorite_toggle_line 8)"

# When a stored id disappears, an exact saved URL is safer than an ambiguous
# same-name fallback.
assert_eq 9 "$(logical_line_for_channel 'missing.id' 'FOX Sports' 'http://fox-mapped.test/live')"

# Catalog refresh updates stale names/URLs, removes duplicate identities and
# retains an id-less favorite as a separate exact-URL record.
cat >"$DATA_DIR/favorites.tsv" <<'EOF'
one.test	Old One	http://old-one.test/live
one.test	Duplicate One	http://duplicate.test/live
	Old FOX Name	http://fox-blank.test/live
invalid-row
EOF
favorites_refresh_from_catalog "$GLOBAL_TSV" "$GLOBAL_INDEX"
assert_eq "one.test${TABC}One TV${TABC}http://one.test/live
${TABC}FOX Sports${TABC}http://fox-blank.test/live" "$(cat "$DATA_DIR/favorites.tsv")"

favorite_remove_menu_line 2
assert_eq "one.test${TABC}One TV${TABC}http://one.test/live" "$(cat "$DATA_DIR/favorites.tsv")"
if favorite_remove_menu_line 9; then
  printf 'out-of-range favorite removal should fail\n' >&2
  exit 1
fi

# Known schema-2 records migrate to schema 4 and retain a backup instead of
# being erased. A missing marker also preserves already-compatible rows.
_saved_data_dir="$DATA_DIR"
DATA_DIR="$TEST_ROOT/migrate-schema-2"
mkdir -p "$DATA_DIR"
cat >"$DATA_DIR/favorites.tsv" <<'EOF'
legacy.id	Legacy Channel	42	http://legacy.test/live
legacy.id	Legacy Duplicate	43	http://duplicate.test/live
	Community Channel	44	http://community.test/live
EOF
printf '2\n' >"$DATA_DIR/.favorites_schema"
favorites_schema_init
assert_eq "4" "$(cat "$DATA_DIR/.favorites_schema")"
assert_eq "legacy.id${TABC}Legacy Channel${TABC}http://legacy.test/live
${TABC}Community Channel${TABC}http://community.test/live" "$(cat "$DATA_DIR/favorites.tsv")"
[ -s "$DATA_DIR/favorites.tsv.schema-2.bak" ]

DATA_DIR="$TEST_ROOT/missing-schema-marker"
mkdir -p "$DATA_DIR"
printf 'kept.id\tKept Channel\thttp://kept.test/live\n' >"$DATA_DIR/favorites.tsv"
favorites_schema_init
assert_eq "kept.id${TABC}Kept Channel${TABC}http://kept.test/live" "$(cat "$DATA_DIR/favorites.tsv")"

# Storage errors must return "failed" instead of claiming that a favorite was
# added successfully.
DATA_DIR="$TEST_ROOT/missing-parent/child"
if _failure=$(favorite_toggle_line 1 2>/dev/null); then
  printf 'favorite write should have failed\n' >&2
  exit 1
fi
assert_eq failed-storage "$_failure"
DATA_DIR="$_saved_data_dir"

# A player that exposes video metadata is allowed to continue and exit on its
# own; a process that remains idle throughout startup is terminated.
guard_err="$TEST_ROOT/guard-ready.err"
FFPLAY_STARTUP_LIMIT=4
run_ffplay_with_startup_guard "$guard_err" sh -c 'printf "Video: fixture\n" >&2; sleep 3'
assert_eq 0 "$FFPLAY_STARTUP_TIMEOUT"

guard_err="$TEST_ROOT/guard-timeout.err"
FFPLAY_STARTUP_LIMIT=2
guard_rc=0
run_ffplay_with_startup_guard "$guard_err" sleep 30 || guard_rc=$?
assert_eq 1 "$FFPLAY_STARTUP_TIMEOUT"
[ "$guard_rc" -ne 0 ]
unset FFPLAY_STARTUP_LIMIT

# v3 runs the native framebuffer UI directly. Reintroducing Onion Terminal
# would consume the Y button again and regress the controller action menu.
grep -q '"$UI"' "$SCRIPT_DIR/../launch.sh"
if grep -q './bin/st' "$SCRIPT_DIR/../launch.sh"; then
  printf 'launch.sh must not start Onion Terminal\n' >&2
  exit 1
fi
grep -q 'APP_VERSION="3.1.1"' "$SCRIPT_DIR/../lib/common.sh"
grep -q 'APP_DIR="${APP_DIR:-/mnt/SDCARD/App/PocketTV}"' "$SCRIPT_DIR/../lib/common.sh"
grep -q 'LOG_FILE="$DATA_DIR/pockettv.log"' "$SCRIPT_DIR/../lib/common.sh"
grep -q 'BRIDGE="$progdir/bin/pockettv-bridge"' "$SCRIPT_DIR/../launch.sh"
grep -q '"$APP_DIR/bin/pockettv-bridge" catalog' "$SCRIPT_DIR/../lib/m3u.sh"
grep -q 'SYNC_PLAYLIST)' "$SCRIPT_DIR/../launch.sh"

printf 'shell tests: ok\n'
