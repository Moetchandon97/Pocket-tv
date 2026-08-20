#!/bin/sh
# PocketTV entry point.
# The native Go UI owns the framebuffer while browsing, then exits before
# ffplay starts. It is recreated after playback, keeping peak memory low.

progdir=$(cd -- "$(dirname "$0")" >/dev/null 2>&1 && pwd -P)
sysdir=/mnt/SDCARD/.tmp_update
export APP_DIR="$progdir" SYS_DIR="$sysdir"
. "$progdir/lib/common.sh"
. "$progdir/lib/m3u.sh"

log "=== PocketTV $APP_VERSION starting ==="
rm -f "$QUIT_FILE" "$REQ_FILE" "$CAND_FILE" "$ACTION_FILE"

runtime_check >/dev/null 2>&1 || log "runtime preflight has missing components"

# Best-effort RTC correction for playlist/API TLS. The local bridge deliberately
# tolerates an invalid clock because Mini/Mini+ units may boot without sane RTC.
if [ -x "$sysdir/bin/ntpdate" ]; then
  ( "$sysdir/bin/ntpdate" -b -t 5 time.cloudflare.com >/dev/null 2>&1 || true ) &
fi

# Local HTTP reverse proxy gives the old Onion ffplay HTTPS/HLS support and
# performs master-playlist variant selection before ffplay sees the stream.
BRIDGE="$progdir/bin/pockettv-bridge"
UI="$progdir/bin/pockettv-ui"
BRIDGE_PID_FILE="$RUN_DIR/bridge.pid"
bridgepid=""
# A hard power/app kill cannot run cleanup. Retire only the PID we recorded on
# the previous launch; never blanket-kill unrelated processes.
if [ -r "$BRIDGE_PID_FILE" ]; then
  _oldpid=""; read -r _oldpid <"$BRIDGE_PID_FILE" 2>/dev/null
  case "$_oldpid" in ''|*[!0-9]*) ;; *) kill "$_oldpid" 2>/dev/null; sleep 1 ;; esac
  rm -f "$BRIDGE_PID_FILE"
fi

stop_bridge() {
  case "$bridgepid" in
    ''|*[!0-9]*) ;;
    *)
      log_process_rss "before-stop" "$bridgepid" "bridge"
      kill "$bridgepid" 2>/dev/null
      wait "$bridgepid" 2>/dev/null
      ;;
  esac
  bridgepid=""
  rm -f "$BRIDGE_PID_FILE"
}

start_bridge() {
  [ -x "$BRIDGE" ] || { log "bridge binary missing"; return 1; }
  log_memory "before-bridge"
  GOMEMLIMIT=24MiB GOGC=50 GOMAXPROCS=1 "$BRIDGE" -port "$BRIDGE_PORT" >>"$LOG_FILE" 2>&1 &
  bridgepid=$!
  printf '%s\n' "$bridgepid" >"$BRIDGE_PID_FILE"
  _n=0
  while [ "$_n" -lt 10 ]; do
    if curl -s --connect-timeout 1 --max-time 1 "http://127.0.0.1:$BRIDGE_PORT/health" 2>/dev/null | grep -q '^ok'; then
      log "bridge ready pid=$bridgepid"
      log_process_rss "ready" "$bridgepid" "bridge"
      return 0
    fi
    kill -0 "$bridgepid" 2>/dev/null || break
    sleep 1
    _n=$((_n+1))
  done
  log "bridge failed to start"
  stop_bridge
  return 1
}

cleanup_runtime() {
  stop_bridge
  set_ondemand
  rm -f /tmp/stay_awake "$REQ_FILE" "$CAND_FILE" "$QUIT_FILE" "$ACTION_FILE"
}
trap cleanup_runtime 0
trap 'exit 0' HUP INT TERM

build_filters() {
  PF_PANEL_W=640; PF_PANEL_H=480
  _fit="scale=w='trunc(iw*min($PF_PANEL_W/iw,$PF_PANEL_H/ih)/2)*2'"
  _fit="$_fit:h='trunc(ih*min($PF_PANEL_W/iw,$PF_PANEL_H/ih)/2)*2',setsar=1"
  if [ "$(setting_get letterbox 1)" = "1" ]; then
    VF="$_fit,pad=$PF_PANEL_W:$PF_PANEL_H:($PF_PANEL_W-iw)/2:($PF_PANEL_H-ih)/2"
  else
    VF="scale=$PF_PANEL_W:$PF_PANEL_H,setsar=1"
  fi
  [ "$(setting_get flip 1)" = "1" ] && VF="$VF,hflip,vflip"
  AF="aformat=channel_layouts=stereo"
}

log_decoded_stream() {
  _f="$1"
  _v=$(grep -m1 'Video:' "$_f" 2>/dev/null | sed 's/.*Video: //; s/([^)]*)//g; s/  */ /g' | cut -c1-120)
  _a=$(grep -m1 'Audio:' "$_f" 2>/dev/null | sed 's/.*Audio: //; s/([^)]*)//g; s/  */ /g' | cut -c1-120)
  [ -n "$_v" ] && log "decoded video: $_v"
  [ -n "$_a" ] && log "decoded audio: $_a"
}

# play_once <candidate-row> <HLS-profile> <normal|aggressive>
# return 0 when playback was credible (including user-initiated exit), nonzero
# when ffplay failed almost immediately and another strategy is worth trying.
play_once() {
  _row="$1"; _profile="$2"; _mode="$3"
  _url=$(printf '%s' "$_row" | cut -f1)
  _name=$(printf '%s' "$_row" | cut -f2)
  _ref=$(printf '%s' "$_row" | cut -f4)
  _ua=$(printf '%s' "$_row" | cut -f5)
  _origin=$(printf '%s' "$_row" | cut -f7)
  [ -n "$_url" ] || return 1

  case "$_url" in
    http://*|https://*)
      if [ -n "$bridgepid" ]; then
        _play=$($BRIDGE -port "$BRIDGE_PORT" url "$_url" "$_ref" "$_ua" "$_origin" "$_profile")
      else
        case "$_url" in
          https://*) log "cannot play HTTPS without bridge: $_url"; return 1 ;;
          *) _play="$_url" ;;
        esac
      fi ;;
    *) _play="$_url" ;;
  esac

  build_filters
  set_performance
  touch /tmp/stay_awake
  _err="$RUN_DIR/ffplay.err"
  : >"$_err"
  _t0=$(date +%s)
  log "attempt mode=$_mode profile=$_profile name=$_name url=$_url"
  log_memory "before-ffplay"
  log_process_rss "before-ffplay" "$bridgepid" "bridge"

  # The custom Onion ffplay is based on old FFmpeg. These options existed in
  # that generation: -fast, -lowres, -sync, -framedrop and -autoexit.
  # Normal mode already enables frame dropping and non-spec fast decode.
  # Aggressive mode additionally requests reduced-resolution decode where the
  # codec supports it and uses external-clock sync so a slow decoder drops
  # video instead of dragging a live broadcast further and further behind.
  if [ "$_mode" = "aggressive" ]; then
    run_ffplay_with_startup_guard "$_err" "$sysdir/bin/ffplay" \
      -autoexit -loglevel info -nostats -sn -fast -framedrop -lowres 1 -sync ext \
      -probesize 262144 -analyzeduration 1000000 \
      -vf "$VF" -af "$AF" -i "$_play"
  else
    run_ffplay_with_startup_guard "$_err" "$sysdir/bin/ffplay" \
      -autoexit -loglevel info -nostats -sn -fast -framedrop \
      -probesize 262144 -analyzeduration 1000000 \
      -vf "$VF" -af "$AF" -i "$_play"
  fi
  _rc=$?
  _elapsed=$(( $(date +%s) - _t0 ))
  rm -f /tmp/stay_awake
  set_ondemand
  log_memory "after-ffplay"
  log_process_rss "after-ffplay" "$bridgepid" "bridge"

  log "ffplay rc=$_rc elapsed=${_elapsed}s name=$_name mode=$_mode profile=$_profile"
  log_decoded_stream "$_err"

  if [ "$FFPLAY_STARTUP_TIMEOUT" = "1" ]; then
    _e=$(tail -n 7 "$_err" 2>/dev/null | tr '\n' ' ' | cut -c1-420)
    [ -n "$_e" ] && log "ffplay startup-timeout detail: $_e"
    return 2
  fi

  # ffplay normally returns 0 when the user leaves with MENU. Even with a
  # non-zero code, a stream that visibly ran for a while was real playback and
  # must not unexpectedly jump to a different URL after the user exits.
  if [ "$_rc" -eq 0 ] || [ "$_elapsed" -ge 8 ]; then
    return 0
  fi

  _e=$(tail -n 7 "$_err" 2>/dev/null | tr '\n' ' ' | cut -c1-420)
  [ -n "$_e" ] && log "ffplay quick-fail: $_e"
  return 1
}

playback_failure_notice() {
  _pf_err="$RUN_DIR/ffplay.err"
  if grep -Eqi '401|403|forbidden|unauthorized' "$_pf_err" 2>/dev/null; then
    printf 'Channel source rejected the connection.'
  elif grep -Eqi 'timed out|resolve|network|connection|HTTP error|Server returned' "$_pf_err" 2>/dev/null; then
    printf 'Channel network connection failed.'
  elif grep -Eqi 'Invalid data|decoder|codec|could not find codec|unsupported' "$_pf_err" 2>/dev/null; then
    printf 'Channel video format is not supported.'
  else
    printf 'Channel could not be played after source retries.'
  fi
}

play_request() {
  _display=""
  IFS= read -r _display <"$REQ_FILE"
  rm -f "$REQ_FILE"
  [ -s "$CAND_FILE" ] || { notify "Playback request has no stream candidates."; return 0; }

  _configured=$(setting_get stream_profile auto)
  case "$_configured" in auto|safe|quality|original) ;; *) _configured=auto ;; esac
  _fallback=$(setting_get auto_fallback 1)
  _attempt=0
  _success=0

  while IFS= read -r _row; do
    [ -n "$_row" ] || continue
    _attempt=$((_attempt+1))
    _cname=$(printf '%s' "$_row" | cut -f2)
    log "candidate #$_attempt for $_display: $_cname"

    play_once "$_row" "$_configured" normal
    _play_rc=$?
    if [ "$_play_rc" -eq 0 ]; then
      _success=1; break
    fi

    # A startup hang is source-specific and repeating the same URL in Safe
    # mode only freezes the device for another timeout window. Move directly
    # to the next independently hosted candidate.
    if [ "$_play_rc" -eq 2 ]; then
      log "candidate #$_attempt startup hung; skipping same-URL safe retry"
      continue
    fi

    [ "$_fallback" = "1" ] || break

    # The second pass forces the lowest non-HEVC HLS variant when a master
    # playlist exists, while also enabling the decoder's aggressive options.
    if play_once "$_row" safe aggressive; then
      _success=1; break
    fi
  done <"$CAND_FILE"

  rm -f "$CAND_FILE"
  if [ "$_success" = "0" ]; then
    _failure=$(playback_failure_notice)
    notify "$_failure See data/pockettv.log."
  fi
}

while :; do
  rm -f "$REQ_FILE" "$ACTION_FILE"
  cd "$progdir" || break
  GOMEMLIMIT=40MiB GOGC=75 GOMAXPROCS=1 "$UI"
  rc=$?
  [ -f "$QUIT_FILE" ] && { rm -f "$QUIT_FILE"; break; }

  if [ -s "$ACTION_FILE" ]; then
    _action=""; IFS= read -r _action <"$ACTION_FILE" 2>/dev/null
    case "$_action" in
      UPDATE_DB)
        if update_channel_database; then
          favorites_refresh_from_catalog "$CATALOG_STREAMS" "$CATALOG_LOGICAL" ||
            log "favorite refresh after catalog update failed"
          _cc=$(catalog_meta_get "channels" "?")
          _sc=$(catalog_meta_get "streams" "?")
          notify "Database updated: $_cc channels / $_sc streams."
        else
          notify "Database update failed. The current database was kept."
        fi
        rm -f "$ACTION_FILE"
        continue ;;
      SYNC_PLAYLIST)
        _playlist_index=$(sed -n '2p' "$ACTION_FILE" 2>/dev/null | tr -d '\r')
        rm -f "$ACTION_FILE"
        case "$_playlist_index" in
          ''|*[!0-9]*) notify "Playlist request was invalid."; continue ;;
        esac
        _playlist_record=$(playlist_source_at "$_playlist_index")
        _playlist_label=${_playlist_record%%|*}
        _playlist_url=${_playlist_record#*|}
        if [ -z "$_playlist_record" ] || [ "$_playlist_url" = "$_playlist_record" ]; then
          notify "Playlist record was not found."
          continue
        fi
        _parsed_playlist=$(ensure_playlist "$_playlist_url")
        if [ -n "$_parsed_playlist" ] && [ -s "$_parsed_playlist" ]; then
          mkdir -p "$DATA_DIR/playlists"
          _playlist_dest="$DATA_DIR/playlists/${_playlist_index}.tsv"
          if cp "$_parsed_playlist" "${_playlist_dest}.new" && mv "${_playlist_dest}.new" "$_playlist_dest" &&
             printf '%s\n' "$_playlist_url" >"$DATA_DIR/playlists/${_playlist_index}.url"; then
            {
              printf 'mode=playlist\n'
              printf 'value=%s\n' "$_playlist_index"
            } >"$DATA_DIR/resume.ctx"
            _playlist_count=$(wc -l <"$_playlist_dest" 2>/dev/null | tr -d ' ')
            notify "Playlist ready: $_playlist_label / ${_playlist_count:-0} streams."
          else
            rm -f "${_playlist_dest}.new"
            notify "Playlist could not be saved."
          fi
        else
          notify "Playlist download failed. The previous cache was kept."
        fi
        continue ;;
      *) log "unknown UI action=[$_action]" ;;
    esac
    rm -f "$ACTION_FILE"
  fi

  if [ -f "$REQ_FILE" ]; then
    if start_bridge; then
      play_request
    else
      rm -f "$REQ_FILE" "$CAND_FILE"
      notify "Playback bridge could not start. See data/pockettv.log."
    fi
    stop_bridge
    log_memory "after-playback-cleanup"
    continue
  fi
  log "native UI exited rc=$rc with no request"
  break
done

log "=== PocketTV $APP_VERSION exit ==="
