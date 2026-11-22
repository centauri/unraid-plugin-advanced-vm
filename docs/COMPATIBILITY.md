# Compatibility matrix

Minimum intended OS: Unraid 7.2.0, x86_64. The 7.x installer and service require a supported 7.x host. The standalone platform report also runs on unsupported hosts. PHP code targets 8.3+. Build tools: Go 1.27, Node.js with pinned frontend dependencies. Runtime: native PHP, virsh, qemu-img and the packaged static Go executable.

| Environment | Source research | Packaged install | Live operations | Restore |
|---|---|---|---|---|
| Unraid 7.2 | 7.2.8 isolated kernel, PHP 8.4.23, libvirt 12.2.0, QEMU 10.2.3 | Native install, repeated install, removal and clean reinstall. Verified saved SATA inventory and preserved disk bytes | Guest live operations unverified on this release | Stopped full RAW restore to a new UUID, with autostart off. All 24 MiB matched. Full and lost backup destinations preserved the last successful set. [Qualification](BACKUP_QUALIFICATION.md) |
| Unraid 7.3.4 | Native inspection: PHP 8.4.27, libvirt 12.2.0, QEMU 10.2.3; native daemon/PHP/page contracts passed | Native cached Plugin Manager lifecycle and bounded supervision passed | See native guest coverage below. Live disk growth unavailable on this stack. Offline growth uses a separate image operation | Stopped UEFI backup/isolated recovery, live BIOS disk backup/isolated recovery and managed disk checkpoints tested |
| Unraid 7.4 | 7.4.0 isolated kernel, PHP 8.4.27, libvirt 12.2.0, QEMU 10.2.3 | Native install, repeated install, removal and clean reinstall. Verified saved SATA inventory and preserved disk bytes | Guest live operations unverified on this release | Stopped full RAW restore to a new UUID, with autostart off. All 24 MiB matched. Full and lost backup destinations preserved the last successful set. [Qualification](BACKUP_QUALIFICATION.md) |
| macOS arm64 | Development only | Cross-build only | Mocked only | Not implemented |

The 7.2.8 and 7.4.0 restore entries refer to the dated 2026.11.21a qualification. The recovered disks were compared while stopped. Guest boot, cross-version upgrades and the complete array lifecycle on those release lines still require their own evidence. [Cross-release results](../tests/evidence/backup-qualification-2026-11-21a.json)

The central maintenance preview passed on the 7.3.4 simulator with four guest definitions and a shared startup dependency. Chromium checked the projected shutdown and start order, blocked selections and retained selections at mobile and desktop widths. [Maintenance preview evidence](../tests/evidence/maintenance-preview-2026-11-22p.json)

Confirmed maintenance execution was exercised on the isolated 7.4.1 simulator. The 22r run covered a linked continuation, daemon interruption during guest readiness and array stop/start using the Unraid array driver, native event dispatcher and private VM registry. The simulator invoked lifecycle events directly. Production WebGUI array control and other release lines require separate qualification. [Maintenance recovery evidence](../tests/evidence/maintenance-resume-2026-11-22r.json) [Maintenance execution evidence](../tests/evidence/maintenance-execution-2026-11-22q.json)

### Fedora and Unraid 8

Beta 2026.11.17c checks the native Unraid version marker and the distribution metadata in `/etc/os-release`, falling back to `/usr/lib/os-release`. The installer checks before the package download or service drain. The daemon, its startup helper and the restricted SSH receiver check before opening settings or starting work. On a supported host, **Settings → General** and the compatibility download show the detected platform.

Run `avmd --platform` with an unpacked Linux amd64 binary and the system's awk to see the detected base, Unraid version and service eligibility. This command is read-only and also works as an ordinary user on Fedora. Generic Fedora version numbers identify the distribution only. A newer kernel alone does not change eligibility.

The packaged platform probe ran under an unprivileged UID in Fedora 44 x86_64 userspace and in the same environment with simulated Unraid 8 release metadata. Both refused installation and service startup. This exercised the userspace detector on a 7.3.4 host kernel.

Unraid 8 is moving to Fedora-based uCore and a new plugin permission model. Supporting it requires a native install and service lifecycle, WebGUI authentication, scoped libvirt and storage access, and validation with the dedicated QEMU user. Before enabling VM changes, test pool-backed history across restarts, snapshot catalogues and original-UUID recovery of a Windows UEFI/software TPM guest. The 7.x package does not implement the Unraid 8 integration. [Unraid 8 developer Q&A](https://unraid.net/blog/unraid-8-qa)

Do not interpret a capability flag as guest acceptance or a compatibility certification. Native Manager can race plugin changes. Check actual command support and active/saved domain XML on each target. RAW/QCOW2 file disks are the initial target; physical/shared disks and unknown backing chains must be rejected for mutation.

Required live fixtures: Linux VirtIO guest with/without agent and balloon driver; Windows UEFI/software TPM guest; prepared and unprepared Q35 controllers; stopped/running/paused VM; native snapshot catalogue with multiple disks and unknown extension fields. Never include secrets or full private configuration in published fixtures.

Local tools used: Go 1.27.3 darwin/arm64, Node.js 26.5.0, Python 3.9.6 and PHP 8.5.1. PHP 8.3 remains the target minimum; native lint and translation checks ran on the owner's PHP 8.4.27. The CI definition targets Ubuntu 24.04/PHP 8.3 and has not been run remotely.

### Offline disk growth

Beta 2026.11.16a adds `disk.grow` with `mode=offline` for eligible disks on a fully stopped VM. The stopped operation uses the installed QEMU image tool and works independently of the live libvirt extend flag. See the [operator workflow](OPERATIONS.md#grow-a-disk-while-the-vm-is-off) and [7.3.4 simulator evidence](../tests/evidence/simulated-offline-growth-2026-11-16a.json).

### Live disk growth

The plugin offers live growth for exclusive, writable RAW and QCOW2 file disks with a known standalone image. The installed virsh must advertise `blockresize --extend` and the connected libvirt QEMU driver must enforce it. Libvirt introduced the grow-only flag in 12.3.0. A client upgrade alone cannot add support to an older daemon. On the owner's Unraid 7.3.4 stack (libvirt 12.2.0), the action is disabled. Unraid 7.2 and 7.4 have no native acceptance result for this action. [Libvirt API](https://libvirt.org/html/libvirt-libvirt-domain.html#virDomainBlockResize) · [virsh manual](https://libvirt.org/manpages/virsh.html#blockresize)

On a network-isolated 7.3.4 simulator, the plugin refused growth and a direct CLI control grew both formats under guest I/O. In a separate libvirt 12.8.0 / QEMU 11.1.2 reference environment, the packaged plugin grew both formats under guest I/O. A second administrator then grew the disk past a pending request. The driver rejected the smaller target and the task reported `recovery_required`. In all four runs, a cold boot verified the final 96 MiB capacity, the last committed write and four data sentinels. This evidence covers virtual disk capacity. Guest partition and filesystem resizing are separate operations. [Acceptance evidence](../tests/evidence/simulated-live-disk-growth-2026-11-15p.json)

Read-only hardware inspection passed on the 7.3.4 host: sysfs CPU/PCI/driver/group observations and the designated stopped VM CPU fields matched independent reads. The 203-message catalog passed native PHP English/Dutch/fallback checks. This is not passthrough/guest acceptance or evidence for 7.2/7.4. See [hardware boundaries](HARDWARE.md).

Saved scalar review contracts passed on 7.3.4 for vCPU/emulator pinning, CPU quota/period, NIC link and disk limits. The designated VM's non-bridge NIC is unsupported by the initial bandwidth editor and was explicitly rejected. Read-only link XML generation passed; no live mutation or guest behavior was tested. Quiet-mode emulator affinity is parsed as a bare CPU set. Live link execution uses explicit `update-device --live` with RAM stdin to prevent inactive fallback; it still needs a running disposable guest acceptance test.


Bridge VirtIO NIC attach/detach passed the **saved-only** path on Unraid 7.3.4/i440fx-9.2: a new link-down adapter was added and removed through the task engine, with exact original XML afterward. The VM remained stopped. Q35 preparation rules and live polling are locally tested; running-guest behavior is not certified. See [network boundaries and evidence](NETWORK.md).


Existing-image RAW/QCOW2 VirtIO attach/detach passed the **saved-only** task-engine path on 7.3.4/i440fx-9.2. Four successful tasks restored the original XML exactly and left test image contents unchanged. Known unrelated native QEMU snapshots are admitted by the read-only reference adapter; two existing recovery files were correctly rejected as shared. The native catalogue shape is observed only on 7.3.4. Unknown formats stay blocked. A separate simulated 7.3.4 host validated live RAW/QCOW2 guest writes and removal on Q35, next-start-only changes on a fixed Q35 slot, and retained active and saved definitions on unacknowledged i440fx unplug. On an isolated 7.3.4 host Windows 10 build 19044 detected both formats through VirtIO and preserved the original NTFS contents and GPT disk GUIDs after live disconnect/reconnect. Other Windows builds, controllers and release lines still require validation. See [disk boundaries](DISKS.md).


Read-only snapshot inventory passed on the designated stopped 7.3.4 VM: one native catalogue entry and two file observations matched independent reads. A separate synthetic data-pool repository test passed staged publication, independent checksums, duplicate refusal and interruption isolation. The configured backup listing and native 366-message translation catalogue passed. These are metadata/storage tests, not backup/restore, running-guest or power-loss certification. See [Snapshots](SNAPSHOTS.md) and [Backups](BACKUPS.md).


### Stopped protection on 7.3.4

The stopped backup → isolated staging → validated definition workflow passed on a 30 GiB QCOW2/RAW-backed UEFI Windows 10 VM. Independent disk comparisons passed at both copy boundaries. The networkless restored VM booted to a responding guest agent and shut down normally. No TPM or encrypted dependency was present. That test covered an isolated restore. Later live-backup and original-UUID tests have separate evidence. This evidence supplements the earlier metadata-only tests above and does not certify 7.2 or 7.4.

The 7.3.4 host also passed a retention cycle on a synthetic backup repository and optical media changes on an isolated running QEMU guest. The tests exercised SATA and ISO 9660. IDE/SCSI guest compatibility, interactive graphical sessions, and the 7.2/7.4 release lines still require native acceptance. [Host test details](HOST_TESTS.md)


### Live disk protection on Unraid 7.3.4

Libvirt 12.2 and QEMU 10.2 passed an actual pull backup across RAW and QCOW2 disks, plus a filesystem-consistent Linux ext4 backup with QEMU guest agent. A guest write after thaw was visible on its source while the backup retained the prior contents. Disconnecting the coordinator pipe caused the watchdog to thaw the guest. The external snapshot workflow passed creation, catalogue readback, commit, pivot and verified unlink. A write to the running Linux guest survived snapshot retirement. A second domain referencing the base prevented prune. Injecting an interruption after the first of two pivots retained both overlays and blocked replay. Tests used private embedded libvirt sessions and a private catalogue with the native schema. Windows VSS, physical host crash and additional Unraid versions still require validation. See [test evidence](../tests/evidence/native-live-snapshots-2026-11-15d.json).

Multi-point rotation on the same Unraid 7.3.4 stack passed a Linux ext4 guest test with four scheduled occurrences and a keep count of two. Independent offline reads verified the two retained boundaries and the current guest state after two interior commits. A separate RAW/QCOW2 two-disk test interrupted rotation after one commit and verified that both overlay files survived and further creation was blocked. The scheduler clock was advanced within the test process. [Snapshot rotation evidence](../tests/evidence/native-snapshot-rotation-2026-11-15e.json)

Selected-point restore passed with a private ext4 Linux VM and a two-disk RAW/QCOW2 VM. The Linux fixture booted from both the chosen point and the pre-restore point. The mixed-disk fixture covered interrupted staging and catalogue registration. A separate copy of its live BIOS backup was defined, compared disk-by-disk and started while the source still ran. See [snapshot restore evidence](../tests/evidence/native-snapshot-restore-2026-11-15f.json).

## UEFI/TPM, templates and startup on 7.3.4

The native suite uses two exclusive pool directories and private embedded libvirt drivers. A Linux UEFI guest with swtpm 0.7.3 and a TPM 2.0 CRB device independently verified its EFI variable and TPM-bound secret on the recovered VM and the original. A second fixture deployed two independent BIOS instances, read back NoCloud files from the read-only seed and exercised startup ownership, missing agent readiness and successful dependency order. Windows BitLocker, cloud-init consumption inside a distribution image, an actual array cycle and Unraid 7.2/7.4 remain separate acceptance gates. [Native evidence](../tests/evidence/native-uefi-tpm-provisioning-2026-11-15g.json)

## 2026.11.15h native acceptance

A Debian 12.15 VM deployed from a plugin template finished NoCloud first boot and allowed SSH with the requested user and key on an isolated bridge. Offline RAW, QCOW2, monolithic VMDK and VHDX imports passed logical disk comparisons. The OVF fixture verified CPU, memory, disk, network mapping and optional-resource reporting. An exported and reimported Linux UEFI guest read its original firmware variable and unsealed its TPM-bound secret. Windows BitLocker, additional guest distributions and native Unraid 7.2/7.4 validation remain open. [Native acceptance record](../tests/evidence/native-cloud-transfers-2026-11-15h.json)

### Original identity recovery on 7.3.4

A disposable Linux UEFI/swtpm 2.0 guest completed a full backup after guest-agent shutdown and restarted. Native libvirt accepted both replacement of a stopped registration and recreation of a missing registration under the original UUID. Each recovered guest booted with the saved UEFI variable and unsealed the original secret. The previous disk, NVRAM and TPM file retained their checksums. That run used the Linux guest agent. [Acceptance record](../tests/evidence/native-backup-original-2026-11-15n.json)

Two existing native Windows UEFI full sets passed the original-UUID staging preview with beta 2026.11.15o. Their saved definitions include the native QEMU launcher, VNC sharing policy, QEMU display agent and macvtap guest RX filter setting. The check read the manifests and configuration without changing the registered VM. An existing native disk snapshot still blocks switching that registration.

On a network-isolated simulated Unraid 7.3.4 host with an empty VM registry, beta 2026.11.15o restored the newer full set and booted Windows 10 build 19044. PowerShell inside Windows reported the original UUID through WMI. The guest shut down through the guest agent. Before and after the test, the source VM was stopped and its native snapshot catalogue had the same checksum. [Windows recovery evidence](../tests/evidence/simulated-windows-original-uuid-2026-11-15o.json)

### Scheduled ACPI shutdown on 7.3.4

A Linux UEFI test VM with a Debian 6.1 kernel and no guest agent received the ACPI power button during a scheduled full backup. The plugin verified the backup and restarted the guest. When the guest ignored the button, the same boot continued past the deadline. When it handled the button late, it shut itself down after the task had timed out. Both timeouts preserved the only completed set. [Agentless Linux ACPI test](../tests/evidence/scheduled-acpi-2026-11-15p.json)

### BitLocker original-UUID recovery on 7.3.4

Windows 10 build 19044 with TPM-capable OVMF, Secure Boot disabled and a CRB software TPM 2.0 passed a stopped-full backup and original-identity restore on a simulated host. The guest cold-booted with only the restored files available at their configured paths. Windows confirmed active BitLocker protection, the original UUID and TPM protector, and the original file digest on C:. [Windows BitLocker restore evidence](../tests/evidence/simulated-windows-bitlocker-2026-11-15p.json)

### Hardware expansion in 2026.11.18d

The bounded new editors and live I/O-thread/lifecycle operations were exercised on the isolated 7.3.4/QEMU 10.2.3/libvirt 12.2.0 test stack. Native Q35 PCIe preparation and subsequent live NIC/VirtIO disk operations passed. Writable ZFS child-dataset and exclusive-share aliases passed the native data-preservation scenario. See [Hardware](HARDWARE.md) for field-specific limits and [results](HARDWARE_EXPANSION_RESULTS.json) for evidence. Firmware/TPM conversions, arbitrary NUMA and mixed controller conversion are not qualified by this result. No 7.2, 7.4 or Fedora-based Unraid 8 compatibility claim is added.

## Windows hardware acceptance — 2026.11.18e candidate

Windows 10 IoT Enterprise LTSC build 19044 on Q35 passed live-and-saved, live-only and saved-only I/O-thread add/tune/remove, reference refusal, unchanged live boot identity during guest writes and matching data after cold start. The exact candidate package ran inside an isolated 7.3.4 kernel with private storage and no uplink. The clean run used a checksum-verified fresh NOCOW RAW disk; checksummed Btrfs direct I/O failed an earlier run and is blocked in candidate e. Adapter queues require the native virtio model. Other Windows/device/model combinations remain unqualified. Beta e was subsequently installed and both guards were verified in the production WebGUI. [Test details](WINDOWS_HARDWARE_ACCEPTANCE.md) · [Results](../tests/evidence/windows-hardware-2026-11-18e.json).

## Fedora runtime qualification

The Linux amd64 daemon runs as a diagnostic binary in the official Fedora 44 container with a read-only root, no network and no added capabilities. The report identifies OSTree boot markers, SELinux enforcement visibility and modular/monolithic read-only libvirt sockets. The adapter can use Fedora’s system emulator at `/usr/libexec/qemu-kvm`. The container has no Unraid WebGUI, plugin SDK or hypervisor socket. Its service startup guard correctly refused the Unraid 7 installer/runtime profile.

Native Unraid 8 requires an SDK package and scoped permissions, WebGUI integration, pool lifecycle and service/recovery tests on a developer or public image. The official Q&A describes an immutable Fedora/uCore base and a private alpha. The owner has no alpha access. The 7.x manifest remains version-bounded. [Official Unraid 8 Q&A](https://unraid.net/blog/unraid-8-qa)
