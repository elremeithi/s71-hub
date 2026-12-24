<?php
// Answers the S71 Panic page (S71Panic.page) by running the s71-panic command.
//
// Unraid lets only signed-in people reach this, and refuses a POST without its CSRF token before
// this file runs. The token is checked here once more, from a field of our own, so another web
// page can't lock or unlock even if that check ever goes away.

ignore_user_abort(true); // an unlock that began is finished, even if the page is closed
set_time_limit(0);
header('Content-Type: application/json');
header('Cache-Control: no-store');

function done($code, $out) {
    http_response_code($code);
    echo json_encode($out, JSON_INVALID_UTF8_SUBSTITUTE);
    exit;
}

$var = @parse_ini_file(getenv('S71P_VAR') ?: '/var/local/emhttp/var.ini') ?: [];
$want = (string)($var['csrf_token'] ?? '');
$got = $_POST['token'] ?? '';
if (($_SERVER['REQUEST_METHOD'] ?? '') !== 'POST' || $want === '' || !is_string($got) || !hash_equals($want, $got)) {
    done(403, ['error' => 'Reload the page: Unraid\'s token is missing or old.']);
}

// Runs the command with exactly these words: no shell in between.
function panic(...$words) {
    $bin = getenv('S71P_BIN') ?: '/usr/local/sbin/s71-panic';
    putenv("S71P_BY=Unraid's web page");
    $p = @proc_open(array_merge([$bin], $words), [0 => ['file', '/dev/null', 'r'], 1 => ['pipe', 'w'], 2 => ['redirect', 1]], $pipes);
    if (!is_resource($p)) done(500, ['error' => "$bin doesn't run. Install the plugin again."]);
    $out = stream_get_contents($pipes[1]);
    fclose($pipes[1]);
    return [proc_close($p), $out];
}
function field($k) {
    $v = $_POST[$k] ?? '';
    return is_string($v) ? $v : '';
}

switch (field('do')) {
    case 'status':
        [, $out] = panic('status', '--json');
        $st = json_decode($out, true);
        if (!is_array($st)) done(500, ['error' => trim($out) ?: 's71-panic gave no answer. Install the plugin again.']);
        [, $out] = panic('settings');
        $st['settings'] = parse_ini_string($out, false, INI_SCANNER_RAW) ?: [];
        done(200, $st);
    case 'lock':
        $for = field('for');
        [, $out] = $for === '' ? panic('lock', '-y') : panic('lock', '-y', '--for', $for);
        done(200, ['text' => $out]);
    case 'unlock':
        [, $out] = field('restore') === '1' ? panic('unlock', '-y', '--restore') : panic('unlock', '-y');
        done(200, ['text' => $out]);
    case 'save':
        $words = ['settings'];
        foreach (['PORT', 'RANGES', 'VPN_PORTS', 'TAILSCALE', 'RELAY'] as $k) $words[] = "$k=" . field($k);
        [$code, $out] = panic(...$words);
        $code === 0 ? done(200, ['text' => trim($out)]) : done(200, ['error' => trim($out)]);
    case 'rules':
        done(200, ['text' => panic('rules')[1]]);
    case 'key':
        done(200, ['text' => panic('key')[1]]);
}
done(400, ['error' => 'The page asked for something unknown.']);
