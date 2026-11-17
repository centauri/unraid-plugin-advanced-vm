# Beta distribution and Community Applications

## Release 2026.11.17k

The tested Linux amd64 package is published as a GitHub prerelease in
[`centauri/unraid-templates`](https://github.com/centauri/unraid-templates/releases/tag/unraid-advanced-vm-2026.11.17k).
Its SHA-256 is `33e22877576737f0d4349da066512ee64ba0034f5bd835b0b353ad367274e4b7`.
The release contains the runtime package and checksum. Development history and
the editable artwork remain in the private development repository.

The canonical installation and update URL is:

```text
https://raw.githubusercontent.com/centauri/unraid-templates/main/plugins/unraid-advanced-vm/unraid-advanced-vm.plg
```

The installed public manifest retains this `pluginURL`, unlike the cached-only
local development manifest. The native Plugin Manager installed this exact
package on Unraid 7.3.4. Anonymous downloads of the manifest, package, icon,
wrapper, repository profile and license succeeded. The downloaded package
matched the tested checksum. The wrapper, manifest and profile parsed as XML.
These checks verify distribution mechanics, not Community Applications approval.

## CA investigation on 17 November 2026

- The public, active repository includes a root OSI-approved license, a nonempty
  `ca_profile.xml`, and `templates/unraid-advanced-vm.xml`. The wrapper has
  `PluginURL`, `Name`, `Overview`, `Icon`, `Support`, `Project`, `Category`,
  `Beta=true`, and the intended Unraid 7.x version bounds.
- The plugin wrapper and beta f were already public before the afternoon
  catalog build. Beta k was published later, at 19:43:43 Europe/Amsterdam.
- The owner's CA repository page reports `auto_approved`, with the review note
  `Auto-approved for Docker apps (non-duplicated).` It lists only WeatherNode
  and Blink Camera Relay: two visible apps, zero hidden apps, and no notices.
- The host's cached feed timestamp is 17:14:54 Europe/Amsterdam. It contains
  the two Docker apps and no Advanced VM entry. Therefore the missing listing
  is not explained by a local app search or OS-version filter alone.
- Validating the existing repository in the submission wizard returns
  `Repository not already listed: This repository is already enabled in
  Community Applications and does not need to be submitted.` This blocks the
  next Scan step. The existing repository editor exposes only name and URL,
  with no plugin review or rescan action.
- Official documentation says plugin submissions always receive manual review.
  The observed state does not reveal the internal reason this new wrapper was
  omitted. CA submission support needs to check its discovery/review state;
  do not claim it is pending, rejected, or approved without that evidence.

Keep the existing Docker entries and repository registration. Do not create a
duplicate repository or toggle unrelated metadata to force a rescan. No support
message or duplicate submission was sent during these checks.

References: [Submission requirements](https://ca.unraid.net/submit/help),
[plugin wrapper and review](https://ca.unraid.net/submit/help/repository-xml),
[repository profile](https://ca.unraid.net/submit/help/repository-info-xml),
[parser field reference](https://ca.unraid.net/submit/help/xml-field-reference),
[submission support](https://product.unraid.net/b/community-apps-submission-support).

## Publishing subsequent betas

1. Complete the acceptance tests and reproducible package check for the exact
   candidate. Keep immutable versioned package names and checksums.
2. Generate HTTPS metadata with `packaging/release.py`. Review the public diff;
   retain existing Docker templates, repository profile, licenses and notices.
3. Upload only the intended release assets as a draft prerelease. Verify their
   checksums and tag the matching distribution commit.
4. Publish the prerelease, verify anonymous package downloads, and then advance
   the canonical manifest on the distribution repository's default branch.
5. Verify the public wrapper, manifest, image and package, then check native
   installation/update behavior. A successful GitHub release is separate from
   CA discovery, review and catalog publication.
