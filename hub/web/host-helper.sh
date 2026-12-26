#!/bin/bash
#name=RaidPilot helper
#description=Lets RaidPilot reboot or shut down the server, turn file sharing (SMB, NFS) off and on and watch who uses it, wake sleeping computers, and installs s71-unlock. Schedule it Custom: * * * * *
#
# Unraid's API can't do these, so the hub leaves a request in its own appdata folder and this
# script, run by the User Scripts plugin every minute, carries it out. The hub never needs the
# root password. Only these actions exist, and a request older than two minutes is ignored.
#
# While the panic button holds file sharing off, this script keeps it off (Unraid starts SMB
# again with the array, for example) until the server is unlocked in the hub, or with s71-unlock
# in the Unraid terminal when the hub can't (Docker down, for example).

D="__DIR__"

# s71-unlock: undoes the panic lock from the server itself, even with Docker or the array down.
# Installed again every run, since /usr/local/bin is cleared at every boot.
U=${S71_UNLOCK_BIN:-/usr/local/bin/s71-unlock}
cat > "$U.new" <<'S71_UNLOCK_EOF'
__S71_UNLOCK__
S71_UNLOCK_EOF
if cmp -s "$U.new" "$U"; then rm -f "$U.new"; else chmod 755 "$U.new" && mv -f "$U.new" "$U"; fi

end=$((SECONDS + ${S71_HELPER_SECONDS:-57}))
SAMBA=${S71_RC_SAMBA:-/etc/rc.d/rc.samba}
NFSD=${S71_RC_NFSD:-/etc/rc.d/rc.nfsd}
POWER=${S71_POWERDOWN:-powerdown}

smb_on() { pgrep -x smbd >/dev/null; }
nfs_on() { pgrep -x nfsd >/dev/null || pgrep -f rpc.mountd >/dev/null; }
say() { echo "$(date +%s) $*" >> "$D/helper.log"; }
power() {
  say "$1"
  if command -v "$POWER" >/dev/null; then
    if [ "$1" = reboot ]; then "$POWER" -r; else "$POWER"; fi
  elif [ "$1" = reboot ]; then
    /sbin/shutdown -r now
  else
    /sbin/shutdown -h now
  fi
}

# A sleeping computer wakes when its network card hears its own address 16 times. Everyone at home has to
# hear it, and a container can't call that loudly.
wake() {
  local to
  to=$(ip -4 -o addr show 2>/dev/null | awk '$2 !~ /^(lo|docker|br-|veth|virbr|vnet|wg|tun)/ { for (i = 3; i < NF; i++) if ($i == "brd") print $(i + 1) }' | sort -u | tr '\n' ' ')
  # shellcheck disable=SC2016 # PHP's own variables
  php -r '
    $mac = str_replace(":", "", $argv[1]);
    if (!preg_match("/^[0-9a-f]{12}$/", $mac)) exit(1);
    $p = str_repeat("\xff", 6) . str_repeat(hex2bin($mac), 16);
    $ok = false;
    for ($n = 0; $n < 3; $n++) {
      foreach (array_filter(array_merge(["255.255.255.255"], explode(" ", $argv[2]))) as $ip) foreach ([9, 7] as $port) {
        $s = @stream_socket_client("udp://$ip:$port", $e, $m, 1, STREAM_CLIENT_CONNECT, stream_context_create(["socket" => ["so_broadcast" => true]]));
        if ($s) { $ok = @fwrite($s, $p) === strlen($p) || $ok; fclose($s); }
      }
      usleep(100000);
    }
    exit($ok ? 0 : 1);' "$1" "$to"
}

# Who the server has heard at home, for the list of devices.
heard=-60
neigh() {
  [ $((SECONDS - heard)) -ge 30 ] || return
  heard=$SECONDS
  ip -4 neigh show 2>/dev/null | grep lladdr | head -n 2000 > "$D/neigh.tmp" && mv -f "$D/neigh.tmp" "$D/neigh"
}

__S71_SMB__
[ -d "$D" ] || { smb_before; exit 0; }
while [ $SECONDS -lt $end ]; do
  [ -d "$D" ] || exit 0
  if [ -f "$D/smb.locked" ] && smb_on; then
    "$SAMBA" stop >/dev/null 2>&1 && say "smb kept off (locked)"
  fi
  if [ -f "$D/nfs.locked" ] && nfs_on; then
    "$NFSD" stop >/dev/null 2>&1 && say "nfs kept off (locked)"
  fi
  for f in "$D"/req-*.json; do
    [ -e "$f" ] || continue
    a=$(sed -n 's/.*"action":"\([a-z-]*\)".*/\1/p' "$f")
    at=$(sed -n 's/.*"at":\([0-9]*\).*/\1/p' "$f")
    mac=$(sed -n 's/.*"mac":"\([0-9a-f:]\{17\}\)".*/\1/p' "$f")
    rm -f "$f"
    now=$(date +%s)
    if [ -z "$at" ] || [ $((now - at)) -gt 120 ] || [ $((at - now)) -gt 120 ]; then
      say "ignored an old request ($a)"
      continue
    fi
    case "$a" in
      reboot | shutdown) power "$a"; exit 0 ;;
      smb-off) "$SAMBA" stop >/dev/null 2>&1; say "smb off" ;;
      smb-on) "$SAMBA" start >/dev/null 2>&1; say "smb on" ;;
      nfs-off) "$NFSD" stop >/dev/null 2>&1; say "nfs off" ;;
      nfs-on) "$NFSD" start >/dev/null 2>&1; say "nfs on" ;;
      wake) if wake "$mac"; then say "woke $mac"; else say "could not wake $mac"; fi ;;
      *) say "unknown request ($a)" ;;
    esac
  done
  smb_step
  neigh
  s=false; n=false
  smb_on && s=true
  nfs_on && n=true
  printf '{"at":%s,"version":4,"smb":%s,"nfs":%s}\n' "$(date +%s)" "$s" "$n" > "$D/helper.json.tmp" && mv -f "$D/helper.json.tmp" "$D/helper.json"
  sleep 2
done
