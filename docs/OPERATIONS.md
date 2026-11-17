# Operations

## Storage controllers and capacity

In **VM → Storage**, select a controller to see its model, PCI address, attached devices and available ports. Select a device beneath it for the active and saved attachment details. VirtIO block devices attach to PCI directly. SATA uses a port, IDE uses a channel and master/slave position, and SCSI uses a bus, target and LUN. The topology follows libvirt's device address fields. [Domain device addresses](https://libvirt.org/formatdomain.html#device-addresses)

Use **Create virtual disk** to select a controller, port, target, existing pool directory, filename, format and virtual capacity. Image creation uses exclusive creation on the verified pool. Leave space for the requested capacity and image metadata. A new disk needs partitioning and formatting inside the guest. Live-and-saved creation is available on a shared hotplug-capable VirtIO PCI slot. Other supported buses use the next full start.

Use **Attach virtual disk** for an existing VirtIO image. Expand **Connect existing disk to a controller** for a saved SATA, IDE or VirtIO SCSI attachment. **Add storage controller** adds AHCI or VirtIO SCSI at a free PCI address. Existing controllers and boot devices retain their configuration. **Add CD-ROM drive** accepts an optional ISO. Select an existing drive to change or eject the ISO in a supported live or saved scope.

Memory and disk editors offer common sizes and an exact custom value with a selectable unit. Memory choices use the host memory and VM reservations. Live DIMM choices also account for available host memory and the safety reserve. Disk creation rechecks space on the mounted pool. Review and confirm the capacity before applying.

If a storage task is interrupted, inspect its requested path, controller and target in Activity. Compare active and saved attachments and the retained image before deciding on recovery. Interrupted disk creation is never replayed automatically.

## VM power and information

Use **Power** in the VM header to start a stopped guest, request a graceful shutdown or restart, or pause and resume execution. Review the named VM and confirm the action. The Activity tab shows the journaled task and its observed outcome. Startup-managed VMs use their configured dependency order. Restart waits for the guest to shut down and verifies the original saved definition before starting it. A timeout after 120 seconds requires inspecting the guest. An interrupted task does not replay a power command.

Open **Overview → VM information → Edit VM information** to change the saved display title, description or native autostart. The plugin checks startup ownership before enabling native autostart. The libvirt domain name and UUID retain their original values. **Edit processors**, **Edit memory**, **Manage disks** and **Manage adapters** open the corresponding editors. Explicit Apply and a configured operation state directory are required for changes.


In **VM → Activity**, select a journal entry to inspect its operation, target, status, stage and recorded outcome. Startup tasks include participating VMs from the recorded order. **Tasks** lists the host journal. Both menus use task IDs to keep similarly named operations separate. An unchanged selected task keeps its inspection open when another task updates. Recovery actions require the corresponding inspection or review. Opening Activity never starts, cancels or reconciles a task.


This is a development build. Finish host acceptance before production deployment. VM mutations default off; the implementation-status document lists unsupported workflows.

## Global settings

Open **Advanced VM → Settings** or the Advanced VM entry in Unraid Settings. Select a category on the left. The controls edit a draft. **Saved values** shows the settings read from this host. The footer lists all categories affected by **Apply changes**. Switching categories preserves pending edits. **Discard edits and reload** reads the latest configuration.

**Storage** holds state, backup, restore and transfer destinations. **Templates & Provisioning** holds template and provisioned VM destinations. Opening a storage-related category checks the configured pool directories once. **Refresh status** repeats the read-only checks without saving the draft. Apply checks the actual mount and recovery conditions again. **Logging & Diagnostics** includes immediate controls for the temporary debug session. Pairing keys also require a separate explicit action.

## Paths and writes

| Purpose | Location | Policy |
|---|---|---|
| Installed files | `/usr/local/emhttp/plugins/unraid-advanced-vm/` | Package install/update only |
| Settings | `/boot/config/plugins/unraid-advanced-vm/settings.json` | Explicit changed Apply only |
| Package cache | Native Plugin Manager boot location | Install/update only; reuse valid cache |
| Socket, PID/lock and startup error | `/run/unraid-advanced-vm/` | Validated RAM filesystem |
| Metrics and ordinary logs | Process RAM | Bounded; lost at restart |
| Journal and reservation | Selected direct pool directory | Required for mutation, never disabled with logging |
| Optional history | Selected telemetry directory, or the state directory by default | Enabled on new installations once a destination is selected, batched and bounded |
| Default backup destination | Independently selected direct pool directory | Explicit stopped-VM backup jobs and integrity reads |

Choose an existing **root-owned 0700 directory inside a mounted local pool**, for example a dedicated directory under `/mnt/cache/` if that is the actual pool name. Pool root, `/mnt/user`, array disks, removable-device mounts, symlinks, unsupported filesystem types and boot-device aliases are not valid journal destinations. No missing directory is automatically recreated. Changing the selected directory does not migrate the old journal. Before accepting a different or empty state directory, the service checks the previous operation journal in read-only mode. Any unfinished task, unknown state, retained resource lock or unreadable recovery storage blocks the change, including after restart and while the service is disabled. Resolve tasks through the recovery workflow first and retain old records afterward. An empty directory without a journal is inspected without creating one.

**State directory**, **Default backup directory** and **Restore directory** are independent settings. Keep recovery records and optional history on an always-available pool; backups may use a different data pool. Restore placement is explicit and never overwrites original disks. All selected paths must be existing private directories on supported direct pool mounts; none may contain another. Backup and restore settings are optional until their workflows are used. Click a path field to open Unraid’s file tree. Clicking a directory fills the field and lets you browse deeper. Click outside or press Escape to close. Selecting an image file fills the path and closes the tree. The form stages the selected path until you apply or review the operation. You can also type an absolute path. Disk and ISO selectors show their supported file extensions. Changing paths does not move files or start jobs. See [Backups and restore](BACKUPS.md) for supported workflows.

New destinations are validated on explicit Apply without creating data directories. Unchanged unavailable destinations do not block a no-op Apply or disabling monitoring. Storage consumers independently revalidate mount identity, root ownership and private permissions before accessing data; saving a path is not proof that it will remain available. Ambiguous stacked mounts and read-only superblocks are rejected. Existing settings without `backupDirectory` load without rewriting the boot file. Older development binaries that reject unknown settings fields cannot read a non-empty new option; clear that option before downgrading.

The `/run` mount may be `noexec`; it stores sockets/settings during tests, never the installed executable. The packaged executable belongs under the plugin installation directory. Temporary native tests must use a verified executable RAM location without changing mount flags.

The service uses native mount/unmount events and bounded supervision. Five unexpected exits exhaust automatic restart attempts. The native service command then reports `failed`, and the authenticated gateway reports that the restart limit was reached. An explicit start clears the failure marker and begins a new bounded attempt sequence. Check the RAM `startup-error.log` and service status; do not clear a journal to make the service start. Ordinary plugin logs do not use global syslog. Global Unraid flash mirroring is neither enabled nor changed.

## Development package and plugin manifest

`make build` assembles `dist/unraid-advanced-vm-2026.11.15p-x86_64-1.txz` and its SHA-256 file. It contains only the plugin subtree, static binary, local assets, docs and notices. It does not install anything on the development machine.

Publication metadata is generated with `python3 packaging/release.py`. Supply `--package`, `--version`, `--base-url`, `--project-url`, `--support-url` and `--output`. The base URL must be the actual HTTPS location for the package and manifest. No dummy public URL is shipped as an installable plugin. The generator writes the native `.plg`, a CA wrapper and `ca_profile.xml`; it does not upload, publish or submit them.

For an isolated development host, an administrator may install the reviewed `.txz` with the native `installpkg`, then start `scripts/rc.avm` under the installed plugin directory. This manual package route does **not** validate Plugin Manager reboot/update behavior; the generated `.plg` lifecycle must also be tested before release. Do not perform this on the owner's host before its designated test resources are known.

The `.plg` refuses unknown major Unraid versions and advertises minimum 7.2.0. Update/removal first drains and stops the old service. Busy or unresponsive state refuses the operation. Removal preserves boot configuration, pool journals, history and VM data. Persistent-data removal is a separate administrator decision.

## Grow a disk while the VM is off

Open **Advanced VM → select the VM → Storage → Grow disk**. Select **Grow while shut off**, choose the disk target and enter its new *total* capacity in bytes. Use a multiple of 512. For example, 100 GiB is 107374182400 bytes. **Review change** displays the existing capacity read from the image. **Apply reviewed change** submits a journaled task and grows the file immediately. After starting the VM, extend its partition and filesystem in the guest as needed.

This operation supports exclusive RAW and QCOW2 file disks on writable local storage, including native ZFS share datasets and Unraid exclusive-share links. The VM must be fully shut down. Managed saves, shared or hard-linked disks, backing chains, snapshot references, external data files and unresolved storage ownership prevent growth. Ordinary FUSE user shares cannot establish the same backing-file lock and are excluded. Capacity growth uses sparse allocation and does not reserve all new guest space.

The worker checks the reviewed file identity, pool mount, original capacity and VM definition again before submitting a locked, absolute QEMU resize. Both tools use normal QEMU image locking. If a start wins the race, the resize cannot write the busy disk. If the resize already holds the lock, a competing writer cannot open it. A larger intervening resize cannot be reversed by a stale request. After a timeout or interrupted command, inspect the task and actual disk capacity before retrying. The plugin does not start the VM during this operation. [QEMU image tool](https://www.qemu.org/docs/master/tools/qemu-img.html)

## Metric sources

Advanced VM obtains its own measurements from the local libvirt connection. Each collection round lists VM UUIDs and calls `virsh --readonly domstats --raw --state --cpu-total --vcpu --balloon --block --interface` for each UUID. CPU utilization uses the sum of the individual vCPU time counters when the complete set is available, divided by elapsed time and the vCPU count. Older samples and hosts without those counters use domain CPU time. A source change breaks the line. Assigned memory comes from `balloon.current`. The default cadence is 60 seconds. Samples go to bounded RAM, with optional batched history on the selected telemetry pool. No external usage telemetry is sent.

Unraid introduced **Show VM Usage** in 7.0.0 and corrected the per-VM CPU accounting in 7.3.2. On the inspected 7.3.4 system the native VM Manager had usage enabled with a 3-second interval. Its WebGUI calls libvirt's bulk domain statistics API through PHP. It uses vCPU time for the guest percentage and total domain CPU time relative to host CPU count for the host percentage. The native dashboard channels deliver formatted values keyed by VM name. Advanced VM samples independently by UUID. Different time windows and denominators can produce different percentages. Each monitor has its own enable switch. [Unraid 7.0.0 release notes](https://docs.unraid.net/unraid-os/release-notes/7.0.0/) · [Unraid 7.3.2 release notes](https://docs.unraid.net/unraid-os/release-notes/7.3.2/)

## Runtime controls

Monitoring, ordinary logging and optional history are separate settings. Disabling monitoring cancels in-flight statistics collection and stops subsequent samples/history batches. Existing RAM observations remain available until expiry/restart. Explicit refresh and job verification remain available. Logging off does not remove durable operation records. Debug requires logging to be enabled and expires after 15 minutes without a boot write.

In **VM → Overview → Resource history**, choose **Last hour**, **Last 24 hours** or **Last 7 days**. The choice sets the time axis for CPU, memory, network and disk together. Drag the sample slider or use its arrow keys to inspect a timestamp. The full period combines available RAM with retained observations in the selected telemetry directory. The view updates from RAM at the sampling interval while open. Empty stretches indicate missing measurements. Each time bin shows its last real observation. CPU and I/O rates use neighbouring original samples. Counter resets and device changes interrupt the affected rates. Guest memory used is an estimate from recent balloon statistics. Host resident memory is the QEMU process RSS.

New installations enable persistent history once a validated telemetry or state directory is selected. With no pool selected, samples stay in RAM. Existing installations keep their saved preference. Disable pool writes in **Settings → Persistent history**. When enabled, new samples are written to the selected telemetry destination every **12 hours** by default. In **Settings → Persistent history**, the interval accepts 1–1,440 whole minutes. **Use recommended interval** fills in a value for the saved telemetry destination. Choose **Apply changes** to save it. The plugin suggests 15 minutes for an all-SSD pool, 60 for rotating or mixed SSD/HDD pools, 360 for a separate USB or removable data pool, and 720 for unidentified storage. These are plugin defaults for balancing data loss on restart against disk wake-ups. The boot device is ineligible for history. A different saved pool needs its own recommendation. Before downgrading to a beta that supports only whole hours, select a multiple of 60 minutes and apply.

Under **Telemetry storage**, choose **Use state directory**, a mounted pool, or **Custom directory**. Choosing a pool prepares its private `unraid-advanced-vm-history` directory when you apply. A custom directory must already exist on a supported mounted pool and be private to root. Selecting a separate destination works without configuring the recovery journal. New writes and chart reads use the saved destination. Existing database files stay in place and selecting the original destination makes its samples available again. If the selected pool disappears, writes pause. If the boot stick is the only storage, keep the samples in RAM. Before downgrading to a version without independent telemetry storage, choose **Use state directory** and apply.

The page shows the last successful pool write and the estimated next round in your browser’s local time. The estimate follows the collector’s sampling schedule. A round with no new observations performs no write. The last successful batch time is stored in its SQLite transaction and remains available after restarting the plugin. Older populated databases display their file modification time under a separate label until the first new batch. If an attempted write fails, the next round retries pending observations within the RAM retention and size limits. After a restart, choose any chart period to see the batches already on the pool. Unwritten samples in RAM are lost on restart or when evicted. Browsing history does not enable monitoring, create a database or trigger a write. **Browse saved samples** and **Older samples** inspect the original pool observations in pages of up to 120. **Back to chart period** returns to the combined chart. Operation recovery records remain synchronous.

Open the Overview of a running VM with a configured QEMU guest agent channel to see **Guest information**. The plugin requests the hostname, operating system, kernel release and the IPv4/IPv6 addresses for each interface. Support depends on the guest agent and which commands it permits. An unavailable result is shown explicitly. Guest details stay in the page. While monitoring is enabled, the visible panel repeats the read at the configured sampling interval, at most once a minute. With monitoring disabled it reads once on opening. [libvirt guestinfo](https://libvirt.org/manpages/virsh.html#guestinfo)

Metrics are addressed and retained by VM UUID. Legacy name-keyed development samples are ignored rather than assigned to a possibly different VM. Each collection round uses a read-only libvirt connection, up to four concurrent commands, a 20-second total deadline and a 2 MiB aggregate response budget. A failed or cancelled round does not publish a partially labelled sample. CPU utilization uses the vCPU count in each sample; resets, missing counters and vCPU-count transitions appear as gaps instead of invented zero values. Assigned memory is not guest application memory usage.

Use **Download compatibility report** to obtain versions and advertised CLI options. The same report is available with the installed binary's `--inspect-host` flag. It performs read-only commands, writes the report to stdout and excludes raw XML, host/VM identities, paths and command stderr. Review any separately collected private fixtures before sharing them.

## Build repeatability

Use the pinned Go/Node toolchains, dependency lockfiles and a fixed source tree. `packaging/build.py` fixes owner IDs, file ordering, modes and modification timestamps and strips Go build IDs/paths. Repeatability must be checked for the final source tree; a changed document or translation correctly changes the package hash. CI builds/checks packages without publishing them.

## Hardware inspection and idle history

The VM Hardware tab compares active/saved CPU configuration and explicit PCI assignments. Select **Host hardware** or **PCI assignments** to see current CPU topology, drivers and IOMMU groups. The request reads only allowlisted sysfs attributes; it does not enable monitoring or modify host bindings. Missing data and possible shared-group assignments are labelled. See [Hardware inspection](HARDWARE.md) for the supported device types and limits.

History is opened only when a bounded batch contains new observations. Failed collection and an empty VM inventory do not initialize a history database. Subsequent empty batches neither reopen nor append to an existing database. Monitoring/history disable still stops persistence independently of explicit hardware reads.

## Reviewing CPU, disk and network changes

Hardware, Storage and Network distinguish loaded active configuration from the saved definition. A missing active definition on a stopped VM is shown as unavailable; an individual device present in only one definition is labelled absent in the other. CPU quota/period, disk limits and NIC bandwidth keep unspecified XML values distinct from explicit zero. Host and device identifiers are never translated.

Choose the operation, application mode and target, then enter the value with the displayed units. Targets follow the chosen definition; applying to both requires the target in both and, for disks, matching source/format. Review reads current hypervisor values and shows the VM, target, intended mode, new value, relevant units/options, both affected old values and expiry. Editing any field cancels that review, including while its response is pending. An expired review must be rebuilt before submission.

CPU quota is per vCPU in microseconds, with an explicit period; `-1` means unlimited. Network bandwidth uses KiB/s, disk throughput uses bytes/s and disk operation rates use IOPS. Zero clears the selected limit. Advanced existing rate policies and shared disk throttle groups require a later dedicated editor; this build rejects them. Balloon requested memory and observed allocation can differ while the guest responds. A hypervisor command completing is not proof that a guest accepted the change.

The native manager does not share plugin locks. If it changes reviewed state, the worker refuses an observed stale request; if only the live half has already completed, Tasks reports partial completion and retains recovery locks. Do not submit a duplicate change to resolve uncertainty. Inspect and acknowledge through the recovery workflow.

Live link changes use an explicitly live device update with XML streamed through RAM, avoiding the native convenience command's inactive-domain fallback. No guest network connectivity or live link changes have yet been tested on the owner's VM. All mutation adapters remain experimental and disabled by default.


## Adding and removing network adapters

Open **Network** and select a MAC address. **Remove network adapter** shows the connected bridge or host VLAN, the available modes, and the effect on the running guest and its next start. Choose a mode, review the MAC, network and guest PCI address, then apply. A guest timeout leaves the task available for inspection. Use **Add network adapter** to choose an existing network and a prepared PCI slot for a new link-down adapter. [Network adapters](NETWORK.md) covers eligibility and recovery.

## Local cached beta installation

`packaging/local.py --package <txz> --version <version> --output <plg>` generates a native local-only manifest. Put the matching reviewed package under `/boot/config/plugins/unraid-advanced-vm/` before installing the manifest with the native Plugin Manager. SHA-256 is checked before stopping an existing service. A valid package cache is reused without rewriting it; a missing or corrupt package fails closed. No download/update URL is invented. The Plugin Manager registers the manifest for subsequent boots; actual reboot acceptance still requires a maintenance window.

This route intentionally has no automatic public update source. Public distribution continues to use `packaging/release.py` with actual HTTPS repository/support URLs and CA validation. Removal stops only this plugin and retains configuration, cached package, journals, backups and restored VM data. The plugin never removes VMs during package removal.

## Backup schedules

The Automation tab now saves per-VM backup schedules with explicit stopped or live capture. Definitions use explicit settings Apply, while occurrence claims and watermarks live in a separate `schedules.sqlite` on the state pool. Idle ticks do not write it. No schedules are enabled on upgrade. The existing journal schema is unchanged. See [Schedules](SCHEDULES.md). Before downgrading to a binary without schedule support, remove schedule definitions through this version; older binaries reject the unknown configuration field. Retain the schedule database for later recovery and duplicate protection.

See [backup retention](RETENTION.md) for the per-VM keep setting and interrupted cleanup. See [optical media and consoles](OPTICAL_MEDIA.md) for ISO changes and native viewer access.

## Per-VM snapshot rotation

Choose a state directory on a mounted local pool and enable VM changes to perform storage operations. Under **VM → Snapshots** save the number of managed points to keep, and optionally enable weekdays, time and timezone. Saving a smaller count defers cleanup until the next successful capture. Runtime scheduling and checkpoint records use the pool. Explicit configuration changes are the only schedule writes to the boot device. [Snapshot operations and limits](SNAPSHOTS.md)

## Native task notifications

Open **Settings → Notifications**, enable native task notifications and apply. The switch defaults to off and operates independently of monitoring, ordinary logging and optional history. Completed, failed or uncertain protection tasks and recorded scheduler skips use the host's configured notification channels. Messages contain the event class and a task or occurrence reference. VM names, disk paths, raw diagnostics and guest contents stay out of these messages.

A best-effort worker keeps up to 32 pending notices in RAM. Disabling notifications clears its queue. Restart clears delivery status. Opening **Notifications** shows whether Unraid accepted the most recent submission, the queue filled, delivery failed or the archive location prevented submission. Task outcomes and durable scheduler records remain available even if delivery fails. Before invoking Unraid, the worker checks its configured native archive and unread directories against the live mount table. They must exist on RAM or a direct supported data pool. A missing, ambiguous or boot-device destination blocks submission. The plugin leaves the host notification configuration under the administrator's control. [Native Unraid notifier](https://github.com/unraid/webgui/blob/master/emhttp/plugins/dynamix/scripts/notify)

## Historical tasks

Open **Tasks** for the host or **VM → Activity** for one VM. The recent list prioritizes unresolved recovery and partial changes. VM Activity includes dependency starts that name the guest in their execution order. Choose **Browse task history** to read the retained operation journal in submission order, 50 records per page. Use **Older tasks** and **Newer tasks** to navigate. **Back to recent tasks** restores the previous selection. Scheduled-run links can open an older retained task directly. Completed records expire under the existing journal retention policy. Task history uses the operation pool independently of telemetry and its history switch.

## External NAS and cloud copies

Use **Settings → External backup destinations** for mounted NAS shares and S3-compatible buckets. Central and per-VM Backups provide the same copy and retrieval actions. See [NAS and S3 backup copies](NAS_S3_BACKUP_COPIES.md) for setup, credential storage, read-back costs and interruption recovery.
