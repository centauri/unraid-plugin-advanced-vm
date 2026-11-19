# Public beta releases

Keep development commits and tested version tags in the private `centauri/unraid-plugin-advanced-vm` repository. Record the exact package SHA-256 in the acceptance evidence. The public distribution repository is `centauri/unraid-templates`.

The permanent install and update URL is [unraid-advanced-vm.plg](https://raw.githubusercontent.com/centauri/unraid-templates/main/plugins/unraid-advanced-vm/unraid-advanced-vm.plg). Each manifest references a versioned GitHub Release asset in the public repository. Keep previously released packages for hosts that have cached an earlier manifest. Public support uses [GitHub Issues](https://github.com/centauri/unraid-templates/issues).

## Prepare and publish

The editable logo is `web/images/unraid-advanced-vm.svg`. The cube represents a guest VM and the platform beneath it represents the hypervisor on the Unraid host. After changing the vector, export the PNG from the repository root with `inkscape web/images/unraid-advanced-vm.svg --export-width=256 --export-filename=web/images/unraid-advanced-vm.png`. The Settings tile, page titles, Plugin Manager and store listing all use this export.

1. Build the tested tag and compare its package digest with the recorded acceptance digest. Use a new version when the released package changes.
2. Stage the TXZ and checksum in a prerelease named `unraid-advanced-vm-<version>`. Include the corresponding-source distribution material selected for the release.
3. Render the manifest and CA wrapper from the release workspace. For example, with the version and output directory set in the shell:

   ```sh
   repo=https://github.com/centauri/unraid-templates
   raw=https://raw.githubusercontent.com/centauri/unraid-templates/main
   python3 packaging/release.py \
     --version "$version" \
     --package "dist/unraid-advanced-vm-$version-x86_64-1.txz" \
     --base-url "$raw/plugins/unraid-advanced-vm" \
     --package-base-url "$repo/releases/download/unraid-advanced-vm-$version" \
     --project-url "$repo/tree/main/plugins/unraid-advanced-vm" \
     --support-url "$repo/issues" \
     --output "$output_dir"
   ```

4. Publish the prerelease and verify the release asset anonymously. Copy the rendered manifest, PNG logo and user README to `plugins/unraid-advanced-vm/` and the wrapper to `templates/unraid-advanced-vm.xml` in the public repository. Preserve its existing multi-app profile and other templates.
5. Download the manifest at the permanent URL without credentials. Follow its package URL, recompute the digest and compare it with the manifest, release checksum and tested package. Check that the CA wrapper points to this same manifest. Run Validate and Scan when submitting the listing through Community Applications.

## Prepare a source archive locally

Use the release toolchain and the SHA-256 from the distributed manifest. Supply an untracked text file with installation-specific identifiers such as hostnames, tenant names, VM UUIDs and distinctive guest names, one per line.

```sh
python3 packaging/source.py --version "$version" --package-sha256 "$sha256" --private-terms "$terms_file"
```

The exporter reads production files from the version tag, includes the pinned Go module sources and writes a standalone build guide. It checks the extracted ZIP by rebuilding the TXZ and comparing its digest. The ZIP and its checksum appear under `dist/source/` after verification. Review these local artifacts before a separately authorized publication.
