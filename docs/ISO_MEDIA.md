# ISO media on local pools

Since beta **2026.11.17q**, CD-ROM media selection supports an existing ISO file
on a directly mounted XFS, Btrfs or ZFS pool, and on a genuine ZFS child dataset
inside that pool. For example, `/mnt/data-pool/isos/installer.iso` is valid even
when `data-pool/isos` has its own mount. A read-only pool/dataset is sufficient
because QEMU receives the optical image read-only.

The former media validator reused the writable disk attachment guard. That
guard intentionally requires the pool root mount and incorrectly rejected
separately mounted ZFS share datasets with `select a direct mounted local pool`.
Media now has a dedicated read-only validator. Writable disk attachment,
operation-journal storage and history storage retain their existing rules.

The same media check serves changing a CD-ROM's ISO, adding an optical drive
with media, and creating a VM from installation media. It does not relocate,
rewrite or resize the source ISO. Application modes remain subject to the
selected drive's capabilities and VM state.

## Validation and drift

- Require a clean absolute path without symlinks, a non-empty regular file
  without hard links, and a bounded ISO 9660 primary volume descriptor read.
- Verify the direct local pool root and every intervening mount. Every ZFS
  mount's kernel source must match the pool/dataset path. Missing pools,
  stacked mounts, foreign mounts, boot-device aliases, remote filesystems and
  ZFS snapshot-directory paths are rejected. `/mnt/user` paths remain
  unsupported here: select the direct pool path in the native file picker.
- Record file identity plus pool and dataset mount identities, kernel sources
  and mount options in the review. Recheck before and after application.
  Changed files, disappeared datasets or remounts invalidate the review.
- The ISO stays read-only. QEMU security relabeling can legitimately change
  ctime during insertion, so verification distinguishes content/file identity
  from the permitted post-insertion label change.

## Verification

The isolated Unraid 7.3.4 test kernel creates a private ZFS pool and an `isos`
dataset on a disposable virtual disk. The native media test exercises saved,
live-only and live-and-saved insertion, replacement and ejection, first with a
writable dataset and again with a read-only dataset. Both fixtures retain their
SHA-256 checksums. The production host's requested VirtIO ISO also passes a
separate read-only identity check without opening a libvirt connection.

`TestNativeReadOnlyISOIdentity` additionally proves that the writable pool
guard still rejects the fixture's child dataset. Unit tests cover rejected
aliases, foreign/intervening/stacked mounts, mount replacement, missing pools,
symlinks, hard links, read-only media and direct XFS/Btrfs paths.

See [installation and test evidence](../tests/evidence/iso-dataset-install-2026-11-17.json).
