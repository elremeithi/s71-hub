#!/bin/bash
# Copies what you keep in Nextcloud to ordinary files, so that you can stop using it: calendars,
# contacts, notes, files, and a list of your public links. Run it in the Unraid terminal. The guide
# is README.md, next to this file.
#
# It only copies. It doesn't write, change or delete anything in Nextcloud or its folders, and it
# never replaces or deletes a file in the folder it copies to. These functions keep it that way,
# and nothing else here reaches Docker, Nextcloud or the files:
#   dk         asks Docker which containers there are, and what they are made of
#   nc         runs one of the Nextcloud commands in READS, which all only read
#   web        reads one of the few Nextcloud addresses it knows
#   copy_tree  copies files that aren't there yet
# test/test_move.py fails if anything else is run.
# shellcheck disable=SC2016,SC2015 # the PHP in single quotes has its own $; "a && b || die" is meant
set -uo pipefail
export LC_ALL=C # names are bytes here: Arabic ones, damaged ones, anything

TO=/mnt/user/from-nextcloud
OWNER=99:100 # as the hub's apps: PUID:PGID
CONTAINER='' URL='' NOTES='' COPY=no VIA_WEB=no STEP=''
ONLY=()
LOG='' W='' INSECURE=no

usage() {
	cat <<'E'
Usage: bash move.sh STEP [options]

Steps, in this order. Each can be run again, and stopped with Ctrl+C.
  check      Looks at your Nextcloud and says what to do first. Copies nothing.
  calendars  Saves each calendar and task list as an .ics file.
  contacts   Saves each address book as a .vcf file.
  links      Lists the public links that still work.
  files      Shows what would be copied. Add --copy to copy it.
  notes      Copies the folder of the Notes app.
  compare    Compares both sides by checksum and lists what differs.

Options
  --to FOLDER        Where it all goes (/mnt/user/from-nextcloud)
  --user NAME        Only this Nextcloud user. Can be given more than once.
  --container NAME   Which Nextcloud, if you have more than one
  --url ADDRESS      Nextcloud's address, for contacts and links
  --notes-folder F   The folder of the Notes app, if it isn't found
  --web              calendars: through the web address, not Nextcloud's own command
  --owner UID:GID    Who the copies belong to (99:100, as the hub's PUID and PGID)
E
}

# --- what you see, and the log ---

# A name can hold anything, so control characters stay out of the terminal, the log and the lists.
clean() {
	CLEAN=${1//[[:cntrl:]]/?}
	CLEAN=${CLEAN//$'\xc2'[$'\x80'-$'\x9f']/?}
}

# One line for each argument.
say() {
	local l
	for l; do
		clean "$l"
		printf '%s\n' "$CLEAN"
		[[ -z $LOG ]] || printf '%s\n' "$CLEAN" >>"$LOG"
	done
}

warn() {
	[[ -t 1 ]] && printf '\033[33m'
	say "  ! $1" "${@:2}"
	[[ -t 1 ]] && printf '\033[0m'
	return 0
}

die() {
	{
		[[ -t 2 ]] && printf '\033[31m'
		say "$@"
		[[ -t 2 ]] && printf '\033[0m'
	} >&2
	exit 1
}

# Only a typed yes counts. No answer is a no.
ask() {
	local a='' yes=no
	clean "$1"
	printf '%s (yes/no) ' "$CLEAN"
	IFS= read -r a || echo
	[[ ${a,,} != yes && ${a,,} != y ]] || yes=yes
	[[ -z $LOG ]] || printf '%s %s\n' "$CLEAN" "$yes" >>"$LOG"
	[[ $yes == yes ]]
}

many() { # 1234 file -> 1,234 files
	local n=$1 w=$2
	((n == 1)) || w=${3:-${w}s}
	while [[ $n =~ ^([0-9]+)([0-9]{3}.*)$ ]]; do n=${BASH_REMATCH[1]},${BASH_REMATCH[2]}; done
	printf '%s %s' "$n" "$w"
}

human() {
	awk -v n="$1" 'BEGIN { split("B KB MB GB TB PB", u, " "); i = 1
		while (n >= 1000 && i < 6) { n /= 1000; i++ }
		printf (i == 1 ? "%d %s" : "%.1f %s"), n, u[i] }'
}

# The first line that says what went wrong. Not more: a PHP error goes on with the values the
# program was working with. With a file's name it looks in that one only.
why() {
	cat -- "${1:-$W/err}" "${1:-$W/out}" 2>/dev/null | tr -d '\r' |
		sed -n -e '/^ *$/d; /An unhandled exception has been thrown/d; /is in maintenance mode, no apps/d; /provided by apps are unavailable/d' \
			-e '/^In .* line [0-9]*:$/d; s/^ *//; s/ *$//; s/\(.\{300\}\).*/\1/; p; q'
}

# --- Docker and Nextcloud ---

dk() {
	case "$1:$#" in
	ps:1) docker ps -a --format '{{.Names}}' ;;
	image:2) docker inspect --type container --format '{{.Config.Image}}' -- "$2" ;;
	state:2) docker inspect --type container --format '{{.State.Status}}' -- "$2" ;;
	mounts:2) docker inspect --type container --format '{{range .Mounts}}{{println "in" .Destination}}{{println "at" .Source}}{{end}}' -- "$2" ;;
	*) die "The kit tried to run something it isn't allowed to: docker $1" ;;
	esac </dev/null 2>"$W/err"
}

# Every Nextcloud command this kit can run, word for word. A % is one word of the kit's own, such
# as a user or a calendar, always after -- so that it can't be read as an option.
# calendar:export has to write to PHP's own output: by itself it goes through the console's text
# styling, which drops words like <info> from your events.
READS=(
	'status --output=json'
	'app:list --output=json'
	'user:list --info --limit=100000 --output=json'
	'user:setting -- % notes settings'
	'encryption:status --output=json'
	'config:system:get datadirectory'
	'config:system:get objectstore class'
	'config:system:get objectstore_multibucket class'
	'config:system:get dbtype'
	'config:system:get dbhost'
	'config:system:get overwrite.cli.url'
	'files_external:list --all --output=json'
	'share:list --output=json'
	'dav:list-calendars -- %'
	'dav:list-subscriptions -- %'
	'calendar:export --location=php://stdout -- % %'
)

nc() {
	local shape words i ok=no
	for shape in "${READS[@]}"; do
		read -ra words <<<"$shape"
		((${#words[@]} == $#)) || continue
		ok=yes
		for ((i = 0; i < $#; i++)); do
			[[ ${words[i]} == % || ${words[i]} == "${*:i+1:1}" ]] || ok=no
		done
		[[ $ok == no ]] || break
	done
	[[ $ok == yes ]] || die "The kit tried to run something it isn't allowed to: occ $1"
	case $KIND in
	# LinuxServer's own occ hands its arguments to a shell once more, so a calendar's name could
	# run as a command. This is the line it runs, without that shell.
	linuxserver) docker exec -u abc "$CONTAINER" php /app/www/public/occ "$@" ;;
	official | aio) docker exec -u www-data "$CONTAINER" php /var/www/html/occ "$@" ;;
	esac </dev/null 2>"$W/err"
}

# One of Nextcloud's settings. PHP can print warnings above the answer, and with none there's just those.
setting() {
	VALUE=''
	nc config:system:get "$@" >"$W/out" || return
	VALUE=$(tail -n 1 "$W/out")
}

occ_by_hand() {
	case $KIND in
	linuxserver) printf 'docker exec %s occ' "$CONTAINER" ;;
	*) printf 'docker exec -u www-data %s php occ' "$CONTAINER" ;;
	esac
}

# Picks fields out of Nextcloud's answers, each ended by a zero byte, as names can hold the rest.
pick() {
	php -d display_errors=stderr -d memory_limit=1G -r '
		function out(...$f) { foreach ($f as $x) echo str_replace("\0", " ", (string)$x), "\0"; }
		$in = stream_get_contents(STDIN);'"$1" -- "${@:2}"
}
JSON='for ($j = null, $at = 0; !is_array($j) && preg_match("/^[\[{]/m", $in, $m, PREG_OFFSET_CAPTURE, $at); $at = $m[0][1] + 1)
		$j = json_decode(rtrim(substr($in, $m[0][1])), true);
	if (!is_array($j)) exit(3);'

kind_of() {
	local i=${1,,}
	i=${i%%@*}
	[[ ${i##*/} != *:* ]] || i=${i%:*}
	i=${i#docker.io/}
	case $i in
	linuxserver/nextcloud | lscr.io/linuxserver/nextcloud | ghcr.io/linuxserver/nextcloud) KIND=linuxserver ;;
	nextcloud | library/nextcloud) KIND=official ;;
	nextcloud/aio-nextcloud | ghcr.io/nextcloud/aio-nextcloud | ghcr.io/nextcloud-releases/aio-nextcloud) KIND=aio ;;
	*nextcloud*) KIND=other ;;
	*) KIND='' ;;
	esac
}

find_nextcloud() {
	local n image known=() other=() names
	dk ps >"$W/out" || die "Docker doesn't answer: $(why)" "Start it under Settings → Docker."
	mapfile -t names <"$W/out"
	for n in ${names[@]+"${names[@]}"}; do
		n=${n%%,*}
		image=$(dk image "$n") || continue
		kind_of "$image"
		case $KIND in
		'') [[ $n != "$CONTAINER" ]] || other+=("$n ($image)") ;;
		other) other+=("$n ($image)") ;;
		*) known+=("$n") ;;
		esac
	done
	local list
	if [[ -z $CONTAINER ]]; then
		printf -v list '%s, ' ${known[@]+"${known[@]}"}
		((${#known[@]} < 2)) || die "There is more than one Nextcloud: ${list%, }." \
			"Say which one you mean, for example: bash move.sh $STEP --container ${known[0]}"
		((${#known[@]} == 0)) || CONTAINER=${known[0]}
	fi
	for n in ${known[@]+"${known[@]}"}; do
		if [[ $n == "$CONTAINER" ]]; then
			IMAGE=$(dk image "$n")
			kind_of "$IMAGE"
			return
		fi
	done
	for n in ${other[@]+"${other[@]}"}; do
		[[ -n $CONTAINER && $n != "$CONTAINER ("* ]] || say "Found: $n"
	done
	[[ -z $CONTAINER ]] || die "\"$CONTAINER\" isn't a Nextcloud this kit knows, so it was left alone." \
		"It knows linuxserver/nextcloud, the official nextcloud image, and nextcloud-aio-nextcloud from All-in-One."
	die "No Nextcloud container was found that this kit knows." \
		"It knows linuxserver/nextcloud, the official nextcloud image, and nextcloud-aio-nextcloud from All-in-One."
}

# A path in the container as it is on the server.
on_server() {
	local i best=-1 d
	HERE=''
	for ((i = 0; i < ${#MOUNTS[@]}; i += 2)); do
		d=${MOUNTS[i]%/}
		if [[ $1/ == "$d/"* ]] && ((${#d} > best)); then
			best=${#d}
			HERE=${MOUNTS[i + 1]%/}${1:${#d}}
		fi
	done
	[[ -n $HERE ]]
}

look_at_nextcloud() {
	find_nextcloud
	local s
	s=$(dk state "$CONTAINER") || die "Docker doesn't answer: $(why)"
	[[ $s == running ]] || die "The container \"$CONTAINER\" isn't running (it is \"$s\"). Start it in the Docker tab, then run this again."
	dk mounts "$CONTAINER" >"$W/out" || die "Docker doesn't answer: $(why)"
	local l to=''
	while IFS= read -r l; do # pairs: the path in the container, and on the server (none for one in memory)
		[[ $l != 'in '* ]] || to=${l#in }
		[[ $l != 'at /'* ]] || MOUNTS+=("$to" "${l#at }")
	done <"$W/out"

	nc status --output=json >"$W/out" || die "Nextcloud's own command doesn't work: $(why)"
	local f
	pick "$JSON"'out($j["installed"] ? "yes" : "no", $j["versionstring"], empty($j["maintenance"]) ? "no" : "yes", empty($j["needsDbUpgrade"]) ? "no" : "yes");' \
		<"$W/out" >"$W/list" || die "Nextcloud's answer to \"occ status\" couldn't be read: $(why)"
	mapfile -d '' -t f <"$W/list"
	[[ ${f[0]} == yes ]] || die "This Nextcloud was never set up, so there's nothing to copy."
	VERSION=${f[1]} MAJOR=${f[1]%%.*} MAINTENANCE=${f[2]}
	[[ ${f[3]} == no ]] || die "Nextcloud is waiting for an update. Open it in your browser, let it finish, then run this again."
	[[ $MAJOR =~ ^[0-9]+$ ]] || die "Nextcloud's version couldn't be read: $VERSION"

	setting datadirectory
	[[ $VALUE == /* ]] || die "Nextcloud didn't say where its data folder is: $(why)"
	DATA_IN=${VALUE%/}
	if on_server "$DATA_IN"; then DATA=$HERE; else DATA=''; fi

	nc user:list --info --limit=100000 --output=json >"$W/out" || die "Nextcloud didn't list its users: $(why)"
	pick "$JSON"'foreach ($j as $id => $u) out($u["user_id"] ?? $id, $u["display_name"] ?? "", $u["user_directory"] ?? "", $u["last_seen"] ?? "");' \
		<"$W/out" >"$W/list" || die "Nextcloud's list of users couldn't be read: $(why)"
	mapfile -d '' -t f <"$W/list"
	local i u found
	USERS=() NAMES=() HOMES=() SEEN=()
	for ((i = 0; i < ${#f[@]}; i += 4)); do
		if ((${#ONLY[@]})); then
			found=no
			for u in "${ONLY[@]}"; do [[ $u != "${f[i]}" ]] || found=yes; done
			[[ $found == yes ]] || continue
		fi
		# These become folder names and parts of addresses. Nextcloud doesn't allow others either.
		[[ ${f[i]} =~ ^[a-zA-Z0-9\ _.@+\'-]+$ && ${f[i]} != . && ${f[i]} != .. ]] || {
			warn "The user \"${f[i]}\" has a name this kit can't handle, and is left out."
			continue
		}
		USERS+=("${f[i]}") NAMES+=("${f[i + 1]}") SEEN+=("${f[i + 3]}")
		if [[ ${f[i + 2]} == /* ]] && on_server "${f[i + 2]%/}"; then HOMES+=("$HERE"); else HOMES+=(''); fi
	done
	for u in ${ONLY[@]+"${ONLY[@]}"}; do
		found=no
		for i in ${USERS[@]+"${USERS[@]}"}; do [[ $u != "$i" ]] || found=yes; done
		[[ $found == yes ]] || die "Nextcloud has no user \"$u\"."
	done
	((${#USERS[@]})) || die "Nextcloud lists no users."
}

needs_apps() {
	[[ $MAINTENANCE == no ]] || die "Nextcloud is in maintenance mode, and this step needs it running. Turn that off, then run this again:" \
		"  $(occ_by_hand) maintenance:mode --off"
}

# --- the two folders ---

# Unraid shows one file at several paths: /mnt/user/x is also /mnt/cache/x or /mnt/disk1/x.
plain() {
	local p
	p=$(readlink -m -- "$1")
	if [[ $p =~ ^/mnt/([^/]+)(/.*)?$ ]]; then
		case ${BASH_REMATCH[1]} in
		disks | remotes | addons | rootshare) ;;
		*) p=/mnt/any${BASH_REMATCH[2]:-} ;;
		esac
	fi
	PLAIN=$p/
}

check_target() {
	[[ $TO == /* && $TO != *$'\n'* ]] || die "--to needs a whole path, such as /mnt/user/from-nextcloud."
	TO=$(readlink -m -- "$TO")
	local at=$TO type i d to mine
	while [[ ! -d $at ]]; do at=$(dirname -- "$at"); done
	type=$(df --output=fstype -- "$at" | tail -n 1)
	case ${type// /} in
	rootfs | tmpfs | ramfs | overlay | devtmpfs) die "$TO is in the server's memory and would be gone after a restart. Pick a folder on a share, under /mnt/user." ;;
	vfat | msdos) die "$TO is on the USB stick Unraid starts from. Pick a folder on a share, under /mnt/user." ;;
	esac
	plain "$TO"
	to=$PLAIN
	for d in "$DATA" ${HOMES[@]+"${HOMES[@]}"}; do
		[[ -n $d ]] || continue
		plain "$d"
		[[ $to != "$PLAIN"* && $PLAIN != "$to"* ]] || die "$TO and Nextcloud's data folder ($d) are inside each other. Pick another folder with --to."
	done
	for ((i = 0; i < ${#MOUNTS[@]}; i += 2)); do
		d=${MOUNTS[i]%/}
		case $KIND:$d/ in
		linuxserver:/config/* | linuxserver:/app/* | official:/var/www/html/* | aio:/var/www/html/*) mine=yes ;;
		*) mine=no ;;
		esac
		plain "${MOUNTS[i + 1]}"
		[[ $mine == no || $to != "$PLAIN"* ]] || die "$TO is inside one of Nextcloud's own folders (${MOUNTS[i + 1]}). Pick another folder with --to."
	done
	FREE=$(df --output=avail -B1 -- "$at" | tail -n 1)
	FREE=${FREE// /}
}

open_target() {
	[[ -d $TO ]] || die "There's no folder $TO yet. Add a share with that name in Unraid (Shares → Add Share), or pick a folder with --to."
	[[ ! -L $TO/log.txt ]] || die "$TO/log.txt is a link to another place. Remove it first."
	exec 9>>"$TO/log.txt" || die "Can't write in $TO."
	flock -n 9 || die "The kit is already running for this folder. Wait for it, or stop it with Ctrl+C there."
	chown -- "$OWNER" "$TO/log.txt" && chmod 660 -- "$TO/log.txt" || die "Can't change the owner of files in $TO."
	LOG=$TO/log.txt
	printf '\n== %s  %s\n' "$STAMP" "$STEP" >>"$LOG"
}

# Makes folders below TO, each with its owner. Their names are the kit's own or a user's.
make_dir() {
	local d=$TO p parts
	IFS=/ read -ra parts <<<"$1"
	for p in "${parts[@]}"; do
		d+=/$p
		[[ ! -L $d ]] || die "$d is a link to another place. Remove it first."
		[[ -d $d ]] || { mkdir -- "$d" && chown -- "$OWNER" "$d" && chmod "$2" -- "$d"; } || die "Can't make the folder $d."
	done
	DIR=$d
}

# Puts a finished file in a folder. NEW says how that went: yes, no (the same file is there already),
# or changed (there's another one by that name, which stays; this one gets the date in its name).
place() {
	local from=$1 dir=$2 base=$3 ext=$4 f tmp
	NEW=no
	for f in "$dir/$base.$ext" "$dir/$base ("*").$ext"; do
		[[ -f $f ]] && cmp -s -- "$from" "$f" && PLACED=$f && return
	done
	NEW=yes PLACED=$dir/$base.$ext
	[[ ! -e $PLACED && ! -L $PLACED ]] || NEW=changed PLACED="$dir/$base ($STAMP).$ext"
	tmp=$(mktemp "$dir/.move.XXXXXX") || die "Can't write in $dir."
	if cp -- "$from" "$tmp" 2>"$W/err" && chown -- "$OWNER" "$tmp" && chmod 660 -- "$tmp" && mv -nT -- "$tmp" "$PLACED" && [[ ! -e $tmp ]]; then return; fi
	rm -f -- "$tmp" # the kit's own unfinished file
	die "Couldn't save $PLACED: $(why)"
}

# --- calendars and contacts ---

# Counts as the hub does when it brings the file in: an event and its changed dates are one.
count_ics() {
	awk '
	function entry(l,   u, k) {
		u = toupper(l)
		if (u ~ /^BEGIN:/) { if (++depth == 2) { kind = substr(u, 7); uid = "" } }
		else if (u ~ /^UID[;:]/ && depth == 2) { uid = l; sub(/^[^:]*: */, "", uid) }
		else if (u ~ /^END:/) {
			if (depth == 2 && kind ~ /^V(EVENT|TODO|JOURNAL)$/) {
				k = uid == "" ? "none " ++none : "uid " uid
				if (!(k in seen)) { seen[k] = 1; n[kind]++ }
			}
			depth--
		}
	}
	{ sub(/\r$/, "") }
	/^[ \t]/ { if (keep) line = line substr($0, 2); next }
	{ if (keep) entry(line); line = $0; keep = toupper($0) ~ /^(BEGIN:|END:|UID[;:])/ }
	END { if (keep) entry(line); print n["VEVENT"] + 0, n["VTODO"] + 0, n["VJOURNAL"] + 0, depth + 0 }' "$1"
}

count_vcf() {
	awk '
	function group(l,   n, a, i) {
		sub(/^[^:]*:/, "", l); gsub(/\\,/, "\001", l)
		n = split(l, a, ",")
		for (i = 1; i <= n; i++) if (a[i] != "" && !(a[i] in seen)) { seen[a[i]] = 1; groups++ }
	}
	{ sub(/\r$/, "") }
	/^[ \t]/ { if (keep) line = line substr($0, 2); next }
	{ if (keep) group(line); line = $0; keep = 0 }
	{ u = toupper(substr($0, 1, 80)); sub(/^[^.:;]*\./, "", u) }
	u ~ /^BEGIN:VCARD/ { cards++; open++; photo = 0 }
	u ~ /^END:VCARD/ { open-- }
	u ~ /^PHOTO[;:]/ && !photo { photo = 1; photos++ }
	u ~ /^CATEGORIES[;:]/ { keep = 1 }
	END { if (keep) group(line); print cards + 0, photos + 0, groups + 0, open + 0 }' "$1"
}

# A calendar's name as a file name every system takes.
file_name() {
	BASE=$1
	BASE=${BASE//[\/\\:*?\"<>|[:cntrl:]]/-}
	while [[ $BASE == [\ .]* ]]; do BASE=${BASE:1}; done
	while [[ $BASE == *[\ .] ]]; do BASE=${BASE%?}; done
	[[ -n $BASE && ${#BASE} -le 150 && ! ${BASE//-/} == '' ]]
}

# Saves one export: from $W/body to its folder, with a line that says what's in it.
save_export() {
	local kind=$1 dir=$2 name=$3 uri=$4 n line
	if ! file_name "$name" && ! file_name "$uri"; then BASE=$kind; fi
	line=${BASE,,} # two calendars can have the same name
	n=$((${TAKEN[$line]:-0} + 1))
	TAKEN[$line]=$n
	((n == 1)) || BASE+=" $n"
	if [[ $kind == calendar ]]; then
		read -ra n < <(count_ics "$W/body")
		line="$(many "${n[0]}" event), $(many "${n[1]}" task)"
		((n[2] == 0)) || line+=", $(many "${n[2]}" 'journal entry' 'journal entries')"
		EVENTS=$((EVENTS + n[0])) TASKS=$((TASKS + n[1]))
	else
		read -ra n < <(count_vcf "$W/body")
		line="$(many "${n[0]}" contact), ${n[1]} with a photo, $(many "${n[2]}" group)"
		CARDS=$((CARDS + n[0]))
	fi
	if [[ $kind == calendar && $((n[0] + n[1] + n[2])) == 0 || $kind == contacts && ${n[0]} == 0 ]]; then
		say "  $name: empty, so there's nothing to save."
		return
	fi
	if [[ $kind == calendar ]]; then place "$W/body" "$dir" "$BASE" ics; else place "$W/body" "$dir" "$BASE" vcf; fi
	SAVED=$((SAVED + 1))
	case $NEW in
	no) line+=' (saved before, nothing changed)' ;;
	changed) line+=' (changed since you saved it before: use this file, not the older one)' ;;
	esac
	say "  $name: $line" "      ${PLACED#"$TO/"}"
	(($(stat -c %s -- "$PLACED") <= 104857600)) || warn "This file is over 100 MB, more than the hub takes in one go."
}

calendars_by_command() {
	local i u uri name f n uris names shared rest
	for i in "${!USERS[@]}"; do
		u=${USERS[i]} uris=() names=() shared=0
		nc dav:list-calendars -- "$u" >"$W/out" || die "Nextcloud didn't list the calendars of $u: $(why)"
		# | personal | Personal | principals/users/alice | Alice | ✓ |
		while IFS= read -r f; do
			[[ $f == '| '*' | '* && $f != '| URI '* && $f != '| uri '* ]] || continue
			f=${f#| }
			uri=${f%% | *}
			while [[ $uri == *' ' ]]; do uri=${uri% }; done
			[[ -n $uri ]] || continue
			rest=${f#* | }
			if [[ $rest != *"| principals/users/$u "* && $rest != *"| $u "*"| "* ]]; then
				shared=$((shared + 1))
				continue
			fi
			name=${rest%%"| principals/users/$u "*}
			while [[ $name == *' ' ]]; do name=${name% }; done
			uris+=("$uri") names+=("${name:-$uri}")
		done <"$W/out"
		say '' "$u: $(many ${#uris[@]} calendar)"
		((${#uris[@]} == 0)) || printf -v f '%s, ' "${names[@]}"
		((${#uris[@]} == 0)) || say "  ${f%, }"
		((shared == 0)) || say "  Left out: $(many $shared calendar) that others share with $u. Save those as their owner."
		((${#uris[@]})) || continue
		ask "Save them in $TO/calendars/$u?" || continue
		make_dir "calendars/$u" 770
		declare -A TAKEN=()
		for n in "${!uris[@]}"; do
			if ! nc calendar:export --location=php://stdout -- "$u" "${uris[n]}" >"$W/out" || ! tail -n 2 "$W/out" | grep -q '^END:VCALENDAR'; then
				warn "${names[n]}: Nextcloud couldn't export it: $(why "$W/err")" \
					"    Try: bash move.sh calendars --user $(printf %q "$u") --web"
				FAILED=$((FAILED + 1))
				continue
			fi
			# Nextcloud leaves the calendar's name out here. The hub reads it from this line.
			name=${names[n]//\\/\\\\} name=${name//;/\\;} name=${name//,/\\,}
			sed -n '/^BEGIN:VCALENDAR/,$p' "$W/out" | NAME=$name awk '{ print } NR == 1 { printf "X-WR-CALNAME:%s\r\n", ENVIRON["NAME"] }' >"$W/body" || die "The server's memory for temporary files is full."
			save_export calendar "$DIR" "${names[n]}" "${uris[n]}"
		done
		nc dav:list-subscriptions -- "$u" >"$W/out" || continue
		grep '^| ' "$W/out" | sed -e 1d -e 's/^| [^|]*| //' -e 's/ *|$//' -e 's/  *| .* | */  /' >"$W/body"
		save_subscriptions "$DIR"
	done
}

# Calendars followed by address. Such an address can be private, so it goes in the file only.
save_subscriptions() {
	local n
	n=$(wc -l <"$W/body")
	((n)) || return 0
	place "$W/body" "$1" 'followed calendars' txt
	say "  $(many "$n" calendar) you follow by address. Add them again on your phone; the addresses are in" "      ${PLACED#"$TO/"}"
}

# --- through Nextcloud's address, with an app password ---

ASK='<d:propfind xmlns:d="DAV:" xmlns:cs="http://calendarserver.org/ns/" xmlns:oc="http://owncloud.org/ns"><d:prop><d:resourcetype/><d:displayname/><cs:source/><oc:owner-principal/></d:prop></d:propfind>'

# Reads one address: the answer is in $W/body, its status in CODE. The password goes to curl through
# a pipe, so that it isn't in the list of running programs.
web() {
	local -a args=(-q -sS -g --noproxy '*' --connect-timeout 10 -o "$W/body" -w '%{http_code} %{redirect_url}' -X "$1")
	local auth=yes out
	case "$1 $2" in
	'GET /status.php') auth=no ;;
	'PROPFIND /remote.php/dav/calendars/'*/ | 'PROPFIND /remote.php/dav/addressbooks/users/'*/)
		args+=(-H 'Depth: 1' -H 'Content-Type: application/xml; charset=utf-8' --data-binary "$ASK")
		;;
	'GET /remote.php/dav/calendars/'*'/?export' | 'GET /remote.php/dav/addressbooks/users/'*'/?export') ;;
	'GET /ocs/v2.php/apps/files_sharing/api/v1/shares?format=json') args+=(-H 'OCS-APIRequest: true') ;;
	*) die "The kit tried to open something it isn't allowed to: $1 $2" ;;
	esac
	[[ $INSECURE == no ]] || args+=(-k)
	: >"$W/body"
	if [[ $auth == no ]]; then
		out=$(curl "${args[@]}" "$URL$2" 2>"$W/err")
	else
		local c=$LOGIN:$PASS
		c=${c//\\/\\\\} c=${c//\"/\\\"}
		out=$(printf 'user = "%s"\n' "$c" | curl "${args[@]}" -K - "$URL$2" 2>"$W/err")
	fi
	RC=$?
	CODE=${out%% *} REDIRECT=${out#* }
	((RC == 0)) || CODE=000
}

at_home() {
	local h=${URL#*://}
	h=${h%%/*} h=${h%:*} h=${h,,}
	[[ $h =~ ^(10\.|127\.|192\.168\.|172\.(1[6-9]|2[0-9]|3[01])\.)[0-9.]+$ || $h == localhost || $h != *.* || $h == *.local || $h == *.lan || $h == *.home.arpa || $h == *.internal ]]
}

# Nextcloud's address. It's tried without a password first, and has to be this same Nextcloud.
find_address() {
	[[ $ADDRESS_OK == no ]] || return 0
	local suggest=''
	if [[ -z $URL ]]; then
		setting overwrite.cli.url
		suggest=$VALUE
		[[ $suggest =~ ^https?://[^/[:space:]]+ && $suggest != *://localhost* ]] || suggest=''
		say '' 'Which address do you open Nextcloud with at home? For example https://192.168.1.10:444'
		printf 'Address%s: ' "${suggest:+ [$suggest]}"
		IFS= read -r URL || echo
		URL=${URL:-$suggest}
	fi
	URL=${URL%/} URL=${URL%/index.php}
	[[ $URL =~ ^https?://[][A-Za-z0-9.:_-]+(/[A-Za-z0-9._~/-]*)?$ ]] || die "That isn't an address this kit can use. It should look like https://192.168.1.10:444"
	[[ $URL == https://* ]] || at_home || die "$URL isn't encrypted and isn't an address in your home, so the password could be read on the way. Use the https address."
	web GET /status.php
	if ((RC == 60 || RC == 51)) && at_home; then
		say "$URL has a certificate this server doesn't know. That's normal for an address at home."
		ask 'Go on without checking it?' || die 'Stopped.'
		INSECURE=yes
		web GET /status.php
	fi
	((RC == 0)) || die "$URL doesn't answer: $(why)"
	case $CODE in
	200 | 503) ;;
	3*) die "$URL sends you on to ${REDIRECT%%\?*}. Use the address you end up at, or one that goes straight to Nextcloud." ;;
	*) die "$URL answers with an error ($CODE). Is it Nextcloud's own address?" ;;
	esac
	local f
	pick "$JSON"'out($j["versionstring"] ?? "");' <"$W/body" >"$W/list" || die "$URL isn't Nextcloud's own address: something else answers there, perhaps a sign-in page."
	mapfile -d '' -t f <"$W/list"
	[[ ${f[0]} == "$VERSION" ]] || die "$URL is another Nextcloud (version ${f[0]:-unknown}, and \"$CONTAINER\" has $VERSION)."
	ADDRESS_OK=yes
	say "Using $URL"
}

# Asks for an app password, tries it, and keeps it in memory only. Enter skips this user.
sign_in() {
	local u=$1 tries=0 enc
	find_address
	url_part "$u"
	enc=$PART
	while ((tries++ < 3)); do
		say '' "$u: an app password is needed. Make one in Nextcloud, signed in as $u:" \
			'  Personal settings → Security → Devices & sessions → Create new app password'
		printf 'Name shown with it [%s]: ' "$u"
		IFS= read -r LOGIN || echo
		LOGIN=${LOGIN:-$u}
		printf 'App password (it stays hidden; Enter skips %s): ' "$u"
		IFS= read -rs PASS || true
		echo
		[[ -n $PASS ]] || return 1
		web PROPFIND "/remote.php/dav/addressbooks/users/$enc/"
		case $CODE in
		207) return 0 ;;
		401) warn "Nextcloud didn't accept that name and password." ;;
		429) die 'Nextcloud refuses more tries for now, after too many wrong passwords. Wait half an hour.' ;;
		503) die 'Nextcloud is in maintenance mode or busy. Turn maintenance mode off, then run this again.' ;;
		000) die "$URL doesn't answer: $(why)" ;;
		*) die "Nextcloud answered with an error ($CODE)." ;;
		esac
	done
	die 'Three times wrong. Make a new app password, then run this again.'
}

url_part() {
	local i c
	PART=''
	for ((i = 0; i < ${#1}; i++)); do
		c=${1:i:1}
		[[ $c == [A-Za-z0-9._~-] ]] || printf -v c '%%%02X' "'$c"
		[[ $c != %FFFFFF* ]] || c=%${c: -2}
		PART+=$c
	done
}

# What a user has: address, name, kind (calendar, contacts, followed), whose it is, followed address.
list_dav() {
	pick '
	$d = new DOMDocument; if ($in === "" || !@$d->loadXML($in, LIBXML_NONET)) exit(3);
	$x = new DOMXPath($d); $x->registerNamespace("d", "DAV:");
	foreach ($x->query("/d:multistatus/d:response") as $r) {
		$type = [];
		foreach ($x->query(".//d:resourcetype/*", $r) as $t) $type[$t->localName] = 1;
		$kind = isset($type["subscribed"]) ? "followed" : (isset($type["calendar"]) ? "calendar" : (isset($type["addressbook"]) ? "contacts" : ""));
		if ($kind === "") continue;
		$uri = rawurldecode(basename(rtrim($x->evaluate("string(d:href)", $r), "/")));
		$get = fn($n) => trim($x->evaluate("string(.//*[local-name()=\"$n\"])", $r));
		$name = $get("displayname");
		out($uri, $name !== "" ? $name : $uri, $kind, basename($get("owner-principal")), $get("source"));
	}' <"$W/body" >"$W/list" || die "Nextcloud's list couldn't be read."
}

export_by_web() { # calendar or contacts
	local kind=$1 i u f n enc uris names shared where folder line
	case $kind in
	calendar) where=calendars folder=calendars ;;
	contacts) where=addressbooks/users folder=contacts ;;
	esac
	for i in "${!USERS[@]}"; do
		u=${USERS[i]} uris=() names=() shared=0
		sign_in "$u" || { say "  $u is skipped." && continue; }
		url_part "$u"
		enc=$PART
		web PROPFIND "/remote.php/dav/$where/$enc/"
		[[ $CODE == 207 ]] || die "Nextcloud didn't list them: error $CODE $(why)"
		list_dav
		mapfile -d '' -t f <"$W/list"
		: >"$W/followed"
		for ((n = 0; n < ${#f[@]}; n += 5)); do
			if [[ ${f[n + 2]} == followed ]]; then
				printf '%s  %s\n' "${f[n + 1]//[[:cntrl:]]/ }" "${f[n + 4]//[[:cntrl:]]/}" >>"$W/followed"
				continue
			fi
			[[ ${f[n + 2]} == "$kind" ]] || continue
			# Nextcloud makes these itself: birthdays, everyone on the server, recently contacted.
			[[ ${f[n]} != contact_birthdays && ${f[n]} != z-server-generated--* && ${f[n]} != z-app-generated--* ]] || continue
			if [[ -n ${f[n + 3]} && ${f[n + 3]} != "$u" ]]; then
				shared=$((shared + 1))
				continue
			fi
			uris+=("${f[n]}") names+=("${f[n + 1]}")
		done
		line=''
		((${#uris[@]} == 0)) || printf -v line '%s, ' "${names[@]}"
		if [[ $kind == calendar ]]; then say '' "$u: $(many ${#uris[@]} calendar)"; else say '' "$u: $(many ${#uris[@]} 'address book')"; fi
		[[ -z $line ]] || say "  ${line%, }"
		((shared == 0)) || say "  Left out: $shared that others share with $u. Save those as their owner."
		((${#uris[@]})) || continue
		ask "Save them in $TO/$folder/$u?" || continue
		make_dir "$folder/$u" 770
		declare -A TAKEN=()
		for n in "${!uris[@]}"; do
			url_part "${uris[n]}"
			web GET "/remote.php/dav/$where/$enc/$PART/?export"
			line=$(tail -n 1 "$W/body" | tr -d '\r')
			if [[ $CODE != 200 ]] || { [[ $kind == calendar || -s $W/body ]] && [[ $line != END:VC* ]]; }; then
				warn "${names[n]}: Nextcloud couldn't export it (error $CODE). $(why "$W/err")"
				FAILED=$((FAILED + 1))
				continue
			fi
			save_export "$kind" "$DIR" "${names[n]}" "${uris[n]}"
		done
		if [[ -s $W/followed ]]; then
			cp -- "$W/followed" "$W/body"
			save_subscriptions "$DIR"
		fi
		PASS=''
	done
}

step_calendars() {
	needs_apps
	EVENTS=0 TASKS=0 SAVED=0 FAILED=0
	if ((MAJOR >= 32)) && [[ $VIA_WEB == no ]]; then
		calendars_by_command
	else
		[[ $VIA_WEB == yes ]] || say "Nextcloud $VERSION has no command for this yet (32 has), so the calendars come through its web address."
		export_by_web calendar
	fi
	say '' "Saved: $(many $SAVED calendar), with $(many $EVENTS event) and $(many $TASKS task)."
	((FAILED == 0)) || die "$(many $FAILED calendar) couldn't be saved. See above."
	((SAVED == 0)) || say 'Next: in the hub, open Calendars & contacts → Bring in a file, once for each .ics file.' \
		'The hub says how many are in. Those numbers should be the same as here.'
}

step_contacts() {
	needs_apps
	CARDS=0 SAVED=0 FAILED=0
	export_by_web contacts
	say '' "Saved: $(many $SAVED 'address book'), with $(many $CARDS contact)."
	((FAILED == 0)) || die "$(many $FAILED 'address book') couldn't be saved. See above."
	((SAVED == 0)) || say 'Next: in the hub, open Calendars & contacts → Bring in a file, once for each .vcf file.' \
		'The hub says how many are in. Those numbers should be the same as here.'
}

# --- public links ---

step_links() {
	needs_apps
	local i u n total=0
	: >"$W/links"
	for i in "${!USERS[@]}"; do
		u=${USERS[i]}
		sign_in "$u" || { say "  $u is skipped." && continue; }
		web GET '/ocs/v2.php/apps/files_sharing/api/v1/shares?format=json'
		PASS=''
		[[ $CODE == 200 ]] || die "Nextcloud didn't list the links: error $CODE $(why)"
		# The end of a link's address is its secret: four letters are enough to know it by.
		pick "$JSON"'
			if (!isset($j["ocs"]["data"]) || !is_array($j["ocs"]["data"])) exit(3);
			$one = fn($s) => trim(preg_replace("/[\x00-\x1f\x7f]+/", " ", (string)$s));
			$n = 0;
			foreach ($j["ocs"]["data"] as $s) {
				if (!in_array((int)$s["share_type"], [3, 4], true)) continue;
				if (!$n++) echo "\n", $argv[1], "\n";
				$p = (int)$s["permissions"]; $dir = ($s["item_type"] ?? "") === "folder";
				$can = !($p & 1) ? "add files, without seeing any" : ($dir ? ($p & 10 ? "look, add, change and delete" : ($p & 4 ? "look and add" : "look")) : ($p & 2 ? "look and change" : "look"));
				echo "\n", $one($s["path"]), $dir ? "  (folder)" : "", "\n";
				echo "  Guests can:  $can\n";
				echo "  Ends:        ", $s["expiration"] ? substr($s["expiration"], 0, 10) : "never", "\n";
				echo "  Password:    ", !empty($s["password"]) ? "yes" : "no", "\n";
				if ((int)$s["share_type"] === 4) echo "  Sent to:     ", $one($s["share_with"] ?? ""), "\n";
				if ($one($s["label"] ?? "") !== "") echo "  Label:       ", $one($s["label"]), "\n";
				if ($one($s["note"] ?? "") !== "") echo "  Note:        ", $one($s["note"]), "\n";
				if (!empty($s["stime"])) echo "  Made on:     ", date("Y-m-d", (int)$s["stime"]), "\n";
				if (!empty($s["token"])) echo "  Address:     .../s/", substr($s["token"], 0, 4), "...\n";
			}' "$u" <"$W/body" >"$W/list" || die "Nextcloud's list of links couldn't be read."
		: >"$W/body" # it had the whole addresses
		n=$(grep -c '^  Guests can: ' "$W/list")
		total=$((total + n))
		cat -- "$W/list" >>"$W/links"
		say "  $u: $(many "$n" 'public link')"
	done
	((total)) || { say '' 'There are no public links to replace.' && return; }
	{
		printf 'Public links in Nextcloud that still work, on %s.\nMake a new one in Drop for each you still use, and send it to the people who have the old one.\n' "${STAMP% *}"
		cat -- "$W/links"
	} >"$W/body"
	make_dir reports 770
	place "$W/body" "$DIR" 'public links' txt
	say '' "$(many $total 'public link'). The list: $PLACED" 'It has the first letters of each address only, so nobody can open a link with it.'
}

# --- notes and files ---

survey() { # count and size of the ordinary files below a folder
	read -r COUNT BYTES < <(find "$1" -type f -printf '%s\n' | awk '{ n++; s += $1 } END { printf "%d %.0f\n", n, s }')
}

not_files() {
	local n f
	n=$(find "$1" ! -type f ! -type d -printf x | wc -c)
	((n)) || return 0
	warn "$(many "$n" 'link to another place, or special file,' 'links to other places, or special files,') can't be copied:"
	while IFS= read -r -d '' f; do say "    $f"; done < <(find "$1" ! -type f ! -type d -printf '%P\0' | head -z -n 10)
}

# Turned off isn't enough: files stay encrypted until Nextcloud has decrypted them.
still_encrypted() {
	local f head n=0
	[[ -d $1/files_encryption ]] || return 1
	while IFS= read -r -d '' f; do
		IFS= read -r -N 7 head <"$f" || true
		[[ $head != HBEGIN: ]] || n=$((n + 1))
	done < <(find "$1/files" -type f -size +0 -print0)
	LOCKED=$n
	((n))
}

needs_files() {
	local s i
	nc encryption:status --output=json >"$W/out" || die "Nextcloud didn't say whether its files are encrypted: $(why)"
	pick "$JSON"'out(empty($j["enabled"]) ? "no" : "yes");' <"$W/out" >"$W/list" || die "Nextcloud's answer about encryption couldn't be read."
	mapfile -d '' -t s <"$W/list"
	[[ ${s[0]} == no ]] || die "Server-side encryption is on, so the files in the data folder can't be read without Nextcloud. They have to be decrypted first." \
		"The guide says how, under \"If encryption is on\". Nothing was copied."
	for s in objectstore objectstore_multibucket; do
		setting "$s" class
		[[ -z $VALUE ]] || die "This Nextcloud keeps its files in object storage ($VALUE), not in a folder. This kit can't copy from there."
	done
	[[ -n $DATA ]] || die "Nextcloud's data folder ($DATA_IN) isn't in any of the folders the container is given, so this kit can't reach it."
	[[ -d $DATA ]] || die "Nextcloud's data folder should be at $DATA, but there's no folder there."
	[[ -e $DATA/.ncdata || -e $DATA/.ocdata ]] || die "$DATA doesn't look like Nextcloud's data folder: the file .ncdata is missing."
	for i in "${!USERS[@]}"; do
		[[ -n ${HOMES[i]} ]] || continue
		! still_encrypted "${HOMES[i]}" || die "Encryption is off, but ${USERS[i]} still has $(many "$LOCKED" 'encrypted file'). They have to be decrypted first." \
			"The guide says how, under \"If encryption is on\". Nothing was copied."
	done
}

# The only place that copies files. A file that's already there is left alone, whatever is in it.
# rsync writes under a name of its own and renames when done, so a half copied file never looks whole.
copy_tree() { # dry or copy, from, to
	local -a args=(-rt -og --ignore-existing "--chown=$OWNER" '--chmod=D777,F666' --info=nonreg0 --8-bit-output --stats --no-h)
	[[ $1 == copy ]] || args+=(--dry-run)
	if [[ $1 == copy && -t 1 ]]; then
		(umask 000 && exec rsync "${args[@]}" --info=progress2 -- "$2/" "$3/") 2>"$W/err" | progress
		RC=${PIPESTATUS[0]}
	else
		(umask 000 && exec rsync "${args[@]}" -- "$2/" "$3/") >"$W/out" 2>"$W/err"
		RC=$?
	fi
	NEW_COUNT=$(sed -n 's/^Number of regular files transferred: //p' "$W/out" | tr -d ,)
	NEW_BYTES=$(sed -n 's/^Total transferred file size: \([0-9,]*\).*/\1/p' "$W/out" | tr -d ,)
	NEW_DIRS=$(sed -n 's/^Number of created files: .*dir: \([0-9,]*\).*/\1/p' "$W/out" | tr -d ,)
	NEW_COUNT=${NEW_COUNT:-0} NEW_BYTES=${NEW_BYTES:-0} NEW_DIRS=${NEW_DIRS:-0}
}

progress() { # shows how far rsync is, and keeps what it says at the end
	local l
	while IFS= read -r -d $'\r' l; do printf '\r  %s  ' "$l"; done
	printf '%s\n' "$l" >"$W/out"
	echo
}

copy_result() { # says how a copy ended
	local n
	((RC != 0)) || return 0
	if grep -q 'No space left on device' "$W/err"; then
		die "The disk you copy to is full. What was copied stays, and nothing is damaged. Make room, then run the same command again."
	fi
	case $RC in
	20) stopped ;;
	24) warn 'Some files were removed from Nextcloud during the copy.' ;;
	23)
		n=$(grep -c '^rsync: ' "$W/err")
		warn "$(many "$n" file) couldn't be copied:"
		FAILED=$((FAILED + n))
		grep '^rsync: ' "$W/err" | head -n 10 | while IFS= read -r n; do say "    ${n#rsync: }"; done
		;;
	*) die "The copy stopped: $(why "$W/err")" "What was copied stays. Run the same command again to go on." ;;
	esac
}

# Names that Windows or Shelf can't use. They're listed and copied as they are.
check_names() {
	find "$1" -mindepth 1 \( -type f -o -type d \) -printf '%P\0' | php -d display_errors=stderr -d memory_limit=2G -r '
	$seen = [];
	while (($p = stream_get_line(STDIN, 1 << 20, "\0")) !== false) {
		if ($p === "") continue;
		$n = strrpos($p, "/") === false ? $p : substr($p, strrpos($p, "/") + 1); $why = [];
		if (!preg_match("//u", $n)) $why[] = "damaged letters: neither Windows nor Shelf can open it";
		if (strpos($n, "\\") !== false) $why[] = "has a \\: neither Windows nor Shelf can open it";
		if (preg_match("/[<>:\"|?*\x01-\x1f]/", $n)) $why[] = "has a sign Windows does not allow";
		if (preg_match("/[ .]\$/D", $n)) $why[] = "ends with a dot or space: Windows cannot open it";
		if (preg_match("/^(con|prn|aux|nul|com[1-9]|lpt[1-9])(\..*)?\$/iD", $n)) $why[] = "a name Windows keeps for itself";
		$k = substr(md5(strtolower($p), true), 0, 8);
		if (isset($seen[$k])) $why[] = "differs only in capitals from another name there: Windows shows one of the two"; else $seen[$k] = 1;
		if ($why) echo $p, "\0", implode("; ", $why), "\0";
	}'
}

folder_of_notes() { # of user $1, with home $2
	local f
	NOTES_AT=${NOTES:-Notes}
	if [[ -z $NOTES ]] && nc user:setting -- "$1" notes settings >"$W/out"; then
		pick "$JSON"'out($j["notesPath"] ?? "");' <"$W/out" >"$W/list" && mapfile -d '' -t f <"$W/list" && [[ -n ${f[0]:-} ]] && NOTES_AT=${f[0]}
	fi
	NOTES_AT=${NOTES_AT#/} NOTES_AT=${NOTES_AT%/}
	[[ /$NOTES_AT/ != */../* && -n $NOTES_AT && -d $2/files/$NOTES_AT && ! -L $2/files/$NOTES_AT ]]
}

step_files() {
	needs_files
	local i u n total=0 bytes=0 dirs=0 names=() p from=() to=() who=()
	FAILED=0
	[[ $MAINTENANCE == yes ]] || warn "Nextcloud is running, so files can still change during the copy. The guide turns on its maintenance mode first."
	say "From:  $DATA" "To:    $TO/files" "Left out: old versions, trash, previews and caches."
	: >"$W/names"
	for i in "${!USERS[@]}"; do
		u=${USERS[i]}
		if [[ -z ${HOMES[i]} || ! -d ${HOMES[i]}/files ]]; then
			say '' "$u: no files."
			continue
		fi
		[[ ! -L $TO/files && ! -L $TO/files/$u ]] || die "$TO/files/$u is a link to another place. Remove it first."
		survey "${HOMES[i]}/files"
		p=$TO/files/$u
		[[ -d $p ]] || p=$W/nothing
		copy_tree dry "${HOMES[i]}/files" "$p"
		((RC == 0 || RC == 24)) || die "Couldn't look through the files of $u: $(why)"
		total=$((total + NEW_COUNT)) bytes=$((bytes + NEW_BYTES)) dirs=$((dirs + NEW_DIRS))
		say '' "$u: $(many "$COUNT" file), $(human "$BYTES")" "  Still to copy: $(many "$NEW_COUNT" file), $(human "$NEW_BYTES")"
		((COUNT == NEW_COUNT)) || say "  Already there, and left alone: $(many $((COUNT - NEW_COUNT)) file)"
		not_files "${HOMES[i]}/files"
		check_names "${HOMES[i]}/files" >"$W/list"
		mapfile -d '' -t names <"$W/list"
		if ((${#names[@]})); then
			warn "$(many $((${#names[@]} / 2)) name) that Windows or Shelf can't use. They're copied as they are; rename them in Nextcloud first if you want."
			for ((n = 0; n < ${#names[@]}; n += 2)); do
				clean "$u: ${names[n]}  ->  ${names[n + 1]}"
				printf '%s\n' "$CLEAN" >>"$W/names"
				((n >= 20)) || say "    ${names[n]}" "        ${names[n + 1]}"
			done
		fi
		from+=("${HOMES[i]}/files") to+=("files/$u") who+=("$u")
	done
	if [[ -s $W/names ]]; then
		make_dir reports 770
		place "$W/names" "$DIR" 'names to look at' txt
		say '' "All those names are in $PLACED"
	fi
	say '' "Together: $(many "$total" file) to copy, $(human "$bytes"). Free there: $(human "$FREE")."
	((bytes < FREE)) || die "That doesn't fit. Make room, or pick another place with --to. Nothing was copied."
	((total + dirs)) || { say 'Everything is there already.' 'Next: bash move.sh compare' && return; }
	if [[ $COPY == no ]]; then
		say 'This only looked: nothing was copied. To copy, run: bash move.sh files --copy'
		return
	fi
	ask "Copy to $TO/files?" || { say 'Nothing was copied.' && return; }
	total=0
	for i in "${!from[@]}"; do
		say "Copying the files of ${who[i]}..."
		make_dir "${to[i]}" 777
		copy_tree copy "${from[i]}" "$DIR"
		copy_result
		total=$((total + NEW_COUNT))
	done
	say '' "Copied: $(many "$total" file)."
	((FAILED == 0)) || die 'Not everything could be copied. See above, then run the same command again.'
	say 'Next: bash move.sh compare'
}

step_notes() {
	needs_files
	local i u n
	FAILED=0
	for i in "${!USERS[@]}"; do
		u=${USERS[i]}
		if [[ -z ${HOMES[i]} ]] || ! folder_of_notes "$u" "${HOMES[i]}"; then
			say "$u: there's no folder \"$NOTES_AT\"." "  If the notes are in another one: bash move.sh notes --user $(printf %q "$u") --notes-folder NAME"
			continue
		fi
		n=${HOMES[i]}/files/$NOTES_AT
		survey "$n"
		say "$u: $(many "$(find "$n" -path '*/.attachments*' -prune -o -type f \( -iname '*.md' -o -iname '*.txt' -o -iname '*.org' -o -iname '*.markdown' -o -iname '*.note' \) -printf x | wc -c)" note) in \"$NOTES_AT\", $(many "$COUNT" file) with the pictures, $(human "$BYTES")"
		((BYTES < FREE)) || die "That doesn't fit: only $(human "$FREE") is free."
		ask "Copy them to $TO/notes/$u?" || continue
		make_dir "notes/$u" 777
		copy_tree copy "$n" "$DIR"
		copy_result
		survey "$DIR"
		say "  Copied now: $(many "$NEW_COUNT" file). In the copy: $(many "$COUNT" file)."
	done
	((FAILED == 0)) || die 'Not everything could be copied. See above, then run the same command again.'
}

# --- compare ---

ZEROS=0000000000000000000000000000000000000000000000000000000000000000

# Splits the files below $1 into those whose checksum is known from an earlier read ($4: sum, date,
# path) and those still to read ($5). What was read is in $2, a line for each file ended by a zero
# byte: sum, size, date, date of the last change to anything about it, path. A file that changed
# since then doesn't match its line any more, and is read again.
known() {
	local r key h cur='' have=yes p t
	: >"$4"
	: >"$5"
	{
		sed -z "s/^/$ZEROS /" "$3"
		cat -- "$2"
	} | sort -z -t ' ' -k 2 >"$W/sorted" || die "The server's memory for temporary files is full."
	while IFS= read -r -d '' r; do
		h=${r:0:64} key=${r:65}
		if [[ $h == "$ZEROS" ]]; then
			[[ $have == yes ]] || printf '%s\0' "$cur" >&4
			cur=$key have=no
		elif [[ $key == "$cur" && $have == no ]]; then
			have=yes
			p=${key#* } t=${p%% *}
			p=${p#* } p=${p#* }
			printf '%s %s %s\0' "$h" "${t%%.*}" "$p" >&3
		fi
	done <"$W/sorted" 3>"$4" 4>"$5"
	[[ $have == yes ]] || printf '%s\0' "$cur" >>"$5"
}

read_batch() { # for read_sums, with its variables
	local r p ok=yes
	((${#batch[@]})) || return 0
	# Not read from it directly: Ctrl+C wouldn't reach it then, and it would go on reading a large file.
	(cd -- "$root" && exec sha256sum -z -- "${batch[@]}") >"$W/sums" 2>/dev/null
	while IFS= read -r -d '' r; do
		p=${r:68} # after the sum, two spaces and ./
		[[ -z ${keys[$p]:-} ]] || printf '%s %s\0' "${r:0:64}" "${keys[$p]}" || ok=no
	done <"$W/sums" >>"$state"
	[[ $ok == yes ]] || die "Can't write $state. Is the disk full?"
	done=$((done + ${#batch[@]}))
	[[ ! -t 1 ]] || printf '\r  %s: %s of %s read ' "$name" "$done" "$all"
	batch=() size=0 keys=()
}

# Reads every file below $1 that isn't in $2 yet, and adds it there as it goes.
read_sums() {
	local root=$1 state=$2 out=$3 name=$4 key p batch=() size=0 done=0 all
	local -A keys=()
	[[ -e $state ]] || { : >"$state" && chown -- "$OWNER" "$state" && chmod 660 -- "$state"; } || die "Can't write $state."
	# stopped halfway through a line: end that line, so that it matches no file
	[[ ! -s $state || $(tail -c 1 -- "$state" | od -An -tx1) == ' 00' ]] || printf ' cut short\0' >>"$state"
	(cd -- "$root" && find . -type f -printf '%s %T@ %C@ %P\0') >"$W/now" || true
	known "$root" "$state" "$W/now" "$out" "$W/todo"
	all=$(tr -cd '\0' <"$W/todo" | wc -c)
	while IFS= read -r -d '' key; do
		p=${key#* } p=${p#* } p=${p#* }
		batch+=("./$p") keys[$p]=$key size=$((size + ${key%% *}))
		((${#batch[@]} < 200 && size < 1000000000)) || read_batch
	done <"$W/todo"
	read_batch
	[[ ! -t 1 ]] || ((all == 0)) || echo
	known "$root" "$state" "$W/now" "$out" "$W/todo"
	(cd -- "$root" && find . -mindepth 1 -type d -printf '%P\0') | sort -z >"$out.dirs"
}

compare_pair() { # Nextcloud's folder, the copy, what to call it, a file name for the sums
	local r p h list=() same missing=0 differ=0 dates=0 extra=0 unread=0 changed
	local -A a=() b=()
	say '' "$3"
	make_dir reports/sums 770
	read_sums "$1" "$DIR/$4 in Nextcloud" "$W/a" 'Nextcloud'
	while IFS= read -r -d '' p; do
		p=${p#* } p=${p#* } p=${p#* }
		unread=$((unread + 1)) list+=("can't be read in Nextcloud   $p")
	done <"$W/todo"
	read_sums "$2" "$DIR/$4 copied" "$W/b" 'the copy'
	while IFS= read -r -d '' p; do
		p=${p#* } p=${p#* } p=${p#* }
		unread=$((unread + 1)) list+=("can't be read in the copy    $p")
	done <"$W/todo"
	sort -z "$W/a" >"$W/a1" && sort -z "$W/b" >"$W/b1"
	same=$(comm -z -12 "$W/a1" "$W/b1" | tr -cd '\0' | wc -c)
	while IFS= read -r -d '' r; do p=${r:65} && a[${p#* }]="${r:0:64} ${p%% *}"; done < <(comm -z -23 "$W/a1" "$W/b1")
	while IFS= read -r -d '' r; do p=${r:65} && b[${p#* }]="${r:0:64} ${p%% *}"; done < <(comm -z -13 "$W/a1" "$W/b1")
	while IFS= read -r -d '' p; do
		h=${b[$p]:-}
		if [[ -z $h ]]; then
			missing=$((missing + 1)) list+=("not in the copy              $p")
		elif [[ ${h%% *} == "${a[$p]%% *}" ]]; then
			dates=$((dates + 1)) list+=("the same, with another date  $p")
		else
			differ=$((differ + 1)) changed=''
			((${a[$p]#* } <= ${h#* })) || changed='  (newer in Nextcloud)'
			list+=("different                    $p$changed")
		fi
	done < <(((${#a[@]})) && printf '%s\0' "${!a[@]}" | sort -z)
	while IFS= read -r -d '' p; do
		[[ -z ${a[$p]:-} ]] || continue
		extra=$((extra + 1)) list+=("only in the copy             $p")
	done < <(((${#b[@]})) && printf '%s\0' "${!b[@]}" | sort -z)
	while IFS= read -r -d '' p; do
		missing=$((missing + 1)) list+=("folder not in the copy       $p")
	done < <(comm -z -23 "$W/a.dirs" "$W/b.dirs")

	say "  The same on both sides: $(many "$((same + dates))" file)"
	not_files "$1"
	((missing + differ + unread + dates + extra)) || { say '  Nothing differs.' && return; }
	((missing == 0)) || warn "Not in the copy: $missing"
	((differ == 0)) || warn "Different: $differ"
	((unread == 0)) || warn "Couldn't be read: $unread"
	((extra == 0)) || say "  Only in the copy: $extra"
	((dates == 0)) || say "  The same, with another date: $dates"
	BAD=$((BAD + missing + differ + unread))
	printf '\n%s\n\n' "$3" >>"$W/report"
	for r in "${!list[@]}"; do
		clean "${list[r]}"
		printf '%s\n' "$CLEAN" >>"$W/report"
		((r >= 20)) || say "    ${list[r]}"
	done
	((${#list[@]} <= 20)) || say "    ... and $(many $((${#list[@]} - 20)) other)"
}

step_compare() {
	needs_files
	local i u done=0 notes
	BAD=0
	: >"$W/report"
	say 'Reading every file on both sides. This can take hours; you can stop it, and it goes on where it was.'
	for i in "${!USERS[@]}"; do
		u=${USERS[i]}
		[[ -n ${HOMES[i]} && -d ${HOMES[i]}/files ]] || continue
		if [[ -d $TO/files/$u && ! -L $TO/files/$u ]]; then
			compare_pair "${HOMES[i]}/files" "$TO/files/$u" "Files of $u" "$u files"
			done=$((done + 1))
		else
			warn "The files of $u aren't copied yet."
			BAD=$((BAD + 1))
		fi
		if [[ -d $TO/notes/$u && ! -L $TO/notes/$u ]] && folder_of_notes "$u" "${HOMES[i]}"; then
			notes=$NOTES_AT
			compare_pair "${HOMES[i]}/files/$notes" "$TO/notes/$u" "Notes of $u" "$u notes"
		fi
	done
	((done)) || die 'Nothing is copied yet. Run first: bash move.sh files --copy'
	if [[ -s $W/report ]]; then
		make_dir reports 770
		place "$W/report" "$DIR" 'what differs' txt
		say '' "The whole list: $PLACED"
	fi
	say ''
	((BAD == 0)) || die "The copy isn't complete yet." \
		'For what is missing, run: bash move.sh files --copy' \
		'A file that differs is never replaced. Delete it from the copy yourself if Nextcloud has the right one, then copy again.'
	say 'Every file is in the copy, byte for byte.'
}

# --- check ---

step_check() {
	local f i n first=() apps='' have='' db
	say "Nextcloud:   \"$CONTAINER\", version $VERSION" "Image:       $IMAGE"
	((MAJOR >= 28 && MAJOR <= 35)) || warn "This kit was checked with Nextcloud 28 to 35. It only reads, so trying is safe, but look at its answers with care."
	setting dbtype
	db=$VALUE
	setting dbhost
	n=$VALUE
	say "Data folder: ${DATA:-not on a folder of the server ($DATA_IN)}" "Database:    ${db:-unknown}${n:+, at $n}"
	[[ $MAINTENANCE == no ]] || warn 'Maintenance mode is on: calendars, contacts and links need it off.'

	say "Copy to:     $TO, with $(human "$FREE") free"
	[[ -d $TO ]] || first+=("Add the share \"$(basename -- "$TO")\" in Unraid: Shares → Add Share.")
	needs_files
	say 'Encryption:  off'

	local total=0
	say '' 'Users'
	for i in "${!USERS[@]}"; do
		n=${HOMES[i]:+${HOMES[i]}/files}
		if [[ -n $n && -d $n ]]; then survey "$n"; else COUNT=0 BYTES=0; fi
		total=$((total + BYTES))
		say "  ${USERS[i]}$([[ ${NAMES[i]} == "${USERS[i]}" ]] || printf ' (%s)' "${NAMES[i]}"): $(many "$COUNT" file), $(human "$BYTES"), last signed in ${SEEN[i]%%T*}"
	done
	((${#ONLY[@]})) || for f in "$DATA"/*/files; do
		[[ -d $f ]] || continue
		n=no
		for i in ${HOMES[@]+"${HOMES[@]}"}; do [[ $f != "$i/files" ]] || n=yes; done
		[[ $n == yes ]] || warn "$f belongs to nobody in Nextcloud's list of users, and won't be copied. Look what's in it."
	done
	((total < FREE)) || first+=("Make room: the files are $(human "$total") and $TO has $(human "$FREE") free.")

	if nc app:list --output=json >"$W/out"; then
		pick "$JSON"'
			$on = $j["enabled"] ?? [];
			$ours = ["calendar" => "Calendar", "contacts" => "Contacts", "tasks" => "Tasks", "notes" => "Notes"];
			$theirs = ["deck" => "Deck", "spreed" => "Talk", "passwords" => "Passwords", "bookmarks" => "Bookmarks", "mail" => "Mail",
				"forms" => "Forms", "polls" => "Polls", "tables" => "Tables", "collectives" => "Collectives", "news" => "News", "cospend" => "Cospend",
				"health" => "Health", "maps" => "Maps", "memories" => "Memories", "photos" => "Photos (albums)", "music" => "Music", "timemanager" => "TimeManager",
				"groupfolders" => "Team folders", "end_to_end_encryption" => "End-to-end encryption", "appointments" => "Appointments", "keeweb" => "KeeWeb"];
			$name = fn($l) => implode(", ", array_values(array_intersect_key($l, $on)));
			out($name($ours), $name($theirs), isset($on["files_external"]) ? "yes" : "no");' <"$W/out" >"$W/list" && mapfile -d '' -t f <"$W/list" &&
			have=${f[0]} apps=${f[1]} n=${f[2]}
		say '' "Apps this kit copies from: ${have:-none of Calendar, Contacts, Tasks and Notes}"
		[[ -z $apps ]] || warn "Apps with data this kit doesn't copy: $apps" '    Take what you need out of each of them first.'
	else
		warn "Nextcloud didn't list its apps: $(why)"
		n=no
	fi

	if [[ $n == yes && $MAINTENANCE == no ]]; then
		if nc files_external:list --all --output=json >"$W/out" &&
			pick "$JSON"'foreach ($j as $m) out($m["mount_point"] ?? "", $m["configuration"]["datadir"] ?? "", $m["configuration"]["host"] ?? "");' <"$W/out" >"$W/list"; then
			mapfile -d '' -t f <"$W/list"
			for ((i = 0; i < ${#f[@]}; i += 3)); do
				n=${f[i + 2]:+on ${f[i + 2]}}
				if [[ -n ${f[i + 1]} ]]; then if on_server "${f[i + 1]%/}"; then n="in $HERE"; else n="in ${f[i + 1]}"; fi; fi
				warn "External storage \"${f[i]}\" isn't copied. Its files stay where they are${n:+: $n}."
			done
		else
			warn "Nextcloud didn't list its external storage: $(why)"
		fi
	fi
	if [[ -d $DATA/__groupfolders ]]; then
		n=$(find "$DATA/__groupfolders" -mindepth 1 -maxdepth 1 -type d -name '[0-9]*' -printf x | wc -c)
		((n == 0)) || warn "$(many "$n" 'team folder') won't be copied. They are in $DATA/__groupfolders"
	fi

	if ((MAJOR >= 32)) && [[ $MAINTENANCE == no ]] && nc share:list --output=json >"$W/out" &&
		n=$(pick "$JSON"'echo count(array_filter($j, fn($s) => in_array($s["type"] ?? "", ["link", "email"], true)));' <"$W/out"); then
		say '' "Public links: $n"
	else
		say '' 'Public links: run "bash move.sh links" to see them.'
	fi

	say '' 'Before you copy'
	for f in ${first[@]+"${first[@]}"}; do say "  - $f"; done
	say '  - Finish the off-site copy of what matters, and bring one file back from it.' '  - Then go on with the guide, step by step.'
}

# --- start ---

stopped() {
	trap - INT TERM HUP
	say '' 'Stopped. What was done stays. Run the same command again to go on.' >&2
	exit 130
}

main() {
	while (($#)); do
		case $1 in
		-h | --help | help)
			usage
			exit 0
			;;
		--copy) COPY=yes ;;
		--web) VIA_WEB=yes ;;
		--to | --user | --container | --url | --owner | --notes-folder)
			(($# > 1)) && [[ -n $2 ]] || die "$1 needs a value after it."
			case $1 in
			--to) TO=$2 ;;
			--user) ONLY+=("$2") ;;
			--container) CONTAINER=$2 ;;
			--url) URL=$2 ;;
			--owner) OWNER=$2 ;;
			--notes-folder) NOTES=$2 ;;
			esac
			shift
			;;
		-*) die "There's no option $1. For help: bash move.sh --help" ;;
		*)
			[[ -z $STEP ]] || die "One step at a time: $STEP or $1?"
			STEP=$1
			;;
		esac
		shift
	done
	case $STEP in
	'')
		usage
		exit 0
		;;
	check | calendars | contacts | notes | files | compare | links) ;;
	*) die "There's no step \"$STEP\". For help: bash move.sh --help" ;;
	esac
	[[ $OWNER =~ ^[0-9]+:[0-9]+$ ]] || die "--owner needs two numbers, such as 99:100."
	[[ $COPY == no || $STEP == files ]] || die '--copy goes with "files".'
	((EUID == 0)) || [[ $OWNER == "$EUID:$(id -g)" ]] || die 'Run this as root, as you are in the Unraid terminal.'
	local t
	for t in docker php rsync curl awk sed grep find sort comm cmp sha256sum flock df stat readlink mktemp od; do
		command -v "$t" >/dev/null || die "This server has no \"$t\", which the kit needs."
	done

	umask 077
	W=$(mktemp -d) || die "Can't make a temporary folder."
	mkdir "$W/nothing"
	# The lock is let go by name, because a program that's still ending would keep it for a moment.
	trap 'flock -u 9 2>/dev/null; rm -rf -- "$W"' EXIT
	trap stopped INT TERM HUP
	STAMP=$(date '+%Y-%m-%d %H.%M.%S')
	KIND='' IMAGE='' MOUNTS=() DIR='' VALUE='' NEW=no CODE='' RC=0 LOGIN='' PASS='' ADDRESS_OK=no

	look_at_nextcloud
	check_target
	[[ $STEP == check && ! -d $TO ]] || open_target
	"step_$STEP"
}

# Loading this file from a test runs nothing.
[[ ${BASH_SOURCE[0]} != "$0" ]] || main "$@"
