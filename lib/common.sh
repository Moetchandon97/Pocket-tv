#!/bin/sh
# PocketTV shared environment. POSIX sh / BusyBox ash only.

APP_DIR="${APP_DIR:-/mnt/SDCARD/App/PocketTV}"
SYS_DIR="${SYS_DIR:-/mnt/SDCARD/.tmp_update}"
MIYOO_DIR="${MIYOO_DIR:-/mnt/SDCARD/miyoo}"
DATA_DIR="$APP_DIR/data"
CACHE_DIR="$DATA_DIR/cache"
RUN_DIR="/tmp/pockettv"
LOG_FILE="$DATA_DIR/pockettv.log"
REQ_FILE="$RUN_DIR/play.req"
CAND_FILE="$RUN_DIR/play.candidates.tsv"
QUIT_FILE="$RUN_DIR/quit"
NOTICE_FILE="$RUN_DIR/notice"
ACTION_FILE="$RUN_DIR/ui.action"
BRIDGE_PORT=39099
CHANNELS_API="https://iptv-org.github.io/api/channels.json"
STREAMS_API="https://iptv-org.github.io/api/streams.json"
GLOBAL_LABEL="All Channels"
CATALOG_DIR="$DATA_DIR/catalog"
CATALOG_STREAMS="$CATALOG_DIR/global.streams.tsv"
CATALOG_LOGICAL="$CATALOG_DIR/global.logical.tsv"
CATALOG_META="$CATALOG_DIR/meta.conf"
APP_VERSION="3.1.1"

PATH="$SYS_DIR/bin:$PATH"
LD_LIBRARY_PATH="$LD_LIBRARY_PATH:$MIYOO_DIR/lib:$SYS_DIR/lib:$SYS_DIR/lib/parasyte"
export PATH LD_LIBRARY_PATH
LC_ALL=C
LANG=C
export LC_ALL LANG

# Preserve settings, favorites, playlists and the local catalog when a user
# installs PocketTV beside an older /App/MiyooIPTV copy instead of renaming it.
LEGACY_DATA_DIR="/mnt/SDCARD/App/MiyooIPTV/data"
if [ "$APP_DIR" = "/mnt/SDCARD/App/PocketTV" ] &&
   [ -d "$LEGACY_DATA_DIR" ] &&
   [ ! -e "$DATA_DIR/settings.conf" ] &&
   [ ! -e "$DATA_DIR/favorites.tsv" ] &&
   [ ! -e "$DATA_DIR/sources.txt" ]; then
  mkdir -p "$DATA_DIR" 2>/dev/null
  cp -R "$LEGACY_DATA_DIR"/. "$DATA_DIR"/ 2>/dev/null || :
fi

mkdir -p "$DATA_DIR" "$CACHE_DIR" "$RUN_DIR" "$CATALOG_DIR" 2>/dev/null
TABC=$(printf '\t')
# Defaults live outside data so installing a new version over an existing app
# never overwrites the user's settings, custom M3U sources or favorites.
[ -f "$DATA_DIR/settings.conf" ] || cp "$APP_DIR/defaults/settings.conf" "$DATA_DIR/settings.conf" 2>/dev/null || :
[ -f "$DATA_DIR/sources.txt" ] || cp "$APP_DIR/defaults/sources.txt" "$DATA_DIR/sources.txt" 2>/dev/null || :

# Schema 4 stores channel-id, canonical name and representative URL. Preserve
# compatible data when the marker is missing and migrate known schema-2 rows
# instead of deleting a user's favorites during an update.
FAVORITES_SCHEMA=4

favorites_schema_init() {
  _fsi_file="$DATA_DIR/favorites.tsv"
  _fsi_marker="$DATA_DIR/.favorites_schema"
  _fsi_old=""
  [ -r "$_fsi_marker" ] && read -r _fsi_old <"$_fsi_marker" 2>/dev/null
  [ "$_fsi_old" = "$FAVORITES_SCHEMA" ] && return 0

  if [ -s "$_fsi_file" ]; then
    _fsi_tag=$(printf '%s' "${_fsi_old:-unknown}" | tr -cd 'A-Za-z0-9._-')
    [ -n "$_fsi_tag" ] || _fsi_tag="unknown"
    _fsi_backup="$DATA_DIR/favorites.tsv.schema-${_fsi_tag}.bak"
    [ -e "$_fsi_backup" ] || cp "$_fsi_file" "$_fsi_backup" 2>/dev/null || return 1

    _fsi_tmp="$DATA_DIR/.favorites.migrate.$$"
    if ! awk -F "$TABC" -v schema="$_fsi_old" 'BEGIN{OFS="\t"}
      NF==3 && $2!="" && $3!="" {id=$1; name=$2; url=$3}
      schema=="2" && NF==4 && $2!="" && $4!="" {id=$1; name=$2; url=$4}
      name!="" && url!="" {
        key=(id!="" ? "I" SUBSEP id : "U" SUBSEP url)
        if(!(key in seen)){seen[key]=1; print id,name,url}
        id=name=url=""
      }
    ' "$_fsi_file" >"$_fsi_tmp" || ! mv "$_fsi_tmp" "$_fsi_file"; then
      rm -f "$_fsi_tmp" 2>/dev/null
      return 1
    fi
  fi

  _fsi_marker_tmp="$DATA_DIR/.favorites_schema.$$"
  if ! printf '%s\n' "$FAVORITES_SCHEMA" >"$_fsi_marker_tmp" ||
     ! mv "$_fsi_marker_tmp" "$_fsi_marker"; then
    rm -f "$_fsi_marker_tmp" 2>/dev/null
    return 1
  fi
  return 0
}

favorites_schema_init >/dev/null 2>&1 || :
unset _fsi_file _fsi_marker _fsi_old _fsi_tag _fsi_backup _fsi_tmp _fsi_marker_tmp

log() {
  printf '%s %s\n' "$(date '+%H:%M:%S')" "$*" >>"$LOG_FILE" 2>/dev/null
}

log_memory() {
  _lm_stage="$1"
  _lm_avail=$(awk '/^MemAvailable:/{print $2; found=1; exit} /^MemFree:/{free=$2} END{if(!found && free!="") print free}' /proc/meminfo 2>/dev/null | head -n1)
  [ -n "$_lm_avail" ] || _lm_avail="unknown"
  log "memory stage=$_lm_stage available_kb=$_lm_avail"
  unset _lm_stage _lm_avail
}

log_process_rss() {
  _lr_stage="$1"; _lr_pid="$2"; _lr_name="$3"
  case "$_lr_pid" in ''|*[!0-9]*) return 0 ;; esac
  _lr_rss=$(awk '/^VmRSS:/{print $2; exit}' "/proc/$_lr_pid/status" 2>/dev/null)
  [ -n "$_lr_rss" ] && log "rss stage=$_lr_stage process=$_lr_name pid=$_lr_pid rss_kb=$_lr_rss"
  unset _lr_stage _lr_pid _lr_name _lr_rss
}

# Run ffplay while guarding only its startup phase. Old Onion ffplay can block
# inside network/demux initialization before its SDL event loop starts; in that
# state even MENU is ignored and the physical device appears frozen. Once video
# metadata or sustained decoder CPU activity is observed, the guard disengages
# and live playback is allowed to run without a time limit.
run_ffplay_with_startup_guard() {
  _ffg_err="$1"; shift
  _ffg_limit="${FFPLAY_STARTUP_LIMIT:-18}"
  case "$_ffg_limit" in ''|*[!0-9]*) _ffg_limit=18 ;; esac
  FFPLAY_STARTUP_TIMEOUT=0
  "$@" 2>"$_ffg_err" &
  _ffg_pid=$!
  _ffg_elapsed=0
  _ffg_ready=0
  _ffg_prev=$(awk '{print $14+$15}' "/proc/$_ffg_pid/stat" 2>/dev/null)
  case "$_ffg_prev" in ''|*[!0-9]*) _ffg_prev=0 ;; esac

  while kill -0 "$_ffg_pid" 2>/dev/null && [ "$_ffg_elapsed" -lt "$_ffg_limit" ]; do
    sleep 2
    _ffg_elapsed=$((_ffg_elapsed+2))
    kill -0 "$_ffg_pid" 2>/dev/null || break

    if grep -q 'Video:' "$_ffg_err" 2>/dev/null; then
      _ffg_ready=1
      log "ffplay startup ready reason=video elapsed=${_ffg_elapsed}s pid=$_ffg_pid"
      break
    fi

    _ffg_cpu=$(awk '{print $14+$15}' "/proc/$_ffg_pid/stat" 2>/dev/null)
    case "$_ffg_cpu" in ''|*[!0-9]*) _ffg_cpu="$_ffg_prev" ;; esac
    _ffg_delta=$((_ffg_cpu-_ffg_prev))
    _ffg_prev="$_ffg_cpu"
    # Ignore short initialization bursts. Sustained decode on the single-core
    # Miyoo easily exceeds 25 ticks per two seconds once frames are flowing.
    if [ "$_ffg_elapsed" -ge 4 ] && [ "$_ffg_delta" -ge 25 ]; then
      _ffg_ready=1
      log "ffplay startup ready reason=cpu delta=$_ffg_delta elapsed=${_ffg_elapsed}s pid=$_ffg_pid"
      break
    fi
  done

  if kill -0 "$_ffg_pid" 2>/dev/null && [ "$_ffg_ready" = "0" ]; then
    FFPLAY_STARTUP_TIMEOUT=1
    log "ffplay startup timeout elapsed=${_ffg_elapsed}s pid=$_ffg_pid"
    kill "$_ffg_pid" 2>/dev/null || :
    _ffg_stop_wait=0
    while kill -0 "$_ffg_pid" 2>/dev/null && [ "$_ffg_stop_wait" -lt 3 ]; do
      sleep 1
      _ffg_stop_wait=$((_ffg_stop_wait+1))
    done
    if kill -0 "$_ffg_pid" 2>/dev/null; then
      log "ffplay startup timeout forcing kill pid=$_ffg_pid"
      kill -9 "$_ffg_pid" 2>/dev/null || :
    fi
  fi

  wait "$_ffg_pid" 2>/dev/null
  _ffg_rc=$?
  return "$_ffg_rc"
}

# Keep logs bounded so a flaky stream cannot fill the SD card.
if [ -f "$LOG_FILE" ]; then
  _sz=$(wc -c <"$LOG_FILE" 2>/dev/null || echo 0)
  [ "${_sz:-0}" -gt 262144 ] && tail -c 131072 "$LOG_FILE" >"$LOG_FILE.tmp" 2>/dev/null && mv "$LOG_FILE.tmp" "$LOG_FILE"
  unset _sz
fi

setting_get() {
  _k="$1"; _d="$2"
  _v=$(sed -n "s/^${_k}=//p" "$DATA_DIR/settings.conf" 2>/dev/null | tail -n 1)
  [ -n "$_v" ] || _v="$_d"
  printf '%s' "$_v"
  unset _k _d _v
}

setting_set() {
  _k="$1"; _v="$2"; _tmp="$DATA_DIR/.settings.tmp"
  if [ -f "$DATA_DIR/settings.conf" ]; then
    awk -F= -v k="$_k" -v v="$_v" 'BEGIN{done=0} $1==k {print k "=" v; done=1; next} {print} END{if(!done) print k "=" v}' \
      "$DATA_DIR/settings.conf" >"$_tmp"
  else
    printf '%s=%s\n' "$_k" "$_v" >"$_tmp"
  fi
  if [ -s "$_tmp" ]; then mv "$_tmp" "$DATA_DIR/settings.conf"; else rm -f "$_tmp"; fi
  unset _k _v _tmp
}

notify() { printf '%s' "$1" >"$NOTICE_FILE"; }

safe_name() {
  printf '%s' "$1" | tr '/: ?&=#%\\' '___________' | tr -cd 'A-Za-z0-9._-'
}

fetch_url() {
  _url="$1"; _out="$2"; _tmp="${_out}.tmp"
  rm -f "$_tmp"
  log "HTTP fetch $_url"
  if curl -L -f -sS --connect-timeout 8 --max-time 35 -A "PocketTV/$APP_VERSION" "$_url" -o "$_tmp" 2>>"$LOG_FILE"; then :
  elif curl -k -L -f -sS --connect-timeout 8 --max-time 35 -A "PocketTV/$APP_VERSION" "$_url" -o "$_tmp" 2>>"$LOG_FILE"; then :
  else rm -f "$_tmp"; return 1
  fi
  [ -s "$_tmp" ] || { rm -f "$_tmp"; return 1; }
  mv "$_tmp" "$_out"
  return 0
}

set_performance() {
  _g=/sys/devices/system/cpu/cpu0/cpufreq/scaling_governor
  [ -w "$_g" ] && printf 'performance\n' >"$_g" 2>/dev/null
  unset _g
}
set_ondemand() {
  _g=/sys/devices/system/cpu/cpu0/cpufreq/scaling_governor
  [ -w "$_g" ] && printf 'ondemand\n' >"$_g" 2>/dev/null
  unset _g
}

runtime_check() {
  _bad=""
  [ -x "$APP_DIR/bin/pockettv-ui" ] || _bad="$_bad pockettv-ui"
  [ -x "$SYS_DIR/bin/ffplay" ] || _bad="$_bad ffplay"
  command -v curl >/dev/null 2>&1 || _bad="$_bad curl"
  command -v awk >/dev/null 2>&1 || _bad="$_bad awk"
  command -v sed >/dev/null 2>&1 || _bad="$_bad sed"
  if [ -n "$_bad" ]; then
    log "runtime missing:$_bad"
    printf '%s' "$_bad"
    return 1
  fi
  return 0
}
