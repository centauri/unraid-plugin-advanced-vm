<?php
// SPDX-License-Identifier: GPL-2.0-only
// Run with the installed development package on Unraid. The session directory
// must be a private RAM directory; this never creates a WebGUI login session.
if (PHP_SAPI !== 'cli' || empty($argv[1]) || !is_dir($argv[1])) { exit(2); }
ob_start();
$docroot = '/usr/local/emhttp';
$_SERVER['DOCUMENT_ROOT'] = $docroot;
$_SERVER['REQUEST_URI'] = '';
$login_locale = '';
require_once "$docroot/webGui/include/Helpers.php";
require_once "$docroot/webGui/include/PageBuilder.php";
// Load native translation functions in English before the isolated session,
// avoiding global locale cache initialization during the CLI contract test.
require_once "$docroot/webGui/include/Translations.php";
require_once "$docroot/plugins/unraid-advanced-vm/include/bootstrap.php";
function verify(bool $ok, string $message): void {
    if (!$ok) { throw new RuntimeException($message); }
}
chdir($docroot);
$site = [];
build_pages('plugins/unraid-advanced-vm/*.page');
verify(count($site) === 2, 'Expected exactly two native pages');
$vmPages = array_column(find_pages('VMs'), 'name');
$settingPages = array_column(find_pages('OtherSettings'), 'name');
verify($vmPages === ['AdvancedVM'], 'VM navigation registration failed');
verify($settingPages === ['AdvancedVMSettings'], 'System Settings registration failed');
session_save_path($argv[1]);
session_id('avmtest'.bin2hex(random_bytes(12)));
$results = [];
foreach (['' => 'Overview', 'nl_NL' => 'Overzicht', 'en_US' => 'Overview', 'zz_ZZ' => 'Overview'] as $selected => $expected) {
    foreach ($site as $page) {
        session_start();
        $_SESSION = ['unraid_login' => time(), 'locale' => $selected];
        session_write_close();
        $language = [];
        verify($page['Markdown'] === 'false', 'Application markup must bypass Markdown');
        ob_start();
        try { eval('?>'.$page['text']); $html = ob_get_contents(); }
        finally { ob_end_clean(); }
        verify(substr_count($html, 'id="avm-root"') === 1, 'Missing or duplicate application root');
        verify(preg_match('/window\.AVM = (.*?);<\/script>/s', $html, $match) === 1, 'Bootstrap JSON missing');
        $boot = json_decode($match[1], true, 512, JSON_THROW_ON_ERROR);
        verify($boot['catalog']['Overview'] === $expected, 'Selected locale or English fallback failed');
        verify(isset($boot['csrf']) && $boot['csrf'] !== '', 'Native CSRF token unavailable');
        verify(($boot['view'] ?? '') === ($page['name'] === 'AdvancedVMSettings' ? 'Settings' : ''), 'Wrong initial application view');
        verify(str_contains($html, \AdvancedVM\asset('app.js')), 'Versioned JavaScript asset missing');
        verify(str_contains($html, \AdvancedVM\asset('app.css')), 'Versioned stylesheet missing');
        $results[] = ['page' => $page['name'], 'locale' => $selected ?: 'default', 'messages' => count($boot['catalog'])];
        unset($boot, $html, $match);
    }
}
session_start();
$_SESSION = [];
session_write_close();
http_response_code(200);
ob_start();
eval('?>'.$site['AdvancedVM']['text']);
$anonymous = ob_get_clean();
verify(http_response_code() === 401 && !str_contains($anonymous, 'window.AVM'), 'Anonymous rendering exposed bootstrap data');
session_start();
session_destroy();
ob_end_clean();
echo json_encode(['nativeMenuRegistration' => true, 'pageRendering' => $results, 'anonymousBootstrapRejected' => true], JSON_PRETTY_PRINT), "\n";
