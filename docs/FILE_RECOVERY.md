# File recovery

The original file browser shipped in beta 2026.11.17n. Beta 2026.11.21a adds the Windows recovery disk workflow below.

## Using the shared browser

Select a completed local backup in central **Backups**, or in **VM → Backups**. Under **Recover individual files**, select its backup disk and choose **Browse backup files**. Choose an available volume, browse directories, then review **Export file to pool** for an ordinary file. Both views retrieve the same durable task and result. An externally stored set must first be retrieved to the local backup repository.

The first access verifies the entire selected disk against the backup manifest. A bounded 32-entry, one-hour RAM cache avoids repeated full reads when the manifest checksum, device, inode, size, modification time and change time still match. A daemon restart discards this cache. Browsing is an explicit task because it starts a temporary VM and may read a large image. Periodic UI refresh only reads task metadata.

Exports use the configured restore directory, in a new private `files-<plan-id>/files/<original-name>` directory. Existing output is never overwritten. The UI provides the path and SHA-256 only after an independent readback of the exported file and durable publication of `complete.json`. Access the pool through your existing administration or share access. The plugin does not automatically expose recovered files through a public download endpoint or copy them into the original guest.

## Supported data and limits

- Standalone RAW and conventional QCOW2 backup artifacts, whole filesystems or ordinary disk partitions. Backing chains, internal snapshots, encryption and unfamiliar QCOW2 features are rejected before QEMU opens the image. The block graph also explicitly disables backing lookup.
- Clean, unencrypted ext4 and NTFS volumes. The helper uses ext4 with `ro,noload` and NTFS3 read-only without a force option. A filesystem requiring journal repair is blocked; restore a separate VM for that workflow.
- Export one ordinary file or choose **Review folder export** beside a directory. Folder export produces a portable PAX TAR containing the selected folder and its descendants. The appliance checks the whole selection before streaming. The archive can contain up to 4,096 entries, with 64 levels below the selected folder and an 8 GiB size limit including headers. A blocked entry fails the entire export. Individual files retain the 8 GiB limit. Directory listings are bounded to 4,096 entries and 2 MiB of protocol data. Unicode names are supported when they form a valid safe path. Unsupported names, symbolic links and special files are blocked, not followed.
- BitLocker, LUKS, ext4 encryption, NTFS EFS, LVM, storage spaces, software RAID, other filesystems, and alternate data streams require separate recovery workflows. No unlock key is requested or stored. Recognizing an encryption signature is not an unlock test.
- Exports preserve content and record the original name, mode and modification time. Host files are private root-owned files. Ownership, ACLs, alternate streams and sparse allocation are not restored. Sparse files consume their logical exported size; free space is checked before streaming and during writes.

## Isolation and dependencies

The plugin includes a static Go `avm-file-helper` executable. It runs only as PID 1 of an expendable, networkless QEMU VM. The host does **not** mount guest filesystems or insert filesystem modules for recovery. No replacement libvirt/QEMU packages, network image download or Docker runtime is used.

The helper reuses the host's SHA-256-verified `/boot/bzimage` and modules matching the running kernel. The boot header must match the active kernel release; an updated boot kernel awaiting restart blocks recovery. Required modules are resolved using read-only `modprobe --show-depends` and decompressed into a bounded RAM initramfs. Module insertion happens inside the helper. Missing dependencies fail closed. This is validated on the owner's Unraid 7.3.4 kernel, not a claim of Unraid 8/Fedora qualification; the existing platform gate remains in place.

Only a pinned, read-only backup descriptor and a private protocol socket are passed to QEMU. There are no NICs, shared folders, QMP/monitor endpoint or graphical console. QEMU enters an empty chroot, drops to UID/GID 65534 and applies seccomp filtering before guest execution. Its own privilege-drop calls must remain allowed by the syscall filter. A host receipt prevents the helper shutting down before the complete export and checksum have arrived.

One helper is allowed at a time. It uses one vCPU, 512 MiB guest memory and bounded transient RAM boot files, separate from the ordinary telemetry buffer budget. At least 1 GiB host `MemAvailable` is required. The helper deadline is 15 minutes; the complete verification workflow is limited to two hours. RAM scratch files are cleaned after normal completion and, under the exclusive inherited lock, after a previous coordinator crash. The host boot kernel is read, never rewritten.

## Failure and recovery

Named browse/export operations use the existing authenticated POST, CSRF, preview revision, idempotency, source retention locks and durable pool journal. No original VM registration or snapshot operation is called. Storage mount and file identities are rechecked before publication and throughout export. An absent pool is never recreated on the host root filesystem.

A new result directory starts with `incomplete.json`, recording the reviewed intent. `complete.json` is the sole completion marker; the initial intent remains as an audit record. Ordinary failures before publication are reported as failed with their reason. A lost coordinator or uncertain publication requires task inspection and acknowledgement. Inspection does not boot another helper or replay the export. Retry creates a new directory; incomplete output is retained and must not be used. Review obsolete result directories before manually removing them; automatic result retention is not included.

QEMU exits when its parent dies. A flock inherited by QEMU prevents a new helper being admitted until the older process has exited, including after coordinator failure. No host restart is required to test this behavior.

## Evidence

The isolated-kernel test creates its own ext4 RAW image and an MBR-partitioned NTFS disk converted to QCOW2. It lists and exports a 1,600,000-byte file from each and compares the exact content digest, interrupts an export, rejects a symlink, recognizes a synthetic BitLocker header and checks source image digests remain unchanged. Additional tests cover traversal, unknown protocol fields, dangerous QCOW2 headers, encrypted/dirty ext4 detection, changed-source cache invalidation, pool publication boundaries and reading reports after restart.

The final native run also killed the helper coordinator with SIGKILL during export, verified the actual QEMU UID, empty effective capabilities, seccomp and chroot, and confirmed a fresh helper could acquire the inherited lock afterward. Both final runs passed after adding a host receipt before guest shutdown. The owned test environments powered down and were removed.

All 104 browser tests passed. Browser tests exercise volume selection, blocked encrypted volumes, reviewed export, automatic task loading and central/per-VM navigation. This is an NTFS filesystem recovery test, not a boot test of Windows, a BitLocker unlock test or qualification of every Windows disk layout.

References: [ext4 read-only and journal behavior](https://docs.kernel.org/admin-guide/ext4.html), [NTFS3 mount options](https://docs.kernel.org/filesystems/ntfs3.html), [QEMU isolation and descriptor options](https://www.qemu.org/docs/master/system/invocation.html).

[Recorded validation](../tests/evidence/file-recovery-2026-11-17n.json) · [Installed n WebGUI checks](../tests/evidence/install-2026-11-17n-webgui.json)

The installed n beta was also exercised against an existing Windows backup on the owner's Unraid 7.3.4 server. Central browsing discovered the NTFS volumes and exported `Windows/win.ini` (92 bytes) to a new private folder on the SSD restore pool. Independent host readback matched the helper checksum. The same completed result appeared in the VM backup view and again on return to central management. The original VM remained stopped; its XML, disk identity/size/timestamps, native snapshot catalogue and plugin settings matched the pre-installation baseline.

## Recover NTFS metadata or a BitLocker file in Windows

1. Open a completed local set in either Backups view and select its disk. Retrieve an external backup first when needed.
2. Choose **Review Windows recovery disk** and inspect the space requirement. **Export verified VHDX** creates a new private disk on the restore pool. The worker compares its virtual sectors with the source backup, then verifies the VHDX checksum by reading the output again.
3. Copy the completed VHDX to a Windows recovery workstation. In Disk Management choose **Attach VHD** and **Read-only**. Unlock BitLocker using your recovery material in Windows. The plugin never receives the BitLocker recovery password.
4. Copy selected files to an NTFS destination. If preserving permissions and named streams matters, use an account with backup and restore privileges and a metadata-aware copy such as `robocopy /COPYALL /B`. Compare the file data, alternate streams and permissions before removing your working copy. Detach the VHDX after recovery.

The disposable Windows acceptance test attached the exported VHDX read-only, confirmed the BitLocker volume was locked, unlocked it, then verified the default stream, a named alternate stream and the original owner, group and DACL reported by Get-Acl both before and after copying. The pass applies to this NTFS layout and copy procedure. The browser's portable TAR export has different metadata semantics.
