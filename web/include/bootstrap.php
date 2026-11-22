<?php
// SPDX-License-Identifier: GPL-2.0-only
namespace AdvancedVM;
function authenticated(): bool {
    if (session_status() !== PHP_SESSION_ACTIVE) { session_start(); }
    $ok = isset($_SESSION['unraid_login']);
    session_write_close();
    return $ok;
}
function csrfValid(mixed $given, string $expected): bool {
    return $expected !== '' && is_string($given) && hash_equals($expected, $given);
}
function csrfToken(): string {
    $vars = @parse_ini_file('/var/local/emhttp/var.ini');
    return is_array($vars) ? (string)($vars['csrf_token'] ?? '') : '';
}
function displayLocale(): string {
    $locale = $_SESSION['locale'] ?? '';
    return is_string($locale) && preg_match('/^[a-z]{2}_[A-Z]{2}$/D', $locale)
        ? str_replace('_', '-', $locale) : 'en-US';
}
function catalog(): array {
    global $docroot, $language, $locale;
    $docroot = '/usr/local/emhttp';
    if (!function_exists('parse_lang_file')) { require_once "$docroot/webGui/include/Translations.php"; }
    $locale = $_SESSION['locale'] ?? '';
    $master = parse_lang_file(__DIR__ . '/../locales/en_US.txt');
    if (is_string($locale) && preg_match('/^[a-z]{2}_[A-Z]{2}$/D', $locale)) {
        $file = __DIR__ . '/../locales/' . $locale . '.txt';
        if (is_file($file)) { $language = array_merge($language ?? [], parse_lang_file($file)); }
    }
    $result = [];
    foreach ($master as $key => $source) { $result[$source] = html_entity_decode(\_($source), ENT_QUOTES | ENT_HTML5, 'UTF-8'); }
    return $result;
}
// Reproducible packages retain fixed mtimes. Content hashes invalidate native
// browser caches after an update without writing a cache or touching /boot.
function asset(string $name): string {
    if (!in_array($name, ['app.js', 'app.css'], true)) {
        throw new \InvalidArgumentException('Unknown plugin asset');
    }
    $digest = hash_file('sha256', __DIR__ . '/../assets/' . $name);
    if ($digest === false) { throw new \RuntimeException('Plugin asset unavailable'); }
    return '/plugins/unraid-advanced-vm/assets/' . $name . '?v=' . $digest;
}
function json(mixed $value): string {
    return json_encode($value, JSON_HEX_TAG | JSON_HEX_AMP | JSON_HEX_APOS | JSON_HEX_QUOT | JSON_THROW_ON_ERROR);
}

function viewerURL(mixed $endpoint, string $host): ?string {
    if (!is_array($endpoint) || !preg_match('/^(?:[a-z0-9.-]+|\[[a-f0-9:]+\])(?::[0-9]{1,5})?$/iD', $host)) { return null; }
    $protocol = $endpoint['protocol'] ?? null;
    $port = $endpoint['port'] ?? null;
    if (!in_array($protocol, ['vnc', 'spice'], true) || !is_int($port) || $port < 1 || $port > 65535) { return null; }
    $path = '/wsproxy/' . $port . '/';
    $params = ['autoconnect' => 'true', 'host' => $host];
    if ($protocol === 'vnc') {
        $params += ['resize' => 'scale', 'port' => '', 'path' => $path];
    } else {
        // The native SPICE viewer renders its optional vmname as HTML. Its host fallback is sufficient.
        $params['port'] = $path;
    }
    return '/plugins/dynamix.vm.manager/' . $protocol . '.html?' . http_build_query($params, '', '&', PHP_QUERY_RFC3986);
}

function consolePreferences(): array {
    $config = @parse_ini_file('/boot/config/domain.cfg', false, INI_SCANNER_RAW) ?: [];
    $mode = $config['CONSOLE'] ?? 'web';
    return ['browser' => in_array($mode, ['web','both'], true),
            'remote' => in_array($mode, ['remote','both'], true),
            'rdp' => ($config['RDPOPT'] ?? 'no') === 'yes'];
}
