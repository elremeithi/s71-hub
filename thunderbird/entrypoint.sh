#!/bin/bash
# Starts Xpra, Thunderbird and the sign-in gate, and closes them in the right order.
# Called three ways: by Docker as root, then by itself as the PUID user ("run"), and by Xpra
# inside the virtual screen ("app").
set -u
S71=/opt/s71
RUN=/run/s71
CONFIG=/config
FILES=/files
TB=/usr/lib/thunderbird/thunderbird # not the wrapper script, which differs between distributions
say() { echo "s71-thunderbird: $*"; }
yes() { case ${1,,} in 1 | yes | true | on) return 0 ;; esac; return 1; }

case ${1:-} in
app) # Thunderbird, opened again whenever it is closed
  while [ ! -e $RUN/stopping ]; do
    began=$SECONDS
    $TB --profile $CONFIG/profile
    code=$?
    [ -e $RUN/stopping ] && break
    if [ $((SECONDS - began)) -lt 10 ]; then
      say "Thunderbird stopped after $((SECONDS - began)) seconds (code $code); trying again in 10"
      sleep 10
    else
      say "Thunderbird was closed (code $code); opening it again"
      sleep 1
    fi
  done
  exit 0
  ;;

run) # as the PUID user
  export HOME=$CONFIG XDG_RUNTIME_DIR=$RUN LANG=${LANG:-C.UTF-8} MOZ_ENABLE_WAYLAND=0 MOZ_CRASHREPORTER_DISABLE=1
  export PATH=/opt/xpra/bin:$PATH PYTHONPATH=/opt/xpra/lib/python3/dist-packages
  umask 077
  mkdir -p $CONFIG/profile $CONFIG/.config/gtk-3.0
  [ -e $CONFIG/.config/gtk-3.0/bookmarks ] || echo "file://$FILES Files" > $CONFIG/.config/gtk-3.0/bookmarks
  rm -f $CONFIG/profile/lock $CONFIG/profile/.parentlock # left by a container that was killed; nothing else uses this profile
  export TB_VERSION
  TB_VERSION=$($TB --version 2>/dev/null | grep -oE '[0-9]+(\.[0-9]+)+' | head -1)

  transfer=no
  yes "${TB_FILE_TRANSFER:-no}" && transfer=yes
  XPRA_DOWNLOAD_DIR=$FILES env -u TB_PASSWORD -u TB_PASSWORD_FILE xpra start :71 --daemon=no \
    --bind=$RUN/web.sock --socket-dirs=$RUN --html=on --http-scripts=no --mdns=no --ssh=no --ssl=no \
    --xvfb="Xvfb -screen 0 ${TB_MAX_SCREEN:-3840x2160}x24 -dpi 96 +extension GLX +extension RANDR +extension RENDER +extension Composite -extension DOUBLE-BUFFER -nolisten tcp -noreset -auth \$XAUTHORITY" \
    --resize-display=yes --xsettings=yes --session-name=Thunderbird \
    --clipboard=yes --clipboard-direction=both --notifications=yes --open-url=yes \
    --file-transfer=$transfer --open-files=no --file-size-limit=200M \
    --audio=no --speaker=no --microphone=no --pulseaudio=no --printing=no --webcam=no --system-tray=no --bell=no \
    --start-new-commands=no --sharing=no --exit-with-children=no --systemd-run=no --input-method=none \
    --start-child="$S71/entrypoint.sh app" &
  xpra=$!
  $S71/gate &
  gate=$!

  stop() {
    trap '' TERM INT
    say "closing Thunderbird"
    touch $RUN/stopping
    DISPLAY=:71 XAUTHORITY=$CONFIG/.Xauthority timeout 25 $S71/quit-thunderbird 20 || say "Thunderbird didn't close by itself"
    kill $gate 2>/dev/null
    kill $xpra 2>/dev/null
    wait
    say "stopped"
    exit 0
  }
  trap stop TERM INT
  wait -n $xpra $gate
  say "Xpra or the sign-in page stopped by itself; ending, so the container starts afresh"
  stopped=1
  touch $RUN/stopping
  kill $gate $xpra 2>/dev/null
  wait
  exit $stopped
  ;;
esac

# As root: check the settings, then give up root.
if [ -n "${TB_PASSWORD_FILE:-}" ]; then
  TB_PASSWORD=$(cat "$TB_PASSWORD_FILE") || exit 1
  export TB_PASSWORD
fi
$S71/gate validate || exit 1
PUID=${PUID:-99} PGID=${PGID:-100}
case $PUID$PGID in *[!0-9]*) say "PUID and PGID must be numbers"; exit 1 ;; esac
if [ "$PUID" = 0 ]; then say "PUID 0 is root: Thunderbird shows other people's mail and must not run as root"; exit 1; fi
getent group "$PGID" >/dev/null || groupadd -g "$PGID" s71
if getent passwd "$PUID" >/dev/null; then
  usermod -d $CONFIG -g "$PGID" "$(getent passwd "$PUID" | cut -d: -f1)" 2>/dev/null
else
  useradd -u "$PUID" -g "$PGID" -d $CONFIG -M -s /bin/bash s71
fi
[ -n "${TZ:-}" ] && [ -e "/usr/share/zoneinfo/$TZ" ] && ln -snf "/usr/share/zoneinfo/$TZ" /etc/localtime
rm -rf $RUN
mkdir -p $RUN $CONFIG $FILES /tmp/.X11-unix
chmod 1777 /tmp/.X11-unix
rm -f /tmp/.X71-lock /tmp/.X11-unix/X71
chown "$PUID:$PGID" $RUN $FILES
chmod 700 $RUN
if [ "$(stat -c %u:%g $CONFIG)" != "$PUID:$PGID" ]; then
  say "giving $CONFIG to $PUID:$PGID"
  chown -R "$PUID:$PGID" $CONFIG
fi
cd /
exec setpriv --reuid "$PUID" --regid "$PGID" --clear-groups --no-new-privs "$0" run
