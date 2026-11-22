# Backups and VM recovery

Open **Advanced VM → Backup center** for the host's backup management. **Backup coverage** lists the registered VMs, their configured schedule, the next run reported by the scheduler, the last recorded scheduling outcome and their latest completed set in the selected repository. Click a VM name to edit its schedule or click a completion date to inspect that set. Run times in the coverage table include the time zone. The open table refreshes scheduler status once per minute. Use **Refresh backup sets** to scan for new manifests. A completed set still has separate integrity and restore test results.

Open **Backup scheduler** to create a [shared schedule](SCHEDULES.md#shared-backup-schedules) for multiple VMs or open an existing schedule.

Use **Filter by VM** to create a backup, edit that VM's schedule, or change its downtime and retention policy. Search the observed sets by VM name, UUID, set ID or status. Sets whose source VM is absent from the inventory remain available for inspection and supported recovery in the host view.

Use **Open VM backups** and **Open in backup management** to switch views with the same VM and set, schedule or policy selected. Browser **Back** restores the central selection, VM filter and search text. **Forward** reopens the same VM and backup set. Reloading a set link reads the current manifest inventory. Both views use the same repository, settings revision and reviewed operations. A set that disappears between views is shown as unavailable. **Backup contents and verification** lists disk targets and recovery state from the manifest. A snapshot on the original VM blocks registration and its name appears in the original-UUID panel.

Cleanup runs after a new verified backup of the same mode under the same retention policy. The panel reports enrollment, restore holds and the current keep count. Select **VM backup policy** to change retention or shutdown permission. Opening, refreshing or browsing these views performs metadata reads only.


Use a stopped full backup for supported complete VM recovery. Running VMs also support independent disk backups with a selectable consistency policy.

## Storage and controls

Select existing private root-owned directories on mounted local pools in Storage settings. State, backup and restore paths are independent and must not overlap. The state directory contains the durable operation journal. Backups and recovery files stay on their configured pools. No recurring boot-device writes are introduced. Changing a destination does not move existing files. Enable experimental VM changes to create backups, stage recovery files or define a recovery VM. Integrity-only tasks can run with VM changes disabled.

## Live disk backup

In the VM's **Backups** tab, choose **Freeze guest filesystems** or **Crash-consistent disk copy**, review the destination and free-space requirement, then select **Start live backup**. A running persistent VM must expose matching writable file-backed RAW/QCOW2 disks in its active and saved configuration. Opaque storage, passthrough hardware and unsupported shared devices prevent admission. Guest-agent failure stops a filesystem-consistent request. Crash consistency requires an explicit selection.

The service begins one libvirt pull backup for all writable disks and copies the point-in-time exports through a private Unix socket. A separate helper owns freeze and thaw for the same running VM instance. It thaws after establishing the boundary, on coordinator disconnect or when its short deadline expires. Applications requiring transaction-level coordination still require their own procedures. [Libvirt backup XML](https://libvirt.org/formatbackup.html) and [full disk backup](https://libvirt.org/kbase/live_full_disk_backup.html).

The configured backup pool holds temporary scratch space, standalone RAW images, saved XML and the checksummed manifest. Reserve room for potential scratch growth and complete output. Firmware, NVRAM, TPM and RAM are outside the live capture. The integrity check supports live sets. To recover their data, verify the set and work with copies of its RAW disks on separate storage. The isolated restore wizard also accepts supported BIOS live sets.

## Per-VM shutdown permission

Open **VM → Backups → Backup downtime**. Select **Allow this VM to shut down for full backups**, choose a timeout from 1 to 1800 seconds (initial suggestion 120), and select **Save downtime policy**. A missing setting means the VM has no downtime permission. Saving applies to this UUID's manual and scheduled full backups. Existing schedules and other VMs retain their own policies.

With the VM running, **Review backup with shutdown** shows the destination, required space and timeout. **Shut down and back up VM** submits the operation. Review binds the running instance, configuration, disk identities and permission. The worker requests an orderly shutdown through a responding guest agent or ACPI. The guest must support the selected method. The worker confirms a clean stop before opening disks for offline copying. A timeout ends the attempt and leaves power control with the guest.

After copying, the worker verifies the stopped definition, disk identities and available source revision before starting a VM it shut down. A VM that was already stopped stays stopped. If the task loses its journal or encounters ambiguous power or storage state, open the affected task in **Tasks**. Compare the reported set with the current VM and its disk paths before manually starting the guest. A delayed shutdown request can still take effect after a timeout. Recovery inspection does not replay power commands.

## Stopped backup

Open a VM's Backups tab and choose **Review stopped VM backup**. The VM must already be shut off with no managed-save state. Review binds VM XML/state, source inode/size/mtime/ctime identities, known chain dependencies, firmware state and the configured repository mount. The task checks those again at execution and before publication. It never silently changes the selected consistency policy.

Supported disk sources are file-backed RAW/QCOW2 images on managed local storage, including native ZFS child datasets and matching exclusive-share aliases. Clean backing chains with explicit formats are flattened using `qemu-img convert`, ordinary QEMU locks, explicit source format and a newly created descriptor-pinned RAW destination. The tool never modifies an active source and never uses force-share. Native image support follows the [QEMU image tool contract](https://www.qemu.org/docs/master/tools/qemu-img.html).

Configuration bytes are preserved exactly. Raw read-only pflash firmware and raw NVRAM are copied when present; the firmware identifier remains in the original XML. Unrecognized TPM layouts, secrets, passthrough state, memory backing, loaded removable media, external data files, internal snapshots, encryption, source slices and unfamiliar dependencies are refused. Standard `nosharepages`, bridge/network/macvtap interfaces and Unraid metadata are supported. No application-consistency or RAM-state capture is implied.

The repository reserves admission space for the declared logical sizes plus metadata. Files may be sparse, but spare space is not assumed. Each set has immutable intent, all declared artifacts, SHA-256 checksums and a completion marker written last. Every required file is fsynced and independently read back before publication. Incomplete sets remain visible and are never silently promoted or deleted. Current full backups are independent sets; no incremental chain is created.

Native VM Manager does not share plugin locks. Do not start or edit the source while copying. Source/state checks detect observed concurrent changes, but cannot provide an atomic host-wide transaction. An interrupted or uncertain copy keeps recovery locks and files for inspection; it is never replayed automatically.

## Integrity checks

Load the host or per-VM backup inventory explicitly. **Review integrity check** binds the repository, set and manifest identity. The durable background task reads all artifacts and verifies size and checksum; closing the browser does not cancel it. The original VM need not exist. Completion, current integrity observation and proven boot recovery are distinct states. A successful checksum check does not prove boot recovery.

## Isolated recovery

1. Configure the separate restore directory. Select a completed stopped-VM set or a supported live disk set and choose **Review recovery file staging**.
2. Review the new destination and UUID, then stage the files. Only a new `restore-<id>` directory is created. Existing files are never overwritten.
3. Every artifact is checked while copying and independently read back. Original configuration is retained alongside a generated `domain.xml`. Disk/firmware paths are remapped, the VM UUID/name are new and network interfaces are removed. Unknown unrelated XML bytes remain preserved.
4. A successful staging task offers **Review defining recovery VM**. The service requires the original backup manifest, rechecks all staged files, verifies the UUID/name are unused, and submits the internally generated definition using libvirt schema validation.
5. Definition success requires the new VM to be observed stopped, with expected disk/firmware mappings, no interfaces and no native autostart. No existing VM is replaced. Boot and guest acceptance remain a separate test.

Initial staging accepts flattened RAW backup disks and supported firmware state. A recognized swtpm 2.0 guest can retain its TPM identity in a separately staged state directory. Encrypted swtpm storage and configurations that depend on external secrets are refused. Keep the original backup manifest available through definition; this beta does not support defining a staged recovery after its original manifest has been removed. Original-identity recovery uses the separate workflow below. Acknowledging an interrupted task never deletes its files, undoes a definition or starts a VM.

## Restore the original VM UUID

1. Open **Backups**. Choose a completed full set and **Review restore with original UUID**. Check the UUID and restore directory, then select **Stage recovery files**. Keep the source manifest available. The original VM may continue running while independent files are staged.
2. Stop an existing target before switching its registration. The existing UUID and name must match. Managed-save state, snapshot catalogues, conflicting MACs, unsupported dependencies or plugin startup ownership block the switch. A missing registration can be recovered if the UUID and name are both available.
3. Open the successful staging task in **Tasks** and select **Review defining recovery VM**. The review identifies whether it will replace a stopped registration or recreate a missing VM. Select **Restore original VM registration** to apply that review.
4. The plugin saves the previous secure definition and autostart setting in the private restore directory as `previous-registration.json`. It disables native autostart, verifies the registration again and defines the VM against the verified staged files. The original storage stays at its prior paths. The restored VM stays stopped with autostart disabled.
5. Check the restored disk and network mappings, start the VM deliberately and verify guest data and services before restoring any automatic startup policy. Supported network interfaces retain their MAC and backend. An existing VM generation ID changes so the guest can detect a rollback. Supported VNC and guest-agent channels use local endpoints. From 2026.11.15o an existing `/usr/local/sbin/qemu` definition retains the native Unraid launcher and its startup checks. The restored VNC listener retains its sharing policy, and the local QEMU display agent can retain its clipboard and mouse options. UEFI variables and supported swtpm state come from the same stopped capture.

If registration is interrupted, inspect the task before acting. Compare the observed UUID, saved disk paths and autostart to the previous registration and staged `domain.xml`. Keep all three copies of the data (original, backup and staged). A stage that entered registration is single-use. After resolving the observed state, a fresh review can stage another copy. Restoring live-disk sets under the original UUID and restoring encrypted TPM dependencies are outside this profile. [Native acceptance](../tests/evidence/native-backup-original-2026-11-15n.json)

### Recovery from live disk sets

The isolated staging and definition workflow also accepts eligible BIOS live backups. The review checks the saved UUID, complete disk mapping, actual configuration, host dependencies and the capture boundary recorded by the manifest. Filesystem-consistent sets retain that classification. Crash-consistent sets may require guest filesystem recovery at first boot. Staging independently verifies every copied artifact against its manifest. The recovery VM receives a fresh UUID, separate disk files, no network interfaces and disabled autostart. Definition leaves it stopped.

Live sets contain no coordinated firmware or TPM state. EFI, passthrough, file-backed character devices, explicit external sockets and unsupported devices prevent this restore. Use a complete stopped-VM backup for supported EFI guests. A completed disk backup can still be inspected and integrity-checked when its full VM configuration cannot be staged.

## UEFI and software TPM

Use a complete backup with the VM already shut off. The review requires a persistent domain without a managed-save image, supported file-backed disks, read-only raw pflash firmware, raw NVRAM and one directory-backed swtpm 2.0 emulator (CRB or TIS). The daemon compares secure and ordinary saved XML in memory and refuses redacted dependencies. It checks for shared state and acquires a Linux OFD read lock on the swtpm writer lock. The supported state consists of the permanent TPM 2.0 file and the lock file. Any active writer, missing permanent state, unknown extra state, encrypted backend, passthrough TPM or inaccessible mount prevents capture. Keep these sets private since they contain reusable TPM credentials. [libvirt TPM device](https://libvirt.org/formatdomain.html#tpm-device) · [swtpm directory locking](https://github.com/stefanberger/swtpm/blob/v0.7.3/src/swtpm/swtpm_nvstore_dir.c)

In **Backups**, select the completed stopped set, stage the isolated restore and review its definition. The recovery receives separate firmware, firmware variables, TPM state and disks. The selected point preserves the guest's TPM identity. The VM's libvirt UUID is fresh and its network interfaces are removed. A supported VNC console uses a new loopback-only listener. A supported guest-agent channel uses a private libvirt socket. Checksums and file identities are rechecked before registration. The VM stays stopped with autostart disabled. Validate boot and any guest recovery procedure separately.

### Windows BitLocker original-UUID recovery

Use a **stopped full backup** with the system disk, configuration, TPM-capable UEFI firmware, NVRAM and software TPM state from the same clean shutdown. Choose original-identity recovery. Before starting the VM, check that its disk, loader, NVRAM and TPM backend point to the restored files. After a cold start, check the UUID in Windows, confirm that BitLocker protection is active on C: and read a file whose digest was recorded before backup.

On a simulated Unraid 7.3.4 host, Windows 10 build 19044 unlocked C: without operator input after this workflow. The test used TPM 2.0 CRB, XTS-AES 128 and Secure Boot disabled. Windows reported the original UUID and TPM protector and read the file with its original SHA-256 digest. [Windows BitLocker restore evidence](../tests/evidence/simulated-windows-bitlocker-2026-11-15p.json)

## Native evidence and limits

A real stopped test VM on Unraid 7.3.4 supplied a 30 GiB QCOW2 disk with a RAW backing file, UEFI firmware and NVRAM. The backup task succeeded and `qemu-img compare` matched the independent RAW disk to the original chain. Staging that backup on the SSD pool also succeeded and independently matched the restored RAW disk to the backup. The original VM remained stopped with identical saved XML. No TPM or live backup recovery claim follows from this test.

A separate Linux UEFI/TPM 2.0 CRB fixture verified a persistent EFI variable and unsealed the original random TPM-bound payload on both the recovery and the source. Deliberately altered staged TPM state prevented VM definition.

See HOST_TESTS.md and IMPLEMENTATION_STATUS.md for the current definition, boot, installation and release-gate evidence.

## Schedules

Configure a full backup under the VM’s **Automation** tab. At the scheduled time, a stopped VM can be backed up and stays stopped. The scheduler skips a running VM unless its own backup downtime policy permits shutdown. After a verified backup the service restarts a guest it shut down. [Scheduled backups](SCHEDULES.md) · [Scheduled Windows acceptance test](../tests/evidence/scheduled-downtime-2026-11-15p.json)

Manual and scheduled backups can enroll in [per-VM retention](RETENTION.md).

## External backup copies

Completed sets can be copied to a paired Unraid host from either backup view. See [setup, verification and interruption recovery](EXTERNAL_BACKUP_COPIES.md). File-level recovery and incremental chains remain separate follow-up work; this release continues to produce independent full backups.

## Recover on an empty replacement host

Configure the operation, backup and restore directories on mounted local pools. In Settings add the original external destination and restore its credentials. For a client-encrypted destination, use the original offline recovery key and fingerprint. A previous operation journal is optional for discovery.

1. Open **Backups → External backup copies** centrally and select the destination. Retrieve the completed stopped backup. Verify the manifest and payload before staging.
2. Select the retrieved set and **Review restore with original UUID**. Check the new disk paths, required firmware and software TPM state.
3. Disable the original host's automatic starts or physically isolate it. In the staging task, explicitly confirm that the source cannot start. The plugin can verify local identity conflicts. The administrator controls the other host.
4. Review registration, then define the VM. It remains stopped, with native autostart disabled. Check the storage and network mappings, then start it deliberately. For TPM-protected Windows, verify Secure Boot, TPM readiness, protection and the unlocked system volume inside the guest.

See the [replacement-host test evidence](BACKUP_QUALIFICATION.md).
