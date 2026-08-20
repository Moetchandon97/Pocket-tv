#!/bin/sh
# M3U fetch, parse, category indexing and favorites.

CACHE_SCHEMA_VERSION=3

cache_schema_init() {
  _marker="$CACHE_DIR/.schema"
  _old=""
  [ -r "$_marker" ] && read -r _old <"$_marker" 2>/dev/null
  if [ "$_old" != "$CACHE_SCHEMA_VERSION" ]; then
    # Parsed TSV format/semantics changed. Keep downloaded M3U files so an
    # update works offline, but rebuild every TSV from the original EXTINF
    # metadata instead of reusing stale rows from an older app version.
    rm -f "$CACHE_DIR"/*.tsv "$CACHE_DIR"/*.menu 2>/dev/null
    printf '%s\n' "$CACHE_SCHEMA_VERSION" >"$_marker"
    log "playlist cache schema $_old -> $CACHE_SCHEMA_VERSION; reparsing names"
  fi
  unset _marker _old
}

playlist_key() {
  printf '%s' "$1" | cksum | awk '{print $1}'
}

playlist_path() {
  printf '%s/%s.m3u' "$CACHE_DIR" "$(playlist_key "$1")"
}

playlist_tsv_path() {
  printf '%s/%s.tsv' "$CACHE_DIR" "$(playlist_key "$1")"
}

cache_is_fresh() {
  _f="$1"; _mins=$(setting_get cache_minutes 15)
  [ -s "$_f" ] || return 1
  _now=$(date +%s); _mt=$(date -r "$_f" +%s 2>/dev/null || echo 0)
  [ $((_now-_mt)) -lt $((_mins*60)) ] 2>/dev/null
}

# Output columns:
# 1 URL  2 name  3 group  4 referer  5 user-agent  6 tvg-id  7 origin
parse_m3u() {
  _in="$1"; _out="$2"
  awk '
    function attr(s,k,   p,t){
      p=index(s,k"=\""); if(!p)return ""; t=substr(s,p+length(k)+2); sub(/\".*/,"",t); return t
    }
    function clean(s){gsub(/[\t\r\n]/," ",s); sub(/^[[:space:]]+/,"",s); sub(/[[:space:]]+$/,"",s); return s}
    BEGIN{name="";group="";ref="";ua="";id="";origin=""}
    /^[[:space:]]*#EXTINF:/ {
      x=$0
      sub(/^[[:space:]]*/,"",x)
      sub(/\r$/, "", x)
      c=index(x,",")
      if(c){name=substr(x,c+1); meta=substr(x,1,c-1)} else {name="";meta=x}
      group=attr(meta,"group-title")
      id=attr(meta,"tvg-id")
      ref=""; ua=""; origin=""
      next
    }
    /^[[:space:]]*#EXTVLCOPT:http-referrer=/ {
      ref=$0; sub(/^[[:space:]]*#EXTVLCOPT:http-referrer=/,"",ref); sub(/\r$/, "", ref); next
    }
    /^[[:space:]]*#EXTVLCOPT:http-user-agent=/ {
      ua=$0; sub(/^[[:space:]]*#EXTVLCOPT:http-user-agent=/,"",ua); sub(/\r$/, "", ua); next
    }
    /^[[:space:]]*#EXTVLCOPT:http-origin=/ {
      origin=$0; sub(/^[[:space:]]*#EXTVLCOPT:http-origin=/,"",origin); sub(/\r$/, "", origin); next
    }
    /^[[:space:]]*#/ {next}
    /^[[:space:]]*$/ {next}
    {
      url=clean($0)
      n=clean(name)
      tid=clean(id)

      # EXTINF name is authoritative. If a malformed third-party playlist
      # genuinely omitted it, tvg-id is still a real channel identifier and
      # is much more useful than an invented "Channel 17" label.
      if(n==""){
        n=tid
        sub(/\.[A-Za-z][A-Za-z](@[^[:space:]]*)?$/, "", n)
        sub(/@[^[:space:]]*$/, "", n)
      }
      if(n=="") n=url

      print clean(url) "\t" n "\t" clean(group) "\t" clean(ref) "\t" clean(ua) "\t" tid "\t" clean(origin)
      name="";group="";ref="";ua="";id="";origin=""
    }
  ' "$_in" >"$_out"
  [ -s "$_out" ]
}
ensure_playlist() {
  _url="$1"
  cache_schema_init
  _m3u=$(playlist_path "$_url")
  _tsv=$(playlist_tsv_path "$_url")

  if ! cache_is_fresh "$_m3u"; then
    log "fetch playlist $_url"
    if fetch_url "$_url" "$_m3u"; then
      parse_m3u "$_m3u" "$_tsv" || return 1
    elif [ ! -s "$_m3u" ]; then
      return 1
    else
      log "playlist fetch failed; using stale cache $_m3u"
    fi
  fi

  # Never trust a parsed cache whose visible name column is missing.
  # Reparse from the downloaded M3U before presenting it.
  _valid=0
  if [ -s "$_tsv" ]; then
    awk -F "$TABC" 'NF>=2 && $2!="" {ok=1; exit} END{exit !ok}' "$_tsv" >/dev/null 2>&1 && _valid=1
  fi
  if [ "$_valid" != "1" ]; then
    [ -s "$_m3u" ] || return 1
    log "parsed playlist missing channel names; rebuilding $_tsv"
    parse_m3u "$_m3u" "$_tsv" || return 1
  fi

  printf '%s' "$_tsv"
  unset _valid
}

# Return one zero-based custom source record using the same rules as the Go
# UI. Comments, blank lines, surrounding whitespace and Windows CRLF endings
# never shift playlist indices.
playlist_source_at() {
  _psa_index="$1"
  case "$_psa_index" in ''|*[!0-9]*) return 1 ;; esac
  _psa_wanted=$((_psa_index+1))
  awk -v wanted="$_psa_wanted" '
    {line=$0; sub(/\r$/, "", line); sub(/^[[:space:]]+/, "", line); sub(/[[:space:]]+$/, "", line)}
    line ~ /^#/ || line == "" {next}
    {seen++; if(seen==wanted){print line; found=1; exit}}
    END{exit !found}
  ' "$DATA_DIR/sources.txt" 2>/dev/null
}

# Device font is ASCII-only in many Onion builds. These labels are UI-only;
# stream metadata is kept untouched in the parsed TSV.
ascii_transliterate() {
  # Literal UTF-8 substitutions work as byte strings even under LC_ALL=C.
  sed \
    -e 's/Ç/C/g' -e 's/Ğ/G/g' -e 's/İ/I/g' -e 's/Ö/O/g' -e 's/Ş/S/g' -e 's/Ü/U/g' \
    -e 's/ç/c/g' -e 's/ğ/g/g' -e 's/ı/i/g' -e 's/ö/o/g' -e 's/ş/s/g' -e 's/ü/u/g'
}

ascii_display() {
  # This exact printable-ASCII range is supported by the old BusyBox tr on
  # OnionOS. Octal ranges can be interpreted differently and erase letters.
  printf '%s' "$1" | ascii_transliterate | tr -cd ' -~'
}

groups_menu() {
  _tsv="$1"; _out="$2"; _raw="$RUN_DIR/groups.raw.$$"
  {
    printf 'ALL\tAll Channels\t\n'
    awk -F "$TABC" '{g=$3; if(g=="")g="Other"; if(!seen[g]++)print g}' "$_tsv" | sort -f >"$_raw"
    while IFS= read -r _g; do
      [ -n "$_g" ] || continue
      _d=$(ascii_display "$_g"); [ -n "$_d" ] || _d="Other"
      printf 'GROUP:%s\t%s\t\n' "$_g" "$_d"
    done <"$_raw"
  } >"$_out"
  rm -f "$_raw"
}

# Extract a numeric resolution hint from a display label. Shell wrapper used
# for diagnostics only; hot paths use the equivalent awk expression below.
resolution_hint() {
  printf '%s' "$1" | sed -n 's/.*(\([0-9][0-9]*\)p).*/\1/p'
}

# Print the canonical UI name of one parsed stream row.
# Input is a full 7-column parsed TSV row.
channel_display_name() {
  printf '%s\n' "$1" | awk -F "$TABC" '
    {
      label=$2
      if(label==""){
        label=$6
        sub(/\.[A-Za-z][A-Za-z](@[^[:space:]]*)?$/, "", label)
        sub(/@[^[:space:]]*$/, "", label)
      }
      if(label==""){
        label=$1
        sub(/^https?:\/\//, "", label)
        sub(/\/.*/, "", label)
      }
      gsub(/\r/,"",label)
      gsub(/[[:space:]]*\((360p|480p|576p|720p|900p|1080p|1440p|2160p|4K)\)/,"",label)
      gsub(/[[:space:]]*\[(Not 24\/7|Geo-blocked|Geo-blocked in[^]]*)\]/,"",label)
      sub(/^[[:space:]]+/,"",label)
      sub(/[[:space:]]+$/,"",label)
      print label
    }'
}

# channels_menu now exposes logical TV channels, not raw stream rows.
#
# Multiple rows with the same tvg-id are one channel. We retain the lightest
# source row as the menu payload so Miyoo tries the most realistic direct URL
# first, while build_candidates() still keeps the other URLs as fallbacks.
channels_menu() {
  _tsv="$1"; _group="$2"; _out="$3"; _low=$(setting_get low_power_filter 0)
  _group=${_group#GROUP:}

  awk -F "$TABC" -v g="$_group" -v low="$_low" 'BEGIN{OFS="\t"}
    function cleanname(label, id, url) {
      if(label==""){
        label=id
        sub(/\.[A-Za-z][A-Za-z](@[^[:space:]]*)?$/, "", label)
        sub(/@[^[:space:]]*$/, "", label)
      }
      if(label==""){
        label=url
        sub(/^https?:\/\//, "", label)
        sub(/\/.*/, "", label)
      }
      gsub(/\r/,"",label)
      gsub(/[[:space:]]*\((360p|480p|576p|720p|900p|1080p|1440p|2160p|4K)\)/,"",label)
      gsub(/[[:space:]]*\[(Not 24\/7|Geo-blocked|Geo-blocked in[^]]*)\]/,"",label)
      sub(/^[[:space:]]+/,"",label)
      sub(/[[:space:]]+$/,"",label)
      return label
    }
    function rank(label) {
      if(label ~ /\(360p\)/) return 360
      if(label ~ /\(480p\)/) return 480
      if(label ~ /\(576p\)/) return 576
      if(label ~ /\(720p\)/) return 720
      if(label ~ /\(900p\)/) return 900
      if(label ~ /\(1080p\)/) return 1080
      if(label ~ /\(1440p\)/) return 1440
      if(label ~ /\(2160p\)|\(4K\)/) return 2160
      return 5000
    }
    {
      grp=$3; if(grp=="")grp="Other"
      if(g!="ALL" && grp!=g) next

      raw=$2
      r=rank(raw)
      if(low==1 && r>=1080 && r<5000) next

      name=cleanname(raw,$6,$1)
      key=$6
      if(key=="") key="NAME:" tolower(name)

      if(!(key in seen)){
        seen[key]=1
        order[++n]=key
        bestnr[key]=NR
        bestname[key]=name
        bestrank[key]=r
      } else {
        # Prefer the lightest direct source as the representative row.
        if(r < bestrank[key]){
          bestnr[key]=NR
          bestrank[key]=r
        }
      }
    }
    END{
      for(i=1;i<=n;i++){
        k=order[i]
        print bestnr[k],bestname[k]
      }
    }' "$_tsv" >"$_out"
}

# selected row first, then alternate public streams for the same tvg-id,
# ordered low-to-high resolution. iptv-org frequently has several URLs for the
# same channel; this gives the player an automatic escape hatch from a heavy or
# dead source without requiring another trip through the menus.
build_candidates() {
  _tsv="$1"; _lineno="$2"; _out="$3"
  _row=$(sed -n "${_lineno}p" "$_tsv")
  [ -n "$_row" ] || { : >"$_out"; return 1; }
  printf '%s\n' "$_row" >"$_out"
  _id=$(printf '%s' "$_row" | cut -f6)
  [ -n "$_id" ] || return 0

  awk -F "$TABC" -v id="$_id" -v skip="$_lineno" 'BEGIN{OFS="\t"}
    NR!=skip && $6==id {
      r=5000;
      if($2 ~ /\(360p\)/) r=360;
      else if($2 ~ /\(480p\)/) r=480;
      else if($2 ~ /\(576p\)/) r=576;
      else if($2 ~ /\(720p\)/) r=720;
      else if($2 ~ /\(900p\)/) r=900;
      else if($2 ~ /\(1080p\)/) r=1080;
      else if($2 ~ /\(1440p\)/) r=1440;
      else if($2 ~ /\(2160p\)|\(4K\)/) r=2160;
      print r,NR,$0
    }' "$_tsv" | sort -t "$TABC" -k1,1n -k2,2n | cut -f3- >>"$_out"

  # Keep memory/startup bounded: selected source plus two alternatives.
  sed -n '1,3p' "$_out" >"$_out.tmp" && mv "$_out.tmp" "$_out"
  return 0
}

# A favorite is identified by tvg-id when available, not only by the exact
# stream URL. Public IPTV repositories often expose the same channel through
# several URLs/resolutions. URL-only matching made a channel look impossible
# to remove if another source for the same channel remained in favorites.

# Build a compact logical channel catalog:
# line-number<TAB>canonical-name<TAB>tvg-id
# It contains one UI row per logical channel, while the full parsed TSV keeps
# every stream mirror for fallback playback.
# Local global catalog -------------------------------------------------------
# Normal browsing/search never performs an HTTP request in v2.9.
migrate_existing_catalog() {
  mkdir -p "$CATALOG_DIR"

  if [ ! -s "$CATALOG_STREAMS" ] && [ -s "$CACHE_DIR/global.streams.tsv" ]; then
    cp "$CACHE_DIR/global.streams.tsv" "$CATALOG_STREAMS" 2>/dev/null || return 1
  fi
  if [ ! -s "$CATALOG_LOGICAL" ] && [ -s "$CACHE_DIR/global.logical.tsv" ]; then
    cp "$CACHE_DIR/global.logical.tsv" "$CATALOG_LOGICAL" 2>/dev/null || return 1
  fi

  if [ -s "$CATALOG_STREAMS" ] && [ -s "$CATALOG_LOGICAL" ] && [ ! -s "$CATALOG_META" ]; then
    _lc=$(wc -l <"$CATALOG_LOGICAL" | tr -d ' ')
    _sc=$(wc -l <"$CATALOG_STREAMS" | tr -d ' ')
    {
      printf 'updated_epoch=%s\n' "$(date +%s)"
      printf 'channels=%s\n' "${_lc:-0}"
      printf 'streams=%s\n' "${_sc:-0}"
      printf 'source=migrated-v2.8\n'
    } >"$CATALOG_META"
  fi

  [ -s "$CATALOG_STREAMS" ] && [ -s "$CATALOG_LOGICAL" ]
}

ensure_local_catalog() {
  migrate_existing_catalog >/dev/null 2>&1 || :
  [ -s "$CATALOG_STREAMS" ] && [ -s "$CATALOG_LOGICAL" ] || return 1
  printf '%s\t%s' "$CATALOG_STREAMS" "$CATALOG_LOGICAL"
}

catalog_meta_get() {
  _k="$1"; _d="${2:-}"
  _v=""
  [ -r "$CATALOG_META" ] && _v=$(sed -n "s/^${_k}=//p" "$CATALOG_META" | tail -n1)
  [ -n "$_v" ] && printf '%s' "$_v" || printf '%s' "$_d"
}

update_channel_database() {
  mkdir -p "$CATALOG_DIR"
  _work="$RUN_DIR/catalog-update"
  rm -rf "$_work"
  mkdir -p "$_work" || return 1

  _channels="$_work/channels.json"
  _streams="$_work/streams.json"
  _new_streams="$_work/global.streams.tsv"
  _new_logical="$_work/global.logical.tsv"

  log "manual channel database update started"

  fetch_url "$CHANNELS_API" "$_channels" || {
    log "channel database update failed: channels.json"
    rm -rf "$_work"
    return 1
  }
  fetch_url "$STREAMS_API" "$_streams" || {
    log "channel database update failed: streams.json"
    rm -rf "$_work"
    return 1
  }

  "$APP_DIR/bin/pockettv-bridge" catalog \
    "$_channels" "$_streams" "$_new_streams" "$_new_logical" >>"$LOG_FILE" 2>&1 || {
      log "channel database update failed: catalog build"
      rm -rf "$_work"
      return 1
    }

  _lc=$(wc -l <"$_new_logical" | tr -d ' ')
  _sc=$(wc -l <"$_new_streams" | tr -d ' ')
  case "$_lc" in ''|*[!0-9]*) _lc=0 ;; esac
  case "$_sc" in ''|*[!0-9]*) _sc=0 ;; esac

  [ "$_lc" -ge 1000 ] && [ "$_sc" -ge 1000 ] || {
    log "channel database validation failed channels=$_lc streams=$_sc"
    rm -rf "$_work"
    return 1
  }

  cp "$_new_streams" "$CATALOG_STREAMS.new" || { rm -rf "$_work"; return 1; }
  cp "$_new_logical" "$CATALOG_LOGICAL.new" || {
    rm -f "$CATALOG_STREAMS.new"; rm -rf "$_work"; return 1;
  }

  mv "$CATALOG_STREAMS.new" "$CATALOG_STREAMS" || return 1
  mv "$CATALOG_LOGICAL.new" "$CATALOG_LOGICAL" || return 1

  {
    printf 'updated_epoch=%s\n' "$(date +%s)"
    printf 'channels=%s\n' "$_lc"
    printf 'streams=%s\n' "$_sc"
    printf 'source=iptv-org-api\n'
  } >"$CATALOG_META"

  rm -rf "$_work"
  log "channel database update complete channels=$_lc streams=$_sc"
  return 0
}

search_logical_index() {
  _idx="$1"; _q="$2"; _out="$3"
  _q=$(ascii_display "$_q" | tr 'ABCDEFGHIJKLMNOPQRSTUVWXYZ' 'abcdefghijklmnopqrstuvwxyz' |
    sed 's/^[[:space:]]*//;s/[[:space:]]*$//')
  _hits="${_out}.hits.$$"

  [ -n "$_q" ] || { : >"$_out"; return 0; }

  # Search only the canonical name rendered by All Channels. Matching the
  # hidden tvg-id produced apparently unrelated results, while matching the
  # raw UTF-8 name made visible ASCII labels such as "Dunya" unsearchable.
  # grep works on the extracted name column only; -n supplies the logical-file
  # row needed to recover the untouched canonical result below. This avoids
  # every BusyBox awk character/range difference seen on the real device.
  cut -f2 "$_idx" | ascii_transliterate |
    tr 'ABCDEFGHIJKLMNOPQRSTUVWXYZ' 'abcdefghijklmnopqrstuvwxyz' |
    grep -n -F -e "$_q" | cut -d: -f1 | sed -n '1,200p' >"$_hits"

  # Use the hit list only for selection and return original catalog rows. This
  # preserves canonical UTF-8 names for favorites and playback resolution.
  awk -F "$TABC" 'BEGIN{OFS="\t"}
    FILENAME==ARGV[1] {hit[$1]=1; next}
    FNR in hit {print $1,$2}
  ' "$_hits" "$_idx" >"$_out"
  rm -f "$_hits"
}

all_channels_from_index() {
  _idx="$1"; _out="$2"
  awk -F "$TABC" 'BEGIN{OFS="\t"} {print $1,$2}' "$_idx" >"$_out"
}

# Add a lightweight favorite marker to a payload<TAB>canonical-name menu.
# Two streaming awk passes replace the old per-channel sed/cut/awk process fanout.
decorate_channel_menu() {
  _dc_source="$1"; _dc_out="$2"
  _dc_favorites="$DATA_DIR/favorites.tsv"
  _dc_lines="$RUN_DIR/favorite-lines.tsv"

  if [ -s "$_dc_favorites" ]; then
    awk -F "$TABC" -v fav="$_dc_favorites" -v streams="$GLOBAL_TSV" '
      FILENAME==fav {
        if($1!="") ids[$1]=1
        else if($3!="") urls[$3]=1
        next
      }
      FILENAME==streams {
        streamurl[FNR]=$1
        if(($1 in urls) && $6!="") ids[$6]=1
        next
      }
      ($3!="" && ($3 in ids)) || (streamurl[$1] in urls) {print $1}
    ' "$_dc_favorites" "$GLOBAL_TSV" "$GLOBAL_INDEX" >"$_dc_lines"
  else
    : >"$_dc_lines"
  fi

  awk -F "$TABC" -v marks="$_dc_lines" 'BEGIN{OFS="\t"}
    FILENAME==marks {fav[$1]=1; next}
    {print $1,(($1 in fav) ? "* " : "  ") $2}
  ' "$_dc_lines" "$_dc_source" >"$_dc_out"
}


# Build an A-Z jump menu from the already-local All Channels list.
# Payload is the zero-based cursor position in the visible list.
# Labels are #, A..Z. No network access and no extra catalog parsing.
build_alpha_jump_menu() {
  _menu="$1"; _out="$2"
  awk -F "$TABC" '
    BEGIN{OFS="\t"}
    {
      c=toupper(substr($2,1,1))
      if(c !~ /^[A-Z]$/) c="#"
      if(!(c in seen)){
        seen[c]=1
        pos[c]=NR-1
      }
    }
    END{
      if("#" in seen) print pos["#"],"#"
      for(i=65;i<=90;i++){
        c=sprintf("%c",i)
        if(c in seen) print pos[c],c
      }
    }' "$_menu" >"$_out"
}


# Favorites ------------------------------------------------------------------
# v2.12 schema 4 uses the same logical record shown by All Channels:
#   1 canonical channel id (blank only for an unmapped community stream)
#   2 canonical channel name
#   3 last-known representative stream URL
#
# No playlist label, raw stream title, or stream row number is stored.
favorite_record_for_line() {
  _fr_line="$1"; _fr_hint_name="${2:-}"
  case "$_fr_line" in
    ''|*[!0-9]*) log "favorite record invalid line=[$_fr_line]"; return 1 ;;
  esac
  [ -s "$GLOBAL_TSV" ] && [ -s "$GLOBAL_INDEX" ] || {
    log "favorite record catalog missing"; return 1;
  }

  # Read the complete logical row once and use a literal TAB as BusyBox awk's
  # separator. If an older catalog's payload no longer points at that row,
  # recover it by the exact canonical name selected in the UI.
  _fr_index_row=$(awk -F "$TABC" -v ln="$_fr_line" 'BEGIN{OFS="\t"} $1==ln {print $1,$2,$3; exit}' "$GLOBAL_INDEX")
  if [ -z "$_fr_index_row" ] && [ -n "$_fr_hint_name" ]; then
    _fr_index_row=$(awk -F "$TABC" -v name="$_fr_hint_name" 'BEGIN{OFS="\t"} $2==name {print $1,$2,$3; exit}' "$GLOBAL_INDEX")
  fi

  _fr_stream_line=${_fr_index_row%%"$TABC"*}
  _fr_index_rest=${_fr_index_row#*"$TABC"}
  _fr_name=${_fr_index_rest%%"$TABC"*}
  _fr_id=${_fr_index_rest#*"$TABC"}

  case "$_fr_stream_line" in
    ''|*[!0-9]*) _fr_url="" ;;
    *) _fr_url=$(awk -F "$TABC" -v ln="$_fr_stream_line" 'NR==ln {print $1; exit}' "$GLOBAL_TSV") ;;
  esac

  # A refreshed/migrated stream file can invalidate an old representative
  # line while retaining the canonical id. Any exact-id stream is a safe
  # representative URL; playback already builds its own ranked candidates.
  if [ -z "$_fr_url" ] && [ -n "$_fr_id" ]; then
    _fr_url=$(awk -F "$TABC" -v id="$_fr_id" '$6==id && $1!="" {print $1; exit}' "$GLOBAL_TSV")
  fi

  if [ -z "$_fr_name" ] || [ -z "$_fr_url" ]; then
    log "favorite record unresolved selected_line=$_fr_line resolved_line=[$_fr_stream_line] hint=[$_fr_hint_name] name=[$_fr_name] id=[$_fr_id] url=[$_fr_url]"
    return 1
  fi
  printf '%s\t%s\t%s' "$_fr_id" "$_fr_name" "$_fr_url"
}

favorite_has_record() {
  _fh_record="$1"
  [ -s "$DATA_DIR/favorites.tsv" ] || return 1
  _fh_id=${_fh_record%%"$TABC"*}
  _fh_rest=${_fh_record#*"$TABC"}
  _fh_name=${_fh_rest%%"$TABC"*}
  _fh_url=${_fh_rest#*"$TABC"}

  if [ -n "$_fh_id" ]; then
    awk -F "$TABC" -v id="$_fh_id" '$1==id {f=1; exit} END{exit !f}' "$DATA_DIR/favorites.tsv"
  else
    awk -F "$TABC" -v u="$_fh_url" '$1=="" && $3==u {f=1; exit} END{exit !f}' "$DATA_DIR/favorites.tsv"
  fi
}

favorite_has_line() {
  _fhl_record=$(favorite_record_for_line "$1" "${2:-}") || return 1
  favorite_has_record "$_fhl_record"
}

favorite_toggle_line() {
  _ft_record=$(favorite_record_for_line "$1" "${2:-}") || { printf 'failed-record'; return 1; }
  _ft_id=${_ft_record%%"$TABC"*}
  _ft_rest=${_ft_record#*"$TABC"}
  _ft_name=${_ft_rest%%"$TABC"*}
  _ft_url=${_ft_rest#*"$TABC"}
  _ft_file="$DATA_DIR/favorites.tsv"
  _ft_tmp="$DATA_DIR/.favorites.tmp.$$"
  favorites_clean_file || { log "favorite clean failed file=$_ft_file"; printf 'failed-storage'; return 1; }
  [ -e "$_ft_file" ] || touch "$_ft_file" 2>/dev/null || {
    log "favorite create failed file=$_ft_file"; printf 'failed-storage'; return 1;
  }

  if favorite_has_record "$_ft_record"; then
    if [ -n "$_ft_id" ]; then
      _ft_filter='!($1==id)'
    else
      _ft_filter='!($1=="" && $3==u)'
    fi
    if ! awk -F "$TABC" -v id="$_ft_id" -v u="$_ft_url" "$_ft_filter" \
      "$_ft_file" >"$_ft_tmp" || ! mv "$_ft_tmp" "$_ft_file"; then
      rm -f "$_ft_tmp" 2>/dev/null
      log "favorite remove write failed file=$_ft_file"
      printf 'failed-storage'
      return 1
    fi
    log "favorite removed id=[$_ft_id] name=[$_ft_name]"
    printf 'removed'
  else
    if ! { cat "$_ft_file"; printf '%s\n' "$_ft_record"; } >"$_ft_tmp" ||
       ! mv "$_ft_tmp" "$_ft_file"; then
      rm -f "$_ft_tmp" 2>/dev/null
      log "favorite add write failed file=$_ft_file"
      printf 'failed-storage'
      return 1
    fi
    log "favorite added id=[$_ft_id] name=[$_ft_name] url=[$_ft_url]"
    printf 'added'
  fi
}

# Validate and de-duplicate schema-4 rows without modifying the original file
# unless the complete replacement was written successfully.
favorites_clean_file() {
  _fcf_file="$DATA_DIR/favorites.tsv"
  [ -e "$_fcf_file" ] || return 0
  _fcf_tmp="$DATA_DIR/.favorites.clean.$$"
  if ! awk -F "$TABC" 'BEGIN{OFS="\t"}
    NF==3 && $2!="" && $3!="" {
      key=($1!="" ? "I" SUBSEP $1 : "U" SUBSEP $3)
      if(!(key in seen)){seen[key]=1; print $1,$2,$3}
    }
  ' "$_fcf_file" >"$_fcf_tmp" || ! mv "$_fcf_tmp" "$_fcf_file"; then
    rm -f "$_fcf_tmp" 2>/dev/null
    return 1
  fi
  return 0
}

# Re-resolve saved favorites against the current catalog. ID is authoritative;
# exact URL is next, and a potentially ambiguous name match is only a last
# resort. Unresolved rows remain removable from the Favorites screen.
favorites_refresh_from_catalog() {
  _frc_streams="$1"; _frc_index="$2"
  _frc_file="$DATA_DIR/favorites.tsv"
  [ -s "$_frc_file" ] || return 0
  [ -s "$_frc_streams" ] && [ -s "$_frc_index" ] || return 1
  favorites_clean_file || return 1
  _frc_tmp="$DATA_DIR/.favorites.refresh.$$"

  if ! awk -F "$TABC" -v streams="$_frc_streams" -v idx="$_frc_index" 'BEGIN{OFS="\t"}
    FILENAME==streams {
      urlByLine[FNR]=$1
      streamId[FNR]=$6
      if($1!="" && !($1 in lineByUrl)) lineByUrl[$1]=FNR
      next
    }
    FILENAME==idx {
      line=$1
      nameByLine[line]=$2
      idByLine[line]=$3
      if($3!="" && !($3 in lineById)) lineById[$3]=line
      lname=tolower($2)
      if(lname!="" && !(lname in lineByName)) lineByName[lname]=line
      next
    }
    NF==3 && $2!="" && $3!="" {
      id=$1; name=$2; url=$3; line=""; raw=""
      if(id!="" && (id in lineById)) line=lineById[id]
      if(line=="" && url!="" && (url in lineByUrl)) {
        raw=lineByUrl[url]
        sid=streamId[raw]
        if(sid!="" && (sid in lineById)) line=lineById[sid]
        else if(raw in nameByLine) line=raw
      }
      lname=tolower(name)
      if(line=="" && lname!="" && (lname in lineByName)) line=lineByName[lname]

      if(line!="") {
        id=idByLine[line]
        name=nameByLine[line]
        url=urlByLine[line]
      } else if(raw!="") {
        id=streamId[raw]
        url=urlByLine[raw]
      }

      key=(id!="" ? "I" SUBSEP id : "U" SUBSEP url)
      if(!(key in seen)){seen[key]=1; print id,name,url}
    }
  ' "$_frc_streams" "$_frc_index" "$_frc_file" >"$_frc_tmp" ||
     ! mv "$_frc_tmp" "$_frc_file"; then
    rm -f "$_frc_tmp" 2>/dev/null
    return 1
  fi
  return 0
}

favorite_remove_menu_line() {
  _frml_line="$1"
  case "$_frml_line" in ''|*[!0-9]*) return 1 ;; esac
  _frml_file="$DATA_DIR/favorites.tsv"
  [ -s "$_frml_file" ] || return 1
  _frml_count=$(wc -l <"$_frml_file" 2>/dev/null | tr -d ' ')
  [ "$_frml_line" -ge 1 ] && [ "$_frml_line" -le "${_frml_count:-0}" ] || return 1
  _frml_tmp="$DATA_DIR/.favorites.remove.$$"
  if ! awk -v line="$_frml_line" 'NR!=line' "$_frml_file" >"$_frml_tmp" ||
     ! mv "$_frml_tmp" "$_frml_file"; then
    rm -f "$_frml_tmp" 2>/dev/null
    return 1
  fi
  return 0
}

# Resolve a saved favorite to the current stream row. A saved URL is a stronger
# identity than a display name, because unrelated channels can share names.
logical_line_for_channel() {
  _llfc_id="$1"; _llfc_name="$2"; _llfc_url="$3"

  if [ -n "$_llfc_id" ]; then
    _llfc_line=$(awk -F "$TABC" -v id="$_llfc_id" '$3==id {print $1; exit}' "$GLOBAL_INDEX")
    [ -n "$_llfc_line" ] && { printf '%s' "$_llfc_line"; return 0; }
  fi
  if [ -n "$_llfc_url" ]; then
    _llfc_line=$(awk -F "$TABC" -v u="$_llfc_url" '$1==u {print NR; exit}' "$GLOBAL_TSV")
    [ -n "$_llfc_line" ] && { printf '%s' "$_llfc_line"; return 0; }
  fi
  if [ -n "$_llfc_name" ]; then
    _llfc_line=$(awk -F "$TABC" -v n="$_llfc_name" 'tolower($2)==tolower(n) {print $1; exit}' "$GLOBAL_INDEX")
    [ -n "$_llfc_line" ] && { printf '%s' "$_llfc_line"; return 0; }
  fi
  return 1
}
