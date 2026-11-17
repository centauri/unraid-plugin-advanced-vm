# Internationalization

Status: implemented plugin-owned catalogs and native translation bootstrap, researched on 2026-11-14. English/Dutch/fallback presentation is tested in the browser fixture and in native PHP page contracts on Unraid 7.3.4 (151 messages on each page). Actual browser language switching and theme layout remain host acceptance gates.

## Product policy

English is the canonical product language and fallback. Write all original labels, help, validation messages, notifications, documentation, and diagnostics in English. Keep the owner's current Dutch discussion separate from product language.

Use Unraid's selected WebGUI language when a translation is available. Respect the native switch back to English. Do not silently change the user's global language. English must remain usable without an additional language package or network connection.

A separate per-plugin language override is not assumed necessary: first integrate with Unraid's native selection. If an override is later added, it must be scoped to this plugin and must not mutate the shared Unraid session locale. At least English and a Dutch translation are intended for initial localization validation; other languages can be contributed subsequently.

## Verified native support

Unraid documents plugin translation support and asks authors to use native language facilities, provide an English master, and enable community contributions. Missing translations can leave plugin text in English. [Official documentation](https://docs.unraid.net/unraid-os/using-unraid-to/customize-your-experience/multi-language-support/)

The inspected WebGUI translation implementation includes PHP `_()`, template `_(...)_` parsing, `parse_plugin()` for plugin-specific catalogs, and JavaScript translation generation. The current PHP implementation returns the original text for missing keys. Translation data and generated caches are resolved through WebGUI language paths; they must not introduce runtime writes to the boot device. [Inspected source](https://github.com/unraid/webgui/blob/99e39027fbd50cf8c3768da0464bdd8de754a7f7/emhttp/plugins/dynamix/include/Translations.php)

That source inspection does not establish behavior on every Unraid release. Before choosing catalog installation paths and loading rules, verify the supported releases and language-package update behavior. Do not overwrite shared Unraid catalogs or rely on a language pack containing strings for this new plugin.

## Implementation requirements

1. Route every user-facing message through the translation layer, including JavaScript dialogs, asynchronous task results, empty states, table headings, and help text.
2. Maintain an English master catalog and contribution instructions. Keep translations separate from VM operations and stable data identifiers.
3. Use complete sentences with placeholders, rather than concatenating translated fragments. Validate placeholder compatibility and plural handling.
4. Preserve English diagnostic messages and stable event/error codes in stored logs. Translate presentation in the interface; do not translate machine-readable status, identifiers, API fields, or VM XML.
5. Keep UUIDs, VM names, image paths, user-entered names, and external command output as data. Do not use these values as translation keys.
6. Escape translated values for their output context. Encode values embedded in JavaScript as JSON; never interpolate translated text into executable JavaScript or shell code.
7. Package required text and assets locally. No runtime translation service, external translation API, analytics call, or automatic content upload.
8. Include version-aware invalidation for plugin-owned translation caches. Do not rewrite caches on every page view or use the boot device as a cache destination.
9. Keep native language selection and English fallback functional in both server-rendered pages and dynamic components.

## Validation

- English-only host: every screen, notification, and error remains understandable.
- Dutch host: translated static and dynamic text, placeholder ordering, and native English switching work.
- Partial catalog: only missing entries fall back to English; no blank labels or broken actions.
- Long translations and non-Latin text: navigation, tables, dialogs, and accessibility labels remain usable.
- User-provided names containing quotes or HTML characters remain inert text in every locale.
- Language change and plugin update invalidate the correct caches without changing global settings or causing recurring boot-device writes.
- Confirm translation coverage separately from feature support; an English fallback must never imply that an unsupported VM operation is available.

## Current implementation

Run `npm run locales` after changing source messages and update `web/locales/nl_NL.txt`. Run `npm run check:locales` in CI. Catalog keys follow the inspected native punctuation normalization. `web/include/bootstrap.php` uses the native `parse_lang_file()` and `_()` functions, merges the selected plugin catalog only into request-local language data and JSON-encodes translations for TypeScript. No shared catalog is overwritten and there is no plugin translation cache to flush to boot storage.

The catalogs currently contain complete static message translations. Backend diagnostic/validation strings remain English. Full translated presentation of every backend error, plural and placeholder validation remains work for phase 2. User names, disk paths and group names are rendered as data and never passed through translation lookup.

## Complete native catalog check (2026-11-14)

The current catalog contains 236 messages. Native PHP on Unraid 7.3.4 returned every expected value for default English, explicit English, Dutch and an unknown-locale fallback. The check compared complete maps, rather than only counts or sample labels. No shared catalogs or global locale settings were changed.

Native catalog keys use INI syntax. Semicolons in keys can turn the remainder into a comment even though values are quoted by the native parser. Use separate sentences in the source message. The locale build rejects semicolons, equals signs and line breaks in generated keys before packaging. Translated values still follow the native quoting behavior. Actual browser locale switching remains a separate acceptance gate.
