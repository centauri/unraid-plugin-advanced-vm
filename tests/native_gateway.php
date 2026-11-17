<?php
// SPDX-License-Identifier: GPL-2.0-only
// CLI-only boundary check using private RAM sessions, never a WebGUI login.
if (PHP_SAPI !== 'cli' || empty($argv[1]) || !is_dir($argv[1])) { exit(2); }
session_save_path($argv[1]);
session_id('avmtest'.bin2hex(random_bytes(12)));
session_start();
$_SESSION = ['unraid_login' => time()];
session_write_close();
$_SERVER['REQUEST_METHOD'] = 'GET';
$_GET = ['resource' => 'settings'];
http_response_code(200);
ob_start();
register_shutdown_function(function (): void {
    $response = ob_get_clean();
    $status = http_response_code();
    session_start();
    $_SESSION = [];
    session_destroy();
    echo json_encode(['status' => $status, 'body' => json_decode($response, true)]), "\n";
});
require '/usr/local/emhttp/plugins/unraid-advanced-vm/api.php';
