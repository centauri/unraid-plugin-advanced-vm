# Backup extension sequence

Status after installing 2026.11.17o: restricted SSH, mounted NAS and S3-compatible external copies and retrieval are implemented. See [NAS and S3 backup copies](NAS_S3_BACKUP_COPIES.md) for verified behavior and limits. Initial isolated ext4/NTFS file recovery is implemented and verified centrally and per VM on the owner's host; see [file recovery](FILE_RECOVERY.md). The installed o release integrates the incremental data plane with durable jobs, both backup views, scheduling and independent full-set reconstruction. Local p adds complete-chain pruning, interrupted cleanup resume and scheduled base rotation. See the [latest guest boot and cold recovery results](BACKUP_QUALIFICATION.md). Synthetic-full consolidation remains open. See [incremental backup status](INCREMENTAL_BACKUPS.md).

## Destination qualification

The selected destinations are a mounted NAS and S3-compatible storage, including UpCloud. Real SMB and an HTTPS S3 simulator passed round-trip and interruption tests in an isolated kernel. Subsequent tests covered an actual Linux NFS server in the simulator and full-set recovery from UpCloud. Additional physical NAS appliances and a physical second host remain to be qualified. Do not treat network mounts as operation-journal pools. External full-copy schedules, S3 full-set retention and optional client-side encryption are implemented.

## File-level recovery

The initial implementation follows the workflow below, using a checksum-verified host kernel and matching modules in a RAM-built helper instead of redistributing a third-party image. Additional filesystems, unlock workflows, recursive export and automatic result retention remain open.

Prefer a separately booted, isolated helper with guest filesystems mounted read-only and a constrained file-list/export protocol. Do not mount untrusted guest filesystems into the Unraid host kernel. Select the set and disk/volume centrally or per VM, browse directories and export selected ordinary files into a new pool directory. Export does not overwrite a running guest or the original backup. Treat unsupported filesystems, encryption, symlinks, sparse files, Unicode names, permission metadata, path traversal and excessive output explicitly.

A QEMU guest-agent route is possible for a separately booted validation copy, but requires a working guest OS and enabled file commands. It is not a replacement for offline recovery from an unbootable or agentless VM. The current built-in agent observations expose hostname, OS and IP data, not a guest filesystem browser.

The helper dependency needs an explicitly versioned, licensed and verified distribution that works without installing a second virtualization stack or Docker runtime on Unraid. libguestfs is not currently available on the owner’s host. Validate Linux and Windows recovery before exposing a generic supported-filesystem claim. BitLocker requires an appropriate unlock procedure; a successful full TPM-bound VM restore does not establish offline file access without a recovery key. Keys must stay out of jobs, logs and telemetry.

Acceptance: boot the helper against backup copies only, recover selected Linux and NTFS files with original content digests, reject an unsupported/encrypted filesystem clearly, kill the helper mid-export and retain only an incomplete result, verify path/identity checks and zero production VM changes. Validate the exact helper image checksum and cleanup of its owned process, mounts and scratch files.

## Incremental sets

The o release implements a separate version 2 contract before writing dependent disk data. Record the exact parent set, checkpoint/bitmap identity, virtual capacity, changed/zero extents and per-artifact checksums. Old code must refuse an unsupported schema. Start with tested QCOW2 active layers; RAW needs a separately validated strategy. Do not infer libvirt checkpoint/snapshot coexistence from version alone.

Capture all writable disks at one backup boundary. A lost checkpoint or inconsistent bitmap must require a new full backup; it must not invalidate a previously completed chain. Reconstruct and independently verify a selected restore point before calling it recoverable. The standalone route reconstructs locally. The manual NAS and S3 routes can also preserve the full dependency chain remotely and reconstruct after local loss. Retention must protect every required ancestor and unresolved operation, with a tested full/synthetic-full consolidation procedure before removing a base.

Acceptance: full plus multiple incrementals with changed data and explicit zeroing, multi-disk points, interrupted capture/publication, guest and coordinator restart, native snapshot coexistence, corrupt/missing parent, unchanged source, exact reconstructed-image comparison and boot validation. Show the chain dependency and storage estimate in both backup views. Preserve existing full-backup and source-retention behavior throughout migration.

References: [libvirt backup XML](https://libvirt.org/formatbackup.html), [libvirt checkpoints](https://libvirt.org/formatcheckpoint.html), [QEMU dirty bitmaps](https://www.qemu.org/docs/master/interop/bitmaps.html), [libguestfs](https://libguestfs.org/guestfs-faq.1.html), [QEMU guest agent file commands](https://www.qemu.org/docs/master/interop/qemu-ga-ref.html#command-guest-file-open).
