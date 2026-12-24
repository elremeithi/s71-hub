# ---------- file shares (SMB): who is connected, and the computers you blocked ----------
# Only when the hub asks for it, in smb-want. Everything here lives in /etc/samba, which Unraid
# keeps in memory: /boot/config/smb-extra.conf (your own lines) is never touched, and a reboot
# starts from Unraid's own settings. One line in Samba's smb.conf reads s71-hub.conf, which reads
# a file named after the computer that is connecting. Only a blocked computer has such a file, so
# a block can't reach anyone else. What Samba says is passed on as it is, never run or taken apart.
SMB_E=${S71_SMB_ETC:-/etc/samba}
SMB_X=${S71_SMB_EXTRA:-/boot/config/smb-extra.conf}
SMB_KEEP=${S71_SMB_KEEP:-/boot/config/plugins/s71-hub/smb-blocked}
SMB_LOG=${S71_SMB_LOG:-/var/log/samba/s71-auth.log}
smb_seen=; smb_next=0; smb_err=

smb_say() { [ ! -d "$D" ] || say "smb: $*"; }

# smb_read FILE: what the hub wants. A half-written file (no "end") counts for nothing.
smb_read() {
  local k v
  smb_watch=; smb_log=; smb_blocks=()
  while read -r k v; do
    case "$k" in
      watch) smb_watch=1 ;;
      log) smb_log=1 ;;
      block) [[ "$v" =~ ^[0-9a-f.:]{3,45}$ ]] && [ ${#smb_blocks[@]} -lt 64 ] && smb_blocks+=("$v") ;;
      end) return 0 ;;
    esac
  done < <(head -c 8192 "$1" 2>/dev/null)
  return 1
}

# smb_own NAME: the value Unraid or your own lines give a Samba setting.
smb_own() {
  cat "$SMB_E/smb.conf" "$SMB_E/smb-names.conf" "$SMB_X" 2>/dev/null | tr -d '\r' |
    sed -n "s/^[[:space:]]*$1[[:space:]]*=[[:space:]]*//Ip" | tail -n 1 | tr -cd 'A-Za-z0-9_:@.,/ -'
}

# this server's own address: blocking it would only cut off its own containers and tunnels
smb_mine() {
  case "$1" in 127.* | ::1 | 0.* | ::) return 0 ;; esac
  ip -o addr 2>/dev/null | grep -qF " $1/"
}

smb_hook_text() {
  local l
  echo "# Written by the S71 Hub helper and kept in memory only. Change it on the hub's Server page."
  if [ -n "$smb_log" ]; then
    l=$(smb_own logging)
    case "$l" in "" | *file*) ;; *) echo "logging = $l file" ;; esac
    l=$(smb_own '\(log\|debug\)[[:space:]]*level')
    echo "log level = ${l:-0} auth_json_audit:3@$SMB_LOG"
  fi
  echo "include = $SMB_E/s71-hub/%m.conf" # known before the password, ":" written as "_"
  echo "include = $SMB_E/s71-hub/%I.conf"
}

# smb_hook: Samba's smb.conf reads s71-hub.conf, after your own lines and before Unraid's shares.
# The changed file is tried with testparm first, and has to give the same shares.
smb_hook() {
  local c="$SMB_E/smb.conf" t="$SMB_E/smb.conf.s71"
  grep -qF "$SMB_E/s71-hub.conf" "$c" 2>/dev/null && return 0
  [ -f "$c" ] || { smb_err="There is no $c on this server"; return 1; }
  awk -v h="$SMB_E/s71-hub.conf" '
    function hook() { print "[global]\n\t# hook for S71 Hub\n\tinclude = " h "\n"; d = 1 }
    !d && (/^[ \t]*# auto-configured shares/ || /^[ \t]*include[ \t]*=.*smb-shares\.conf/) { hook() }
    { print }
    END { if (!d) hook() }' "$c" > "$t"
  if [ -s "$t" ] && testparm -s "$t" >/dev/null 2>&1 &&
    [ "$(testparm -s "$c" 2>/dev/null | grep '^\[')" = "$(testparm -s "$t" 2>/dev/null | grep '^\[')" ]; then
    chmod --reference="$c" "$t" 2>/dev/null
    mv -f "$t" "$c" && return 0
  fi
  rm -f "$t"
  smb_err="Samba didn't accept the hub's line in $c, so it was left as it was"
  return 1
}

# smb_apply: makes Samba match what the hub wants.
smb_apply() {
  local dir="$SMB_E/s71-hub" hook="$SMB_E/s71-hub.conf" a f want=" " new=() text re=
  smb_err=; smb_in=(); smb_no=()
  if [ -z "$smb_watch$smb_log" ] && [ ${#smb_blocks[@]} = 0 ] && [ ! -e "$hook" ]; then return 0; fi
  mkdir -p "$dir" "${SMB_LOG%/*}"
  for a in "${smb_blocks[@]}"; do
    if smb_mine "$a"; then smb_no+=("$a"); continue; fi
    smb_in+=("$a")
    for f in "$a.conf" "${a//:/_}.conf"; do
      want+="$f "
      [ -s "$dir/$f" ] && continue
      # no version of SMB is left for it to speak, so it is refused before the password
      printf '[global]\nhosts allow =\nhosts deny = ALL\nserver min protocol = SMB3_11\nserver max protocol = SMB2_02\n' > "$dir/new" &&
        mv -f "$dir/new" "$dir/$f"
      new=("${new[@]}" "$a")
    done
  done
  for f in "$dir"/*.conf; do
    [ -e "$f" ] || continue
    case "$want" in *" ${f##*/} "*) ;; *) rm -f "$f"; smb_say "${f##*/} is no longer blocked" ;; esac
  done
  text=$(smb_hook_text)
  if [ "$text" != "$(cat "$hook" 2>/dev/null)" ]; then
    printf '%s\n' "$text" > "$hook.new" && mv -f "$hook.new" "$hook"
    re=1
  fi
  grep -qF "$hook" "$SMB_E/smb.conf" 2>/dev/null || re=1
  if ! smb_hook; then smb_in=(); return 1; fi
  if smb_on; then
    [ -n "$re" ] && smbcontrol all reload-config >/dev/null 2>&1
    for a in $(printf '%s\n' "${new[@]}" | sort -u); do
      smbcontrol smbd kill-client-ip "$a" >/dev/null 2>&1
      smb_say "blocked $a"
    done
  fi
  return 0
}

# smb_keep: the blocked addresses, on the flash drive too, so they're refused again after a
# restart as soon as this script runs, even before the array (and the hub's folder) is there.
smb_keep() {
  local t
  if [ ${#smb_blocks[@]} = 0 ]; then rm -f "$SMB_KEEP"; return; fi
  t=$(printf 'block %s\n' "${smb_blocks[@]}"; echo end)
  [ "$t" = "$(cat "$SMB_KEEP" 2>/dev/null)" ] && return
  mkdir -p "${SMB_KEEP%/*}" && printf '%s\n' "$t" > "$SMB_KEEP"
}

# smb_before: the array isn't started yet, so only the blocks can be put back.
smb_before() { smb_read "$SMB_KEEP" && smb_apply; }

smb_list() { local IFS=,; [ $# = 0 ] || printf '"%s"' "$1"; shift; [ $# = 0 ] || printf ',"%s"' "$@"; }

# smb_put NAME: writes a file for the hub, whole or not at all. The hub's container can write to
# this folder too, so a link there is never followed.
smb_put() {
  rm -f "$D/$1.tmp"
  (set -C; cat > "$D/$1.tmp") 2>/dev/null && mv -fT "$D/$1.tmp" "$D/$1"
}

# smb_report: what smbstatus, the neighbour table and the sign-in log say, for the hub to read.
smb_report() {
  local on=false js=false a
  if smb_on; then
    on=true
    { timeout 5 smbstatus -p --json; echo; timeout 5 smbstatus -S --json; } 2>/dev/null | head -c 524288 | smb_put smb-now.json
    [ "$(head -c 1 "$D/smb-now.json" 2>/dev/null)" = "{" ] && js=true
    for a in "${smb_in[@]}"; do # it's still there: the first try came before it had signed in
      grep -qF ":$a:" "$D/smb-now.json" && smbcontrol smbd kill-client-ip "$a" >/dev/null 2>&1
    done
  else
    smb_put smb-now.json < /dev/null
  fi
  ip neigh show 2>/dev/null | head -c 131072 | smb_put smb-neigh
  if [ -n "$smb_log" ] && [ -f "$SMB_LOG" ]; then
    tail -c 131072 "$SMB_LOG" | smb_put smb-auth
    [ "$(wc -c < "$SMB_LOG")" -gt 8388608 ] && : > "$SMB_LOG" # Samba keeps it under 5 MB itself, unless told not to
  else
    rm -f "$D/smb-auth" "$SMB_LOG"
  fi
  printf '{"at":%s,"running":%s,"json":%s,"log":%s,"blocked":[%s],"refused":[%s],"error":"%s"}\n' "$(date +%s)" "$on" "$js" \
    "$([ -n "$smb_log" ] && [ -z "$smb_err" ] && echo true || echo false)" "$(smb_list "${smb_in[@]}")" "$(smb_list "${smb_no[@]}")" "$smb_err" | smb_put smb.json
}

# smb_step: every couple of seconds; at once when the hub wants something else, else every 10 s.
smb_step() {
  local w
  [ -f "$D/smb-want" ] || return
  w=$(head -c 8192 "$D/smb-want")
  [ "$w" = "$smb_seen" ] && [ $SECONDS -lt $smb_next ] && return
  smb_read "$D/smb-want" || return
  smb_seen=$w; smb_next=$((SECONDS + 10))
  smb_apply
  smb_keep
  if [ -n "$smb_watch" ] || [ ${#smb_blocks[@]} != 0 ]; then
    smb_report
  else
    rm -f "$D/smb.json" "$D/smb-now.json" "$D/smb-neigh" "$D/smb-auth" "$SMB_LOG"
  fi
}
