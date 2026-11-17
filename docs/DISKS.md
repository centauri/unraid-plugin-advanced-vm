# Virtual disk attachment and removal

## SATA and SCSI connections

In **VM → Storage**, select a secondary disk under its controller. **Disk connection → Disconnect disk** removes its saved attachment. If the VM is running, the guest continues to use the disk until a full stop and start. Reattach the same image through **Attach virtual disk**. A disconnect keeps every byte of the image.

**Move to another controller or port** requires a fully stopped VM. Select a free port on a SATA or SCSI controller, review the source, image and destination, then confirm. The plugin preserves the image path, format, guest target and unrelated XML. A bus change can change the disk name assigned inside a guest. The destination controller needs a compatible guest driver. Moving an image file to another pool uses the separate **Relocate** workflow.

Choose an optical drive to remove the drive itself, or eject its medium to keep the drive. Removing a CD-ROM retains its ISO. Select a different first boot device before removing the primary boot CD-ROM. Select a controller to remove it when both its active and saved configurations are empty. An integrated Q35 SATA controller is permanent. Unresolved topology, a protected boot disk, conflicting ownership or snapshot references block the relevant operation before submission.

**VM → Overview → Pending changes** compares current and saved devices, ports, networks, boot settings and resources. Review a running guest's pending disconnect here before you shut it down.

## VirtIO PCI devices

In **Storage**, select a disk in the left menu to check disk and snapshot references. Named matches appear alongside the target. Open **View snapshots** to inspect the timeline. The right pane offers growth, I/O limits, relocation and removal for that disk. Expand **Active and saved configuration** to compare its definitions. Optical drives and **Attach virtual disk** have separate entries. A failed check keeps Review disabled and offers a retry. Selection reads metadata only. Review and execution independently check the current VM and disk state.

The VirtIO PCI workflow adds or removes an **existing** independent RAW/QCOW2 image using an available VirtIO PCI slot. It does not create, format, resize, copy or delete an image. VM changes remain disabled by default. Saved-only RAW/QCOW2 cycles are validated on the designated stopped 7.3.4 test VM. Isolated Linux and Windows 10 build 19044 guests on simulated 7.3.4 hosts accepted live RAW and QCOW2 attachment and removal.

## Scope and admission

The Storage tab offers separate attachment/removal and growth/I/O-limit editors. Select **Attach virtual disk**, browse for a file on its direct pool path or type the path, and choose its format, target and PCI address. Select a disk in the left menu to disconnect it. The offered modes follow that selection. The read-only image check validates ownership and image format before enabling Review. The service does not register a plan or queue a task for a selection check. Live changes require a running guest. Both scopes require the same available target and PCI address, or the same existing disk identity for removal.

`vda`, explicit boot-order disks, the first disk when no explicit disk boot order exists, read-only/shared disks, other buses and unsupported PCI topology are excluded from removal. Initial new targets are `vdb` through `vdz`. i440fx uses free non-chipset PCI slots; Q35 live changes require an existing hotplug-enabled root port. A free Q35 root-bus address or a port with hotplug disabled supports saved changes for the next full start. A guest reboot alone does not load a revised libvirt definition. The picker prefers an available hotplug port. No controller is created automatically. Unsupported disks stay visible in the active/saved summaries.

Image paths must be absolute, canonical, existing non-empty regular files on a direct writable local pool mount. Symlinks, hard links, user-share aliases, array-device paths, removable/unmanaged storage, boot-backed devices, missing/replaced mounts and subdirectory bind mounts are rejected. Actual file/mount identity is checked again at critical transitions. The initial workflow requires a pool root mount, so subvolume-root mounts also remain unsupported.

Offline images are inspected with bounded `qemu-img info --output=json` using automatic format detection; an operator-selected RAW format does not override the file's detected format. A backing image, internal snapshot, encryption, external data file, dirty/corrupt flag or persistent bitmap blocks this workflow. No force-share, repair, resize, or other image mutation command is used. An already active matching disk is inspected through libvirt XML and file identity, without opening its image with qemu-img. An unresolved active chain is refused.

During disk attachment and removal the revision check allows the live balloon measurement to vary. It continues to compare the entire saved XML, other live XML fields, running instance and observed disk capacities.

Every VM's active/saved references, libvirt snapshot metadata and the native Unraid QEMU snapshot catalogue are checked read-only. Known unrelated snapshots no longer block a new independent disk. References are compared by canonical/share aliases and physical file identity, including backing images and firmware/memory files. An image referenced by another disk or recovery point cannot be attached or detached through this workflow.

Active chains come from complete libvirt XML; no active layer is opened with qemu-img. Offline QCOW2 references use bounded, lock-respecting `qemu-img info`, resolving relative backing filenames against their containing image. Each active domain contributes its own chain even when top images are shared. The catalogue adapter recognizes the JSON shape observed on 7.3.4, including forward/reverse backing maps; unknown formats, duplicate fields, unsupported dependencies, missing files, inconsistent mappings and unresolved chains block admission. It neither rewrites nor repairs catalogues. Libvirt snapshot metadata is parsed separately. Other Unraid release lines are unvalidated.

The inventory and catalogue fingerprints are read again after inspection. Referenced file, symlink resolution and mount identities are rechecked, as are offline metadata file sizes/timestamps. A 30-second deadline, 1,000-domain, 4,096-reference/file, 64-layer and 256-image-read limits bound each check. XML reads are capped at 16 MiB per inventory and native JSON at 8 MiB total, with per-file limits. These are on-demand admission checks, not a collector. Existing snapshots must not be deleted to bypass an unresolved check.

## Review, execution and recovery

The review identifies the VM, target, full image path, detected/requested format, PCI slot and selected scopes. Changed form values, expired reviews and mismatched or delayed responses cannot submit the previous request. Before live removal, unmount the disk inside the guest and stop applications using it. Command acceptance does not prove that the guest accepted removal.

Durable plans retain the file's device/inode and mount identity, plus the host boot identity and numeric running-domain ID for a live stage. Locks cover the VM, source path and underlying device/inode, including path aliases. Execution and recovery inspection receive this durable plan instead of reconstructing an expected identity from the current path. The worker checks reviewed state again before execution and before the saved half of a combined operation.

Attach XML is generated from validated fields with escaped paths. Removal streams the exact freshly read disk fragment through RAM stdin to `detach-device`. Each command has an explicit `--live` or `--config` scope. The full VM definition is never rewritten. Live verification polls at 250 ms intervals for at most 15 seconds, checking device presence/absence, identity and running instance. Refusal, timeout, file replacement, restart or a mismatched outcome retains a recovery-required/partial task and locks. Inspection never replays the command. The source file remains present after removal.

Monitoring may remain disabled during this work. These checks verify a requested job and do not introduce a background disk collector or recurring boot writes. Native VM Manager and other tools do not share plugin locks; checks catch observed drift but cannot make final file opening and libvirt submission atomic against external administrators. Avoid concurrent edits and file replacement during a task.

## Validation boundary

Local tests cover add/remove across both scopes, exact unrelated XML preservation, physical-file locks, replacement, delayed/refused unplug, unsupported metadata, duplicate/unknown catalogues, cycles, active/shared backing references, native reordering and durable identities after coordinator restart.

Native read-only testing on 7.3.4 accepted fresh RAW/QCOW2 previews despite the existing unrelated snapshot and rejected both existing recovery references. A subsequent config-only cycle used the real task engine and an isolated SSD journal: each format was attached and detached, all four jobs succeeded with deduplicated submission, and the original saved XML matched exactly afterward. Images were unchanged and removed only after fresh inventory confirmed they were unreferenced. The VM remained stopped. Recovery records stay on the SSD pool; test executables were removed from RAM and no boot settings file was created.

The first native attempt exposed libvirt ordering a new disk before the explicit boot disk. Its attach succeeded, then the old positional guard rejected detach preview. The corrected eligibility preserves explicit boot disks and `vda`; without explicit disk boot order it still protects the first disk. A regression test covers the reordered layout. The retained successful attachment was followed by a separately reviewed detach in the same journal, restoring original XML. No stale definition was written and no attached image was deleted.

The isolated Q35 Linux test wrote distinct data to both formats during live attachment, verified guest removal, and compared the retained images after shutdown. A fixed root-bus disk was added and removed through saved configuration across full stop/start cycles. On i440fx with guest ACPI disabled, an unacknowledged unplug ended in recovery-required state with the device still present in both definitions. Additional controller combinations, pool loss, concurrent native edits and other catalogue formats still need integration acceptance.

The Windows test attached a new 112 MiB RAW image and a 144 MiB QCOW2 image through the plugin. For each image, Windows created a GPT/NTFS volume, wrote and flushed a 1 MiB random file, then took the disk offline. After detach and reattach, the Windows disk GUID, volume label, size and SHA-256 matched. Windows observed both removals and stayed in the same boot throughout. The plugin verified both live and saved XML after each change. To repeat on the designated isolated lab, stage `tests/integration/windows-disk-guest.ps1` as `/lab/disk.ps1` and run `tests/integration/windows-disk-scenario` with Bash after the original-identity restore has shut down. The script checks the private host, VM registry, autostart, network and pool before booting the copy.

References: [virsh device operations and asynchronous detach](https://libvirt.org/manpages/virsh.html#detach-device), [QEMU image inspection and locking](https://www.qemu.org/docs/master/tools/qemu-img.html), [libvirt PCI hotplug](https://libvirt.org/pci-hotplug.html).
