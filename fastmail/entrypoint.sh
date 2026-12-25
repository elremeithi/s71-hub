#!/bin/bash
# Starts the parts of S71-Fastmail and closes them in the right order. Three layers:
#   (none)   root, as Docker starts it: checks the settings, then starts the other two as users
#            without rights: the page with its sign-in ("gate", which also is the browser's way
#            out), and the screen
#   screen   Xpra, as the PUID user and without a network of its own, like all it starts
#   app      the browser with Fastmail in it, started by Xpra, and opened again whenever it ends
set -u
S71=/opt/s71
RUN=/run/s71
SCREEN=$RUN/screen
CONFIG=/config
FILES=/files
FF=/usr/lib/firefox-esr/firefox-esr
GATE_USER=7193 # nobody's on a server: the gate's own, so that the browser's user can't get at it
say() { echo "s71-fastmail: $*"; }
yes() { case ${1,,} in 1 | yes | true | on) return 0 ;; esac; return 1; }

case ${1:-} in
app)
  cd $FILES 2>/dev/null || cd / # where a print saved as a PDF goes unless another folder is picked
  while [ ! -e $SCREEN/stopping ]; do
    began=$SECONDS
    rm -f $CONFIG/profile/lock $CONFIG/profile/.parentlock # left by one that was killed; nothing else uses this profile
    $FF --profile $CONFIG/profile &
    echo $! > $SCREEN/browser.pid
    wait $!
    code=$?
    [ -e $SCREEN/stopping ] && break
    if [ $((SECONDS - began)) -lt 10 ]; then
      say "the browser stopped after $((SECONDS - began)) seconds (code $code); trying again in 10"
      sleep 10
    else
      say "the browser was closed (code $code); opening it again"
      sleep 1
    fi
  done
  exit 0
  ;;

screen)
  export HOME=$CONFIG XDG_RUNTIME_DIR=$SCREEN LANG=${LANG:-C.UTF-8} MOZ_ENABLE_WAYLAND=0 MOZ_CRASHREPORTER_DISABLE=1 GTK_USE_PORTAL=0
  export PATH=/opt/xpra/bin:$PATH PYTHONPATH=/opt/xpra/lib/python3/dist-packages
  umask 002 # what is saved in Files can be used by the others in its group
  mkdir -p $CONFIG/profile/chrome $CONFIG/.config/gtk-3.0 $CONFIG/.cache
  chmod 700 $CONFIG/profile $CONFIG/.config $CONFIG/.cache
  cp /opt/s71/userChrome.css $CONFIG/profile/chrome/userChrome.css
  [ -e $CONFIG/.config/gtk-3.0/bookmarks ] || echo "file://$FILES Files" > $CONFIG/.config/gtk-3.0/bookmarks

  # Xpra passes on links only when it may also take files, so "no files" is a size of nothing.
  largest=0
  yes "${FM_FILE_TRANSFER:-no}" && largest=200M
  XPRA_DOWNLOAD_DIR=$FILES xpra start :71 --daemon=no \
    --bind=$SCREEN/web.sock --socket-dirs=$SCREEN --socket-permissions=660 --html=on --http-scripts=no --mdns=no --ssh=no --ssl=no \
    --xvfb="Xvfb -screen 0 ${FM_MAX_SCREEN:-3840x3840}x24 -dpi 96 +extension GLX +extension RANDR +extension RENDER +extension Composite -extension DOUBLE-BUFFER -nolisten tcp -noreset -auth \$XAUTHORITY" \
    --resize-display=yes --xsettings=yes --session-name=Fastmail \
    --clipboard=yes --clipboard-direction=both --notifications=yes --open-url=yes \
    --file-transfer=yes --open-files=no --file-size-limit=$largest \
    --audio=no --speaker=no --microphone=no --pulseaudio=no --printing=no --webcam=no --system-tray=no --bell=no \
    --start-new-commands=no --sharing=no --exit-with-children=no --systemd-run=no --input-method=none \
    --start-child="$S71/entrypoint.sh app" &
  xpra=$!
  stop() {
    trap '' TERM INT
    say "closing the browser"
    touch $SCREEN/stopping
    browser=$(cat $SCREEN/browser.pid 2>/dev/null)
    if [ -n "$browser" ]; then
      kill -TERM "$browser" 2>/dev/null
      for _ in $(seq 40); do kill -0 "$browser" 2>/dev/null || break; sleep 0.5; done
      kill -0 "$browser" 2>/dev/null && say "the browser didn't close by itself"
    fi
    kill $xpra 2>/dev/null
    wait
    exit 0
  }
  trap stop TERM INT
  wait $xpra
  exit 1
  ;;
esac

# As root.
if [ -n "${FM_PASSWORD_FILE:-}" ]; then
  FM_PASSWORD=$(cat "$FM_PASSWORD_FILE") || exit 1
  export FM_PASSWORD
fi
"$S71/gate" validate || exit 1
PUID=${PUID:-99} PGID=${PGID:-100}
case $PUID$PGID in *[!0-9]*) say "PUID and PGID must be numbers"; exit 1 ;; esac
if [ "$PUID" = 0 ] || [ "$PUID" = $GATE_USER ]; then say "PUID $PUID can't be used: a browser must not run as root, and $GATE_USER is taken here"; exit 1; fi
getent group "$PGID" >/dev/null || groupadd -g "$PGID" s71
if getent passwd "$PUID" >/dev/null; then
  usermod -d $CONFIG -g "$PGID" "$(getent passwd "$PUID" | cut -d: -f1)" 2>/dev/null
else
  useradd -u "$PUID" -g "$PGID" -d $CONFIG -M -s /bin/bash s71
fi
[ -n "${TZ:-}" ] && [ -e "/usr/share/zoneinfo/$TZ" ] && ln -snf "/usr/share/zoneinfo/$TZ" /etc/localtime
rm -rf $RUN
mkdir -p $SCREEN $RUN/net $CONFIG $FILES /tmp/.X11-unix
chmod 1777 /tmp/.X11-unix
rm -f /tmp/.X71-lock /tmp/.X11-unix/X71
chown "$PUID:$PGID" $FILES
if [ "$(stat -c %u:%g $CONFIG)" != "$PUID:$PGID" ]; then
  say "giving $CONFIG to $PUID:$PGID"
  chown -R "$PUID:$PGID" $CONFIG
fi
chmod 711 $CONFIG
# The gate's group, also for Xpra's socket in it. Set as a member of that group: without the right
# "FSETID", which the template doesn't give, root's own chmod would leave that bit out without a word.
chown "$PUID:$GATE_USER" $SCREEN && setpriv --regid $GATE_USER --clear-groups chmod 2750 $SCREEN
chown $GATE_USER $RUN/net
# The key that signs the page's cookie, where the browser can't read it.
[ -L $CONFIG/.s71 ] && rm $CONFIG/.s71
mkdir -p $CONFIG/.s71 && chown -hR $GATE_USER:$GATE_USER $CONFIG/.s71 && chmod 700 $CONFIG/.s71
cd /

as_user=(setpriv --reuid "$PUID" --regid "$PGID" --clear-groups --no-new-privs env -u FM_PASSWORD -u FM_PASSWORD_FILE "$S71/gate" jail -screen)
"${as_user[@]}" "$S71/gate" jail-test || { say "not starting, because the block on the network doesn't work here"; exit 1; }
FM_VERSION=$(HOME=/tmp "${as_user[@]}" $FF --version 2>/dev/null | grep -oE '[0-9]+(\.[0-9]+)+' | head -1)
export FM_VERSION
"${as_user[@]}" "$0" screen &
screen=$!
setpriv --reuid $GATE_USER --regid $GATE_USER --clear-groups --no-new-privs "$S71/gate" &
gate=$!
unset FM_PASSWORD

stop() {
  trap '' TERM INT
  kill -TERM $screen
  wait $screen
  kill $gate 2>/dev/null
  wait
  say "stopped"
  exit 0
}
trap stop TERM INT
wait -n $screen $gate
say "one of the parts stopped by itself; ending, so the container starts afresh"
trap '' TERM INT
kill $screen $gate 2>/dev/null
wait
exit 1
