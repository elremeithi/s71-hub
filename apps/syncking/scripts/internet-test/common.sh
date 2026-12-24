# Helpers for the internet tests (run.sh and private.sh): run things in a simulated home, talk
# to a Syncking there, and report.
x() { ip netns exec "$@"; }
noproxy() { env -u HTTP_PROXY -u HTTPS_PROXY -u http_proxy -u https_proxy -u ALL_PROXY -u all_proxy "$@"; }
api() { local h=$1 m=$2 p=$3; shift 3; x "$h" curl -s -m 10 --noproxy '*' -H 'X-Syncking: 1' -H 'Content-Type: application/json' -X "$m" "http://127.0.0.1:8888/api/$p" "$@"; }
js() { python3 -c "import sys,json; d=json.load(sys.stdin); print($1)"; }
ok() { echo "  PASS  $*"; }
bad() { echo "  FAIL  $*"; FAILED=1; }
FAILED=0
waitfor() { # seconds description command...
  local t=$1 d=$2; shift 2; local s=$SECONDS
  until "$@" >/dev/null 2>&1; do
    if (( SECONDS - s > t )); then bad "$d (timeout ${t}s)"; return 1; fi
    sleep 1
  done
  ok "$d ($((SECONDS - s))s)"
}
tree_sum() { [ -d "$1" ] || { echo "missing-$RANDOM"; return; }; (cd "$1" && find . -path ./.syncking -prune -o -type f -print0 | sort -z | xargs -0 sha256sum | sha256sum | cut -c1-16); }
same_tree() { [ "$(tree_sum "$1")" = "$(tree_sum "$2")" ]; }
