<?php
// SPDX-License-Identifier: GPL-2.0-only
require_once __DIR__ . '/include/bootstrap.php';
header('Content-Type: application/json');
header('Cache-Control: no-store');
header('X-Content-Type-Options: nosniff');
function fail(int $status, string $message): never {
    http_response_code($status); echo json_encode(['error' => $message]); exit;
}
if (!\AdvancedVM\authenticated()) { fail(401, 'Authentication required'); }
$method = $_SERVER['REQUEST_METHOD'] ?? '';
if ($method !== 'GET' && $method !== 'POST') { fail(405, 'Method not allowed'); }
$body = null;
$url = 'http://localhost/v1';
if ($method === 'POST') {
    $token = \AdvancedVM\csrfToken();
    // Native local_prepend.php removes both standard token inputs after validation.
    // Check our independently transported copy with the current server-side token.
    $given = $_SERVER['HTTP_X_ADVANCED_VM_CSRF'] ?? ($_POST['csrf_token'] ?? null);
    if (!\AdvancedVM\csrfValid($given, $token)) { fail(403, 'Invalid CSRF token'); }
    if (isset($_GET['resource'])) {
        if (!in_array($_GET['resource'], ['disk-device', 'backup-target-test'], true)) { fail(404, 'Unknown resource'); }
        $url .= '/' . $_GET['resource'];
    }
    $body = $_POST['payload'] ?? null;
    if (!is_string($body) || strlen($body) > 262144) { fail(400, 'Invalid request'); }
} else {
    $resource = $_GET['resource'] ?? '';
    if (!is_string($resource) || !in_array($resource, ['cloud-retention','cloud-progress','backup-files','external-backups','external-chains','backup-targets','protection-evidence','status','hosts','host-pairing','settings','settings-storage','disk-pools','resource-overview','maintenance','vm-ids','vms','tasks','task-history','metrics','overview-metrics','metric-range','history-status','guest-details','history','logs','diagnostics','hardware','usb','networks','disk-growth','guest-capacity','console','snapshots','backups','templates','transfers','schedules'], true)) { fail(404, 'Unknown resource'); }
    $url .= '?resource=' . rawurlencode($resource);
    if ($resource === 'cloud-progress' || $resource === 'metric-range' || $resource === 'guest-details' || $resource === 'disk-growth' || $resource === 'guest-capacity' || $resource === 'console' || $resource === 'snapshots' || (in_array($resource, ['cloud-retention','external-backups','external-chains','backups','tasks','task-history'], true) && isset($_GET['vmId']))) {
        $id = $_GET['vmId'] ?? '';
        if (!is_string($id) || !preg_match('/^[a-fA-F0-9]{8}(?:-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12}$/D', $id)) { fail(400, 'Invalid VM identity'); }
        $url .= '&vmId=' . rawurlencode($id);
    }
    if ($resource === 'backup-files') {
        $id = $_GET['taskId'] ?? '';
        if (!is_string($id) || !preg_match('/^[a-f0-9]{32}$/D', $id)) { fail(400, 'Invalid recovery task'); }
        $url .= '&taskId=' . $id;
    }
    if ($resource === 'cloud-retention' && isset($_GET['keep'])) {
        $keep = $_GET['keep'];
        if (!is_string($keep) || !preg_match('/^(?:0|[1-9][0-9]?|100)$/D', $keep)) { fail(400, 'Invalid retention limit'); }
        $url .= '&keep=' . $keep;
    }
    if ($resource === 'external-backups' || $resource === 'external-chains' || $resource === 'cloud-retention') {
        $params = ['targetId' => true, 'after' => false];
        if ($resource !== 'cloud-retention') $params['setId'] = false;
        foreach ($params as $key => $required) {
            if (!isset($_GET[$key]) && !$required) continue;
            $value = $_GET[$key] ?? '';
            if (!is_string($value) || !preg_match('/^[a-f0-9]{32}$/D', $value)) { fail(400, 'Invalid external backup query'); }
            $url .= '&' . $key . '=' . rawurlencode($value);
        }
    }
    if ($resource === 'console') {
        $view = $_GET['view'] ?? 'browser';
        $options = \AdvancedVM\consolePreferences();
        if (!is_string($view) || ($view !== 'webui' && empty($options[$view]))) { fail(409, 'Console method unavailable'); }
        $url .= '&view=' . rawurlencode($view);
    }
    if ($resource === 'task-history') {
        foreach (['before' => '/^[1-9][0-9]{0,18}$/D', 'taskId' => '/^[a-fA-F0-9]{32}$/D'] as $key => $pattern) {
            if (!isset($_GET[$key])) continue;
            if (!is_string($_GET[$key]) || !preg_match($pattern, $_GET[$key])) { fail(400, 'Invalid task history query'); }
            $url .= '&' . $key . '=' . rawurlencode($_GET[$key]);
        }
    }
    if ($resource === 'disk-growth') {
        $target = $_GET['target'] ?? '';
        if (!is_string($target) || !preg_match('/^[a-zA-Z0-9_.-]{1,128}$/D', $target)) { fail(400, 'Invalid disk target'); }
        $url .= '&target=' . rawurlencode($target);
    }
    if ($resource === 'metric-range') {
        $window = $_GET['window'] ?? '';
        $source = $_GET['source'] ?? 'all';
        if (!in_array($window, ['1h','24h','7d'], true) || !in_array($source, ['all','tail'], true)) { fail(400, 'Invalid metric range'); }
        $url .= '&window=' . $window . '&source=' . $source;
    }
    if ($resource === 'history') {
        foreach (['vmId' => 36, 'before' => 40] as $parameter => $limit) {
            $value = $_GET[$parameter] ?? '';
            if (!is_string($value) || strlen($value) > $limit) { fail(400, 'Invalid history query'); }
            $url .= '&' . $parameter . '=' . rawurlencode($value);
        }
    }
}
$curl = curl_init($url);
curl_setopt_array($curl, [CURLOPT_UNIX_SOCKET_PATH => '/run/unraid-advanced-vm/api.sock', CURLOPT_RETURNTRANSFER => true, CURLOPT_CONNECTTIMEOUT => 2, CURLOPT_TIMEOUT => ($method === 'GET' && $resource === 'cloud-retention' ? 180 : 35), CURLOPT_FOLLOWLOCATION => false, CURLOPT_PROXY => '', CURLOPT_HTTPHEADER => ['Content-Type: application/json']]);
if ($method === 'POST') { curl_setopt($curl, CURLOPT_POST, true); curl_setopt($curl, CURLOPT_POSTFIELDS, $body); }
$response = curl_exec($curl); $status = curl_getinfo($curl, CURLINFO_RESPONSE_CODE); unset($curl);
if ($response === false || $status === 0) {
    if (is_file('/run/unraid-advanced-vm/service-failure')) {
        fail(503, 'Advanced VM service stopped after repeated failures. Review the startup log before restarting.');
    }
    fail(503, 'Advanced VM service is unavailable');
}
if ($method === 'GET' && $resource === 'console' && $status === 200) {
    $endpoint = json_decode($response, true);
    if ($view === 'remote' || $view === 'rdp') {
        if ($view === 'rdp') {
            $ip = $endpoint['ip'] ?? '';
            if (!filter_var($ip, FILTER_VALIDATE_IP)) { fail(409, 'Guest IP address unavailable'); }
            $address = str_contains($ip, ':') ? '[' . $ip . ']' : $ip;
            $file = "full address:s:$address\r\n";
            $extension = 'rdp';
        } else {
            $server = $_SERVER['HTTP_HOST'] ?? '';
            if (\AdvancedVM\viewerURL($endpoint, $server) === null) { fail(409, 'Remote Viewer unavailable'); }
            $host = parse_url('http://' . $server, PHP_URL_HOST);
            $file = "[virt-viewer]\ntype={$endpoint['protocol']}\nhost=$host\nport={$endpoint['port']}\ndelete-this-file=1\n";
            $extension = 'vv';
        }
        header('Content-Type: application/octet-stream');
        header('Content-Disposition: attachment; filename="vm-' . $id . '.' . $extension . '"');
        echo $file;
        exit;
    }
    if ($view === 'webui') {
        $guest = $endpoint['url'] ?? '';
        if (!is_string($guest) || !preg_match('~^https?://~i', $guest) || preg_match('/[\x00-\x20\x7f]/', $guest)) { fail(409, 'Invalid guest WebUI address'); }
        header('Referrer-Policy: no-referrer');
        header('Location: ' . $guest, true, 302);
        exit;
    }
    $url = \AdvancedVM\viewerURL($endpoint, $_SERVER['HTTP_HOST'] ?? '');
    if ($url === null) { fail(409, 'Native console is unavailable'); }
    header('Location: ' . $url, true, 302);
    exit;
}
http_response_code($status); echo $response;
