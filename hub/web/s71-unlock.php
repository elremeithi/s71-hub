#!/usr/bin/php
<?php
// s71-unlock: undo RaidPilot's panic lock from the server itself, with no Docker and no hub needed.
// The RaidPilot helper installs it every minute. Run it in the Unraid terminal (at home, or over
// your VPN): it takes the Cloudflare block rule down, calls the router's unlock address, lets file
// sharing back on and puts the containers' autostart back, then tells the hub, which starts
// unlocked. --restore also starts again the containers and VMs that were running.
// With the S71 Panic plugin installed, it lifts that one's firewall lock first.

$D = getenv('S71_HOST_DIR') ?: '__DIR__';
$TPL = getenv('S71_TEMPLATES') ?: '/boot/config/plugins/dockerMan/templates-user';
$CF = getenv('S71_CF_API') ?: 'https://api.cloudflare.com/client/v4';
$SAMBA = getenv('S71_RC_SAMBA') ?: '/etc/rc.d/rc.samba';
$NFSD = getenv('S71_RC_NFSD') ?: '/etc/rc.d/rc.nfsd';
$AUTOSTART = getenv('S71_AUTOSTART') ?: '/var/lib/docker/unraid-autostart';
$PANIC = getenv('S71_PANIC_BIN') ?: '/usr/local/sbin/s71-panic';
const RULE = 'S71 Hub panic';

$args = array_slice($argv, 1);
if (array_intersect($args, ['-h', '--help'])) {
    echo "s71-unlock [--restore] [-y]\n  Undo RaidPilot's panic lock from the server itself.\n  --restore  also start again the containers and VMs that were running\n  -y         don't ask first\n";
    exit(0);
}
$restore = in_array('--restore', $args, true);
$yes = in_array('-y', $args, true);
if (function_exists('posix_getuid') && posix_getuid() !== 0 && !getenv('S71_HOST_DIR')) {
    fwrite(STDERR, "Run it as root (the Unraid terminal is).\n");
    exit(1);
}

function ok($s) { echo "  \033[32m✓\033[0m $s\n"; }
function no($s) { global $problems; $problems[] = $s; echo "  \033[31m✗\033[0m $s\n"; }
function note($s) { echo "  · $s\n"; }
$problems = [];

// What the lock changed: the hub keeps a copy next to the helper's files (on appdata).
$st = null;
if (is_dir($D)) {
    $j = @file_get_contents("$D/panic.json");
    $st = $j ? json_decode($j, true) : null;
}
// The hub's settings: from its Unraid template on the flash drive, there even with Docker down.
$conf = [];
foreach (glob("$TPL/my-*.xml") ?: [] as $f) {
    $x = @simplexml_load_file($f);
    if (!$x || stripos((string)$x->Repository, 's71-hub') === false) continue;
    foreach ($x->Config as $c) $conf[(string)$c['Target']] = trim((string)$c);
    break;
}
$token = $conf['CLOUDFLARE_API_TOKEN'] ?? '';
$router = $conf['PANIC_ROUTER_UNLOCK_URL'] ?? '';

echo "\033[1mRaidPilot: unlock the server\033[0m\n";
if ($st && !empty($st['active'])) {
    echo '  Locked since ' . date('M j H:i', intdiv((int)$st['since'], 1000)) . ' by ' . ($st['by'] ?? '?') . ".\n";
} elseif ($st) {
    echo "  The hub doesn't think the server is locked. Running anyway undoes anything left over.\n";
} else {
    echo "  The hub's lock details aren't readable (" . (is_dir($D) ? "no $D/panic.json" : "$D isn't there: is the array stopped?") . ").\n  Doing what can be done without them: Cloudflare and the router.\n";
}
echo "  This will: take the Cloudflare block rule down" . ($router ? ', call the router\'s unlock address' : '')
    . ($st ? ', let file sharing back on, put autostart back' . ($restore ? ', start again what was running' : '') : '') . ", and tell the hub.\n";
if (!$yes) {
    echo 'Unlock? (yes/no): ';
    if (strtolower(trim((string)fgets(STDIN))) !== 'yes') { echo "Nothing was changed.\n"; exit(0); }
}

// 0. the S71 Panic plugin's firewall, or nothing below gets to the internet
if (is_executable($PANIC)) {
    $o = [];
    exec(escapeshellarg($PANIC) . ' firewall-off 2>&1', $o, $rcode);
    $rcode === 0 ? ok('Firewall: the internet is let through again') : no('Firewall: ' . trim(implode(' ', $o)));
}

// 1. Cloudflare
function cf($method, $path, $token) {
    global $CF;
    $c = curl_init($CF . $path);
    curl_setopt_array($c, [CURLOPT_CUSTOMREQUEST => $method, CURLOPT_RETURNTRANSFER => true, CURLOPT_TIMEOUT => 20,
        CURLOPT_HTTPHEADER => ["Authorization: Bearer $token", 'Content-Type: application/json']]);
    $out = curl_exec($c);
    $code = curl_getinfo($c, CURLINFO_HTTP_CODE);
    curl_close($c);
    return [$code, $out === false ? null : json_decode($out, true)];
}
if ($token === '') {
    note('No Cloudflare token in the hub\'s template: nothing to do at Cloudflare.');
} else {
    $zones = array_values(array_filter($st['zones'] ?? [], fn($z) => preg_match('/^[A-Za-z0-9]{1,64}$/', $z)));
    if (!$zones) { // no list: look in every zone the token can see
        [$code, $r] = cf('GET', '/zones?per_page=50', $token);
        foreach ($r['result'] ?? [] as $z) $zones[] = $z['id'];
        if ($code !== 200) no("Cloudflare: can't list the zones (HTTP $code)");
    }
    foreach ($zones as $z) {
        [$code, $r] = cf('GET', "/zones/$z/rulesets/phases/http_request_firewall_custom/entrypoint", $token);
        if ($code === 404) continue;
        if ($code !== 200) { no("Cloudflare zone $z: HTTP $code"); continue; }
        $rs = $r['result'] ?? [];
        $gone = 0;
        foreach ($rs['rules'] ?? [] as $rule) {
            if (strpos($rule['description'] ?? '', RULE) !== 0) continue;
            [$c2] = cf('DELETE', "/zones/$z/rulesets/{$rs['id']}/rules/{$rule['id']}", $token);
            $c2 === 200 ? $gone++ : no("Cloudflare zone $z: removing the rule answered HTTP $c2");
        }
        if ($gone) ok("Cloudflare: block rule removed (zone $z)");
    }
    if (!array_filter($problems, fn($p) => str_starts_with($p, 'Cloudflare'))) ok('Cloudflare: no block rule left');
}

// 2. the router
if ($router !== '') {
    $c = curl_init($router);
    curl_setopt_array($c, [CURLOPT_POST => true, CURLOPT_RETURNTRANSFER => true, CURLOPT_TIMEOUT => 20,
        CURLOPT_POSTFIELDS => '{"event":"unlock","from":"S71 Hub"}', CURLOPT_HTTPHEADER => ['Content-Type: application/json']]);
    $out = curl_exec($c);
    $code = curl_getinfo($c, CURLINFO_HTTP_CODE);
    curl_close($c);
    ($out !== false && $code < 300) ? ok('Router: unlock address called') : no('Router: the unlock address ' . ($out === false ? "didn't answer" : "answered HTTP $code"));
}

if ($st) {
    // 3. file sharing: the lock goes; on again only if it was on and --restore
    foreach (['smb' => $SAMBA, 'nfs' => $NFSD] as $k => $rc) {
        $lock = "$D/$k.locked";
        $wasLocked = in_array($k, $st['sharesLock'] ?? [], true) || file_exists($lock);
        if (!$wasLocked) continue;
        @unlink($lock);
        if ($restore && in_array($k, $st['sharesWere'] ?? [], true)) {
            exec(escapeshellarg($rc) . ' start >/dev/null 2>&1', $o, $rcode);
            $rcode === 0 ? ok(strtoupper($k) . ' on again') : no(strtoupper($k) . " didn't start ($rc start)");
        } else {
            ok(strtoupper($k) . ' no longer kept off' . (in_array($k, $st['sharesWere'] ?? [], true) ? ' (turn it on in Unraid, or use --restore)' : ''));
        }
    }

    // 4. containers: autostart back as it was; started again with --restore
    $cs = array_values(array_filter($st['containers'] ?? [], fn($c) => preg_match('/^[A-Za-z0-9][A-Za-z0-9_.-]*$/', $c['name'] ?? '')));
    $want = array_values(array_map(fn($c) => $c['name'], array_filter($cs, fn($c) => !empty($c['autoStart']))));
    if ($want) {
        if (!is_dir(dirname($AUTOSTART))) {
            no('Autostart: Docker isn\'t running, so it can\'t be put back now. The hub does it when it starts.');
        } else {
            $lines = file_exists($AUTOSTART) ? file($AUTOSTART, FILE_IGNORE_NEW_LINES | FILE_SKIP_EMPTY_LINES) : [];
            $have = array_map(fn($l) => preg_split('/\s+/', trim($l))[0], $lines);
            $add = array_diff($want, $have);
            if ($add && file_put_contents($AUTOSTART, implode("\n", array_merge($lines, $add)) . "\n") === false) {
                no('Autostart: can\'t write ' . $AUTOSTART);
            } else {
                ok('Autostart back on for ' . count($want) . ' container' . (count($want) === 1 ? '' : 's'));
            }
        }
    }
    if ($restore) {
        $docker = trim((string)shell_exec('command -v docker'));
        foreach ($cs as $c) {
            if (empty($c['running']) || stripos($c['name'], 's71') !== false) continue;
            if ($docker === '') { no("{$c['name']}: Docker isn't running"); continue; }
            exec('docker start ' . escapeshellarg($c['name']) . ' >/dev/null 2>&1', $o, $rcode);
            $rcode === 0 ? ok("Started {$c['name']}") : no("{$c['name']} didn't start");
        }
        foreach ($st['vms'] ?? [] as $v) {
            $n = $v['name'] ?? '';
            if ($n === '' || strpbrk($n, "\n\r") !== false) continue;
            exec('virsh start ' . escapeshellarg($n) . ' >/dev/null 2>&1', $o, $rcode);
            $rcode === 0 ? ok("Started VM $n") : no("VM $n didn't start");
        }
    }
}

// 5. tell the hub: it finishes the unlock when it sees this (now, or when it next starts)
if (is_dir($D)) {
    $marker = json_encode(['at' => time(), 'restore' => $restore, 'problems' => $problems]) . "\n";
    if (@file_put_contents("$D/unlocked.json.tmp", $marker) !== false && @rename("$D/unlocked.json.tmp", "$D/unlocked.json")) {
        ok('The hub is told: it unlocks within seconds, or when it next starts');
    } else {
        no("Couldn't tell the hub ($D)");
    }
} else {
    no("Couldn't tell the hub: $D isn't there. Start the array, then run s71-unlock again.");
}
echo $problems ? "\nDone, with " . count($problems) . " thing(s) to check above.\n" : "\n\033[32mUnlocked.\033[0m\n";
exit($problems ? 2 : 0);
