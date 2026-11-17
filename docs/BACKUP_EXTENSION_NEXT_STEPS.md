# Backup extension sequence

Status after the local 2026.11.17l candidate: plugin-to-plugin external copying is implemented and tested. Generic NAS/cloud destinations, file-level recovery and incremental sets are not implemented. Existing backups remain independent full sets.

## Destination adapters

The owner has no second physical Unraid host for validation. The implemented receiver was tested through a separate SSH endpoint on disposable pool storage. Confirm the intended real destination (NAS share, SSH server or cloud) before implementing its adapter. Every adapter must preserve incomplete/completed publication, independent checksum verification, source retention protection, immutable identities and explicit interruption recovery. Do not treat an SMB/NFS mount as a valid local journal pool or silently fall back to a root-directory path when a share disappears.

## File-level recovery

Prefer a separately booted, isolated helper with guest filesystems mounted read-only and a constrained file-list/export protocol. Do not mount untrusted guest filesystems into the Unraid host kernel. Select the set and disk/volume centrally or per VM, browse directories and export selected ordinary files into a new pool directory. Export does not overwrite a running guest or the original backup. Treat unsupported filesystems, encryption, symlinks, sparse files, Unicode names, permission metadata, path traversal and excessive output explicitly.

A QEMU guest-agent route is possible for a separately booted validation copy, but requires a working guest OS and enabled file commands. It is not a replacement for offline recovery from an unbootable or agentless VM. The current built-in agent observations expose hostname, OS and IP data, not a guest filesystem browser.

The helper dependency needs an explicitly versioned, licensed and verified distribution that works without installing a second virtualization stack or Docker runtime on Unraid. libguestfs is not currently available on the owner’s host. Validate Linux and Windows recovery before exposing a generic supported-filesystem claim. BitLocker requires an appropriate unlock procedure; a successful full TPM-bound VM restore does not establish offline file access without a recovery key. Keys must stay out of jobs, logs and telemetry.

Acceptance: boot the helper against backup copies only, recover selected Linux and NTFS files with original content digests, reject an unsupported/encrypted filesystem clearly, kill the helper mid-export and retain only an incomplete result, verify path/identity checks and zero production VM changes. Validate the exact helper image checksum and cleanup of its owned process, mounts and scratch files.

## Incremental sets

Introduce a new manifest contract before writing dependent disk data. Record the exact parent set, checkpoint/bitmap identity, virtual capacity, changed/zero extents and per-artifact checksums. Old code must refuse an unsupported schema. Start with tested QCOW2 active layers; RAW needs a separately validated strategy. Do not infer libvirt checkpoint/snapshot coexistence from version alone.

Capture all writable disks at one backup boundary. A lost checkpoint or inconsistent bitmap must require a new full backup; it must not invalidate a previously completed chain. Reconstruct and independently verify a selected restore point before calling it recoverable. External copies must include and verify all referenced ancestors before publishing a dependent child. Retention must protect every required ancestor and unresolved operation, with a tested full/synthetic-full consolidation procedure before removing a base.

Acceptance: full plus multiple incrementals with changed data and explicit zeroing, multi-disk points, interrupted capture/publication, guest and coordinator restart, native snapshot coexistence, corrupt/missing parent, unchanged source, exact reconstructed-image comparison and boot validation. Show the chain dependency and storage estimate in both backup views. Preserve existing full-backup and source-retention behavior throughout migration.

References: [libvirt backup XML](https://libvirt.org/formatbackup.html), [libvirt checkpoints](https://libvirt.org/formatcheckpoint.html), [QEMU dirty bitmaps](https://www.qemu.org/docs/master/interop/bitmaps.html), [libguestfs](https://libguestfs.org/guestfs-faq.1.html), [QEMU guest agent file commands](https://www.qemu.org/docs/master/interop/qemu-ga-ref.html#command-guest-file-open).
