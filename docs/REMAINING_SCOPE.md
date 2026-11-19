# Remaining scope after the hardware expansion

Assessment: 18 November 2026, installed beta 2026.11.18f. This is a scope and qualification record, not a claim that every domain XML field is editable or every guest combination is supported.

## Implemented within a supported profile

The plugin provides native inventory and organization; grouped hardware, storage and network editors; power/media/console controls; live and saved resource operations; prepared CPU/DIMM/PCIe capacity; full/live/incremental disk protection; snapshot creation/rotation/restore; original-UUID stopped-backup recovery; central and per-VM schedules, retention and external copies; initial file recovery; templates, cloud-init, image transfers, startup dependencies; multi-host inventory and offline relocation. Each feature has narrower storage, guest and recovery conditions documented in its operator guide.

The 2026.11.18d hardware expansion adds bounded CPU/topology/feature, memory-backing, disk-tuning, NIC identity/queue, metadata, display/input, timer/watchdog and standalone USB-controller editors. I/O-thread add/remove/tuning and lifecycle policies support independent live and saved scopes. Installation and read-only WebGUI acceptance on the owner's 7.3.4 host passed without submitting VM operations. See [hardware details](HARDWARE.md).

The Windows acceptance run found two additional profile issues: queues on the generic `virtio-net` model and direct I/O on a checksummed Btrfs image. Installed beta e adds preflight guards. The native WebGUI displayed both guards on the owner’s host. See [the acceptance record](WINDOWS_HARDWARE_ACCEPTANCE.md). These are separate from the remaining feature scope.

## Functionality still missing

| Area | Remaining implementation |
|---|---|
| Firmware and hardware conversion | Beta f adds fresh UEFI and TPM profiles, TPM interface changes, fixed NUMA layout and host placement, and complete GPU/audio group assignment. Remaining work includes existing NVRAM/key migration, advanced huge-page and mixed PCI/USB layouts, non-GPU PCI assignment and physical passthrough qualification. These require dedicated ownership/recovery and topology handling. |
| Additional hardware editing | Host-populated CPU-model/machine choices, broader virtual display/audio device creation and backends, verified live watchdog changes. Current model/MAC/queue/cache/backing edits use saved configuration; they must not be advertised as live changes. |
| Advanced memory | Guarded RAM-state snapshots and additional memory-device profiles such as virtio-mem. CPU/memory removal is not part of the current hot-add workflow. |
| Off-site backups | Beta f schedules the latest completed standalone backup per VM. Remote retention, client-side encryption and direct dependent-chain transfers remain open. |
| Incremental protection | Beta f adds independent whole-chain integrity verification. Synthetic-full consolidation and broader backing/storage profiles remain open. Full reconstruction exists, but is not in-place consolidation. The current disk-only points do not synchronize NVRAM/TPM state. |
| File recovery | Beta f adds bounded recursive folder export. Additional filesystems, encrypted-volume unlock and complete ACL/stream/sparse metadata recovery remain open. |
| Provisioning and recovery UX | Publisher-verified image acquisition and additional template firmware/hardware mappings. The isolated restore task already offers an agent-based boot test; broader application checks and original-identity boot validation remain separate work. |
| Unraid 8 | Native Fedora/uCore installation, service lifecycle, scoped permissions and WebGUI/libvirt/storage integration. The existing detector refuses the unsupported 7.x package on Unraid 8; detection is not support. |
| Research scope | Cross-host live migration and automatic failover remain outside the first stable single-host release. |

## Implemented paths still needing qualification

- More Windows editions/drivers, Linux distributions and hardware models. A successful libvirt command or saved definition does not establish guest acceptance.
- Boot recovery from reconstructed incremental points, particularly Windows/BitLocker, and broader checkpoint/snapshot coexistence and interruption cases.
- A real second host for relocation, actual NFS and a selected S3 provider/WAN path. Current isolated-host evidence does not cover those environments.
- Full authenticated UI, upgrade/array lifecycle, notification and recovery coverage across supported Unraid release lines, plus sustained large-inventory/multiple-tab resource-limit tests.
- Remaining stable/public distribution and Community Applications gates in [stable release readiness](STABLE_RELEASE_READINESS.md). This assessment does not start a new twelve- or twenty-four-hour monitoring task.

## Platform and guest limits are separate

Live disk growth still requires libvirt's grow-only guard; the owner's 7.3.4 build lacks it. Offline eligible RAW/QCOW2 growth remains available. CPU-model/topology, firmware and machine changes require a full stop/start. Prepared CPU hot-add exists, but the previously tested Windows 10 IoT build did not adopt the added CPUs, while DIMM growth did work. These conditions are not fixed by exposing an unconditional Apply live button.

See [compatibility evidence](COMPATIBILITY.md), [incremental limits](INCREMENTAL_BACKUPS.md), [external-copy limits](NAS_S3_BACKUP_COPIES.md), and [file recovery](FILE_RECOVERY.md). No single percentage meaningfully describes completion across these separate implementation and validation boundaries.
