#!/usr/bin/php
<?php
// Moves your old Shelf, FastDAV, FlowChat, RaidPilot, Syncking and DialDeck containers into
// the hub, in the Unraid terminal. It uses the hub's own "Move in" (Backup & restore), which
// copies each app's data AND carries over its sign-ins and passwords, so your devices stay
// signed in. Nothing is copied until you say yes.
//
// Run it on the Unraid server, with RaidPilot started:
//   php move-in.php                 (the hub at http://127.0.0.1:8080)
//   php move-in.php http://127.0.0.1:8090   (if you gave the hub another port)
//
// It only reads your old containers' folders; their data stays where it is.

const RED = "\033[31m", GREEN = "\033[32m", YELLOW = "\033[33m", BOLD = "\033[1m", DIM = "\033[2m", OFF = "\033[0m";

$hub = rtrim($argv[1] ?? 'http://127.0.0.1:8080', '/');
$token = '';

function say($s = '') { echo $s, "\n"; }
function bad($s) { say(RED . $s . OFF); exit(1); }

function ask($q, $default = '', $hidden = false) {
    echo $q . ($default !== '' ? " [$default]" : '') . ': ';
    if ($hidden) shell_exec('stty -echo 2>/dev/null');
    $a = fgets(STDIN);
    if ($hidden) { shell_exec('stty echo 2>/dev/null'); echo "\n"; }
    $a = $a === false ? '' : trim($a);
    return $a === '' ? $default : $a;
}

function call($method, $path, $body = null) {
    global $hub, $token;
    $c = curl_init($hub . $path);
    $h = ['X-S71: 1', 'Content-Type: application/json'];
    if ($token !== '') $h[] = 'Authorization: Bearer ' . $token;
    curl_setopt_array($c, [CURLOPT_CUSTOMREQUEST => $method, CURLOPT_RETURNTRANSFER => true, CURLOPT_HTTPHEADER => $h,
        CURLOPT_CONNECTTIMEOUT => 5, CURLOPT_TIMEOUT => 60]);
    if ($body !== null) curl_setopt($c, CURLOPT_POSTFIELDS, json_encode($body));
    $out = curl_exec($c);
    $code = curl_getinfo($c, CURLINFO_HTTP_CODE);
    curl_close($c);
    if ($out === false) return [0, null];
    return [$code, json_decode($out, true)];
}

function size($n) {
    foreach (['B', 'KB', 'MB', 'GB', 'TB'] as $u) {
        if ($n < 1024 || $u === 'TB') return ($u === 'B' ? $n : number_format($n, 1)) . " $u";
        $n /= 1024;
    }
}

// 1. Is the hub up?
[$code] = call('GET', '/healthz');
if ($code !== 200) {
    say(RED . "RaidPilot doesn't answer at $hub." . OFF);
    say('Start it in the Docker tab. If it won\'t start because a port is in use, these containers hold the hub\'s ports:');
    say(shell_exec("docker ps --format '  {{.Names}}  {{.Ports}}' 2>/dev/null | grep -E ':(8080|8443|38400)->'") ?: '  (none found)');
    say('Stop them (docker stop <name>), start RaidPilot, and run this again.');
    exit(1);
}
say(BOLD . "RaidPilot: move in from the old containers" . OFF);
say(DIM . "Nothing is copied until you say yes." . OFF);
say();

// 2. Sign in (as a device called "Move-in script", signed out again at the end)
$user = ask('Hub username', 'admin');
$pass = ask('Hub password', '', true);
$code = '';
for ($try = 0; ; $try++) {
    [$st, $j] = call('POST', '/api/app/login', ['user' => $user, 'password' => $pass, 'code' => $code, 'device' => 'Move-in script']);
    if ($st === 200 && !empty($j['token'])) { $token = $j['token']; break; }
    if (!empty($j['needCode']) && $try < 3) { $code = ask('Code from your authenticator app'); continue; }
    bad('Sign-in failed: ' . ($j['error'] ?? "HTTP $st"));
}
register_shutdown_function(function () { global $token; if ($token !== '') call('POST', '/api/app/logout', new stdClass()); });

// 3. What moving in would do
function plan() {
    [$st, $j] = call('GET', '/api/import');
    if ($st !== 200) bad('The hub answered: ' . ($j['error'] ?? "HTTP $st"));
    return $j;
}
$p = plan();
say();
if (!empty($p['note'])) say(YELLOW . $p['note'] . OFF);
if (empty($p['items'])) bad("The hub found no old containers to move in from. Check that \"Unraid templates\" is mapped in its settings.");

$todo = [];
foreach ($p['items'] as $it) {
    $state = $it['state'] ?? '';
    say(BOLD . $it['name'] . OFF . DIM . '  (old container "' . $it['container'] . '"' . ($state ? ", $state" : '') . ')' . OFF);
    if (!empty($it['data'])) say('  Data:  ' . $it['data'] . '  ' . DIM . size($it['size']) . ', ' . $it['files'] . ' files' . OFF);
    foreach ($it['keeps'] ?? [] as $k) say(GREEN . '  Keeps: ' . OFF . $k);
    foreach ($it['warnings'] ?? [] as $w) say(YELLOW . '  Check: ' . OFF . $w);
    if (!empty($it['blocked'])) say(RED . '  Can\'t move in yet: ' . OFF . $it['blocked']);
    elseif (!empty($it['done'])) say(DIM . '  Already moved in on ' . substr($it['done'], 0, 10) . '.' . OFF);
    else $todo[] = $it;
    say();
}
if (!$todo) {
    $blocked = array_filter($p['items'], fn($i) => !empty($i['blocked']));
    say($blocked ? 'Nothing can be moved in yet. Fix what it says above (in Docker → S71-Hub → Edit), then run this again.' : 'Everything is already moved in.');
    exit(0);
}

$names = implode(', ', array_map(fn($i) => $i['name'], $todo));
say("Moving in copies the data of: " . BOLD . $names . OFF);
say('The old containers are stopped and their autostart turned off; their folders stay as they are,');
say('so you can always go back to them. Each app in the hub is replaced by what is copied.');
if (strtolower(ask('Go ahead? (yes/no)', 'no')) !== 'yes') { say('Nothing was changed.'); exit(0); }

// 4. Move in, and show what happens
[$st, $j] = call('POST', '/api/import', ['apps' => array_values(array_map(fn($i) => $i['id'], $todo))]);
if ($st !== 200) bad('The hub answered: ' . ($j['error'] ?? "HTTP $st"));
$shown = 0;
do {
    sleep(2);
    $job = plan()['job'];
    $log = $job['log'] ?? [];
    for (; $shown < count($log); $shown++) say('  ' . $log[$shown]);
} while (!empty($job['running']));
say();
if (!empty($job['error'])) bad('It stopped: ' . $job['error']);

// 5. What's left to check
$left = [];
foreach (plan()['items'] as $it) foreach ($it['warnings'] ?? [] as $w) $left[] = $it['name'] . ': ' . $w;
say(GREEN . BOLD . 'Done.' . OFF . ' Open the hub and check each app.');
if ($left) {
    say(YELLOW . 'Still to check, in Docker → S71-Hub → Edit:' . OFF);
    foreach ($left as $l) say('  - ' . $l);
}
