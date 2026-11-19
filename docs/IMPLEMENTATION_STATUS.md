# Implementation status

Local beta `2026.11.18g` adds inline destination setup and testing to the copy scheduler and three independent protection dates per VM. See the [operator guide](NAS_S3_BACKUP_COPIES.md) and [simulated-host acceptance record](../tests/evidence/planner-protection-2026-11-18g.json).

Installed beta `2026.11.18f` adds stopped-VM UEFI/TPM preparation, fixed NUMA and host placement, complete GPU/audio group assignment, automatic external backup copies, recursive folder export, incremental chain verification and a compact VM overview. Fedora runtime detection has a separate container test. Native Unraid 8 requires its plugin SDK and a test image. See the [acceptance record](../tests/evidence/platform-and-protection-2026-11-18f.json) and [remaining scope](REMAINING_SCOPE.md). The production WebGUI showed the compact overview, hardware guards and matching central and per-VM external copy forms for both protected VMs. No destination was configured. VM definitions, running instance IDs, the Windows snapshot, storage metadata, settings and task IDs matched the pre-installation baseline. [Installation and WebGUI verification](../tests/evidence/install-2026-11-18f-webgui.json).

Previous beta `2026.11.18e`. The authenticated Unraid 7.3.4 WebGUI showed the virtio queue requirement and buffered Btrfs disk I/O alternatives. Comparison before and after installation covered the daemon and assets, every active/saved VM definition, running instance IDs, the protected Windows snapshot and disk metadata, settings and task IDs. The earlier isolated Q35 Windows I/O-thread qualification is recorded in [Windows hardware acceptance](WINDOWS_HARDWARE_ACCEPTANCE.md).

Previous beta `2026.11.18b`. Power actions now stay on the current VM tab, with direct start/graceful shutdown/resume and compact confirmation for restart, pause and dependency startup. The isolated Unraid guest passes real ACPI power cycles, idempotency and stale-plan rejection. An uncooperative guest remains running with the same instance after restart timeout. The WebGUI confirmation was inspected and cancelled, without submitting production VM operations. Protected PLSNL 01 MPOS state and snapshot remain unchanged. See [power controls](POWER_CONTROLS.md) and [evidence](../tests/evidence/direct-power-install-2026-11-18.json).

Previous beta `2026.11.18a`. Direct ISO loading and the eject icon replace the separate media review forms, with inline task status and capability-aware live/saved modes. All 117 browser tests pass. The owner’s WebGUI shows the active VirtIO ISO and live-only controls without submitting any VM mutation. See [media controls](OPTICAL_MEDIA.md) and [installation evidence](../tests/evidence/direct-media-install-2026-11-18.json). Requested beta `2026.11.17p` was installed and its central/per-VM retention policy and round-trip navigation verified without saving settings or submitting cleanup. Correction q adds read-only ISO support for local ZFS child datasets. The owner's exact VirtIO ISO passed both native read-only inspection and an authenticated WebGUI review, without applying it. Protected VM XML, snapshot catalogue, disk identities, settings and task inventory remain unchanged. See [chain retention](INCREMENTAL_RETENTION.md) and [ISO media](ISO_MEDIA.md). See [incremental backups](INCREMENTAL_BACKUPS.md) for validation and limits. The simulated Unraid 7.3.4 host exercises the package, SATA/SCSI editing, guest boot reporting and restore workflows. Isolated 7.2.8 and 7.4.0 installations cover the native plugin lifecycle and VM inventory. The full authenticated WebGUI and array lifecycle on those two versions remain release gates. See [compatibility](COMPATIBILITY.md).

The ordered single-host release gates and their exit tests are in [First stable single-host release](STABLE_RELEASE_READINESS.md).

## Working implementation

| Area | Implemented and checked |
|---|---|
| Offline host relocation | Staged full copy, preserved VM identity, checked source fencing, stopped destination registration and inspected recovery. [Acceptance and recovery](OFFLINE_RELOCATION.md) |
| Host overview | Local and remote read-only inventory, pinned Ed25519 SSH connections, dedicated restricted pairing, per-host errors and duplicate-host detection. [Setup](HOSTS.md) |
| Live expansion and relocation | Per-VM reservations, reviewed live vCPU/DIMM hot-add with guest-agent readback and live RAW/QCOW2 relocation to RAW. Verified cross-pool moves in both directions, Windows 10 IoT guest-visible DIMM growth, interrupted mirror cancellation and saved path repair on Unraid 7.3.4. [Operator guide](HOTPLUG_RELOCATION.md) |
| VM transfers | Reviewed stopped export, independent RAW/QCOW2/VMDK/VHDX and limited OVF import, manifest checks, isolated registration and verified portable-set round trips. [Operator guide](TRANSFERS.md) |
| Native integration | PHP pages, native sessions/CSRF/translations, local TypeScript assets, root-only Unix socket and bounded service supervision. Manual install/reinstall/remove and native PHP contracts passed earlier; a cached-package-only native `.plg` is now available. |
| Organization/UI | Groups, tags, search, favorites, separate per-VM hardware/storage/network/snapshot/backup/activity views and grouped global settings. |
| Runtime/storage | Bounded RAM logging/metrics, independent disable switches, expiring debug, optional pool history, explicit changed-only boot settings, mounted private pool guards and durable operation journal. No external usage telemetry. |
| Jobs/recovery | Reviewed immutable operations, stable idempotency keys, resource locks, meaningful durable checkpoints, partial/uncertain states and explicit inspection/acknowledgement. No blind replay after restart. |
| VM resources | CPU pinning/quota, disk I/O and NIC bandwidth/link adapters, balloon targets, capability-aware disk growth, reviewed VirtIO NIC/disk attachment/removal. Saved NIC and RAW/QCOW2 disk cycles passed natively. Simulated Linux guests passed live disk add/remove, fixed-slot next-start changes and unacknowledged unplug. Windows 10 build 19044 passed live RAW/QCOW2 add, disconnect, reconnect and disconnect with matching guest SHA-256 and disk identity. |
| Hardware/snapshots | Read-only CPU/PCI/IOMMU inventory and native/libvirt snapshot timeline, unknown-format visibility, dependency allocation and chain ownership inspection. Multi-level disk-only creation, interior commits, final-point pivot and verified unlink passed on isolated native guests. |
| Snapshot restore | Reviewed offline restore to any supported owned point, all-disk comparison and a named pre-restore checkpoint. Interrupted jobs can reconcile verified registration or close retained staging. |
| Notifications | Independent opt-in for protection task outcomes and skipped schedules, with bounded RAM buffering and a native storage check. |
| Backup | Full backups of supported file-backed RAW/QCOW2 VMs with explicit per-VM permission for graceful shutdown and restart of a previously running instance, flattened standalone RAW output, unchanged configuration and supported UEFI/NVRAM/swtpm 2.0 capture. SHA-256 readback and durable completion marker. Live multi-disk pulls support crash or guest-filesystem consistency. Linux barrier and thaw recovery passed. |
| Backup and snapshot schedules | Per-VM timezone/weekday definitions, claim-before-submit pool journal, restart reconciliation without replay, missed-run skipping and explicit activity view. |
| Retention | Opt-in keep count per VM, applied to eligible manual and scheduled backups within each capture mode after verified publication. Legacy sets and restore-held sources remain protected. See [backup retention](RETENTION.md). |
| Media and console | Direct optical-media controls with internal plan validation, durable tasks and independent scope readback and a fresh authenticated native console resolver. See [optical media and consoles](OPTICAL_MEDIA.md). |
| File recovery | Read-only isolated ext4/NTFS browsing and single-file export from verified full backups, shared centrally and per VM. Existing Windows backup file export passed on the owner's host. [Limits and evidence](FILE_RECOVERY.md). |
| Integrity | Durable background integrity checks also work when VM mutations are disabled and the original VM no longer exists. |
| Restore | Verified independent staging, isolated definition with a fresh UUID, or original UUID and name with supported network mappings. Replacement preserves the previous XML and data. Both workflows leave the guest stopped with native autostart disabled. |
| Provisioning | Verified generalized BIOS templates, full independent instances, fresh UUIDs and MACs, optional local NoCloud seed and disconnected links. |
| Startup | Per-VM dependency graph, finite agent/running/TCP/HTTP readiness, reviewed manual starts and opt-in native array-start integration. |

## Native protection evidence

A UEFI Linux guest recovered its EFI variable and TPM-sealed random payload from a restored full backup. Independent template deployments and the readiness failure/success paths ran in a separate embedded libvirt driver on the same host. [Provisioning and TPM evidence](../tests/evidence/native-uefi-tpm-provisioning-2026-11-15g.json)

A Linux guest booted successfully from an older managed checkpoint and then again from the generated pre-restore point. A two-disk guest exercised interrupted restore recovery and isolated recovery of a live BIOS backup. [Snapshot restore evidence](../tests/evidence/native-snapshot-restore-2026-11-15f.json)

Four scheduled occurrences in an isolated Linux guest with retention set to two preserved the third and fourth disk states and the later live guest data. A mixed RAW/QCOW2 test verified the recovery block after an interrupted two-disk rotation. [Snapshot rotation evidence](../tests/evidence/native-snapshot-rotation-2026-11-15e.json)

A real 30 GiB Windows test VM with a QCOW2/RAW backing chain was backed up to the data pool. The output matched the original logical disk in an independent `qemu-img compare`. Configuration, 131072-byte NVRAM and 1966080-byte firmware were included.

Recovery staging to the SSD pool passed checksums/readback, followed by an independent comparison against the backup. The isolated definition was registered under a fresh UUID with zero network interfaces and native autostart disabled. A controlled boot of that recovery copy reached a responding guest agent reporting Microsoft Windows 10, build 19044. A normal guest-agent shutdown completed. The original VM stayed stopped with byte-identical saved XML; all other existing domain states were unchanged.

This validates this test configuration and backup point, not general Windows/TPM/application recovery or every Unraid release. The recovered VM and files are retained. Its disk/NVRAM changed naturally during the boot test; the old staging-ready marker must not be treated as a fresh checksum claim. The isolated restore workflow now includes an agent-based boot test. Original-identity validation and application-specific checks remain separate tasks.

## Deliberate boundaries

- A full capture requires a verified stop. Per-VM consent can authorize graceful shutdown for a full backup. Live sets cover disks and saved configuration. Supported BIOS live sets can be staged as isolated VMs. Encrypted TPM storage and external secret recovery remain open.
- Restoring the original UUID is supported for eligible stopped-full sets. Supported network mappings are available. Physical hardware remapping and broader original-identity boot validation remain open. Defining staged recovery requires its original backup manifest. [Procedure and evidence](BACKUPS.md#restore-the-original-vm-uuid)
- Shared writable images, unsupported storage dependencies and unknown schema variants are refused. Native VM Manager does not share locks; pre/post checks detect observed drift, not an atomic host-wide transaction.
- A fully stopped VM can use guarded offline image growth for standalone RAW and QCOW2 disks. [Offline growth](OPERATIONS.md#grow-a-disk-while-the-vm-is-off)
- Live disk growth remains unavailable when `virsh blockresize --extend` is missing, including this libvirt 12.2 host. The plugin never removes the grow-only guard or resizes an active image with qemu-img.
- Development packages can use a local cached `.plg`; public beta metadata has a canonical update URL. CA discovery and the remaining public release gates are tracked in [publication](PUBLICATION.md).

## Historical roadmap checklist

The table below is an earlier checkpoint. Use [remaining scope](REMAINING_SCOPE.md) and [stable release readiness](STABLE_RELEASE_READINESS.md) for current implementation gaps and qualification gates. Completed device workflows are not new implementation tasks, and no new twelve- or twenty-four-hour run is scheduled.

| Phase | Remaining work |
|---|---|
| 0–1 | Additional release lines/fixtures, real authenticated browser/theme coverage, full/read-only/replaced mount tests, actual reboot/array lifecycle under a maintenance window and public update lifecycle. |
| 2 | 24-hour zero-boot-write measurement, native 100-VM/multi-tab stress, broader graphs and interactive console coverage on additional releases. Tasks and VM Activity can page through retained journal records. |
| 3 | Running-guest disk/NIC/resource acceptance, network backend changes, USB integration and guest optical compatibility, CPU priority and remaining device editors. |
| 4 | Encrypted TPM backend or external secret dependencies, broader snapshot/guest coverage and native channel delivery tests. A Windows 10 BitLocker original-UUID restore passed with a directory-backed software TPM. [Windows BitLocker restore evidence](../tests/evidence/simulated-windows-bitlocker-2026-11-15p.json) |
| 5 | Additional distributions beyond the tested Debian 12.15 first boot, broader appliance/firmware mappings, additional template hardware, native array cycling and broader readiness coverage. |
| 6–7 | Additional guest and release coverage for CPU/DIMM hotplug and disk relocation, guarded memory snapshots, offline relocation across two physical hosts. |

The original Dutch design notes and approved build plan remain requirements. Earlier detailed foundation evidence is preserved in `history/IMPLEMENTATION_STATUS-2026-11-15-before-protection.md`. See HOST_TESTS.md for bounded evidence; passing local tests or one native VM does not close the complete release gate.

## File recovery candidate

The local 2026.11.17n candidate adds isolated ext4/NTFS file browsing and export for standalone RAW/QCOW2 backup images. It uses the selected restore pool and preserves source VMs and snapshots. [Scope, isolation and evidence](FILE_RECOVERY.md). Version 2026.11.17m was installed on the owner’s host and its central/per-VM external-copy screens were checked; no external destination is configured there.
