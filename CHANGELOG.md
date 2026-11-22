# Changelog

## 2026.11.22r — Resume maintenance after a readiness timeout (beta)

- See each guest’s maintenance timeline in Tasks and Activity. Recheck readiness, review the remaining guests and confirm a linked startup task. Running guests keep their current instance.
- Remove missing guests from a maintenance selection and see what each startup readiness check measures.

## 2026.11.22q — Confirmed maintenance runs (beta)

- Review downtime and confirm one durable task for the displayed VMs. Graceful shutdown runs in reverse dependency order. Startup waits for the configured readiness checks and identifies guests left off after a timeout.

## 2026.11.22p — Maintenance preview (beta)

- Select several local VMs to review pending hardware differences, dependent guests, stop and start order, readiness checks and task conflicts. The preview only reads host state.

## 2026.11.22o — Native tab selection for deep links (beta)

- Open Advanced VM on the first visit or reload of a plugin link, including when Unraid last displayed Virtual Machines or VM Usage Statistics.

## 2026.11.22n — Shared schedule membership (beta)

- When revisiting a shared backup schedule from a VM that has left it, show the schedule name and explain that the VM is no longer a member.

## 2026.11.22m — Shared schedule navigation (beta)

- Keep the reading position for each VM when moving between a shared backup schedule and its members with browser Back and Forward.

## 2026.11.22l — Schedule history scroll position (beta)

- Restore the saved reading position when returning to a schedule after another editor refreshes its settings.

## 2026.11.22k — Central backup scheduler (beta)

- Choose a schedule in the central sidebar or mobile picker to see its VM membership and editable settings. Saved snapshot, external copy and restore-test schedules have their own entries.
- Preserve the selected schedule, reading position and list positions when saving or navigating through browser history.

## 2026.11.22j — Restore the open backup details (beta)

- Return to the same expanded backup contents and verification details when browsing history or reloading the central workspace.

## 2026.11.22i — Central backups and tasks (beta)

- Select a backup or task in the sidebar or the compact mobile picker. The selected record appears directly below the toolbar, with host-wide backup coverage beneath the workspace.
- Preserve the selected record and reading position across history navigation and keep the list anchored during task updates.

## 2026.11.22h — VM protection and activity workspace (beta)

- Browse VM snapshots, backup sets, schedules and tasks in the contextual sidebar. Narrow layouts use a labelled selection menu.
- Show snapshot and backup facts above recovery actions. Review backup operations separately and follow task results and related resources from the same workspace.

## 2026.11.22g — Progressive transfer inventory and component settings (beta)

- Open Import / Export immediately and choose a source while the directory scan runs. The selected file or VM has a bookmarkable address.
- Hardware, Disks and Network show component facts followed by individual settings that can be expanded for editing.

## 2026.11.22f — Narrow native WebGUI layouts (beta)

- VM rows grow to fit live readings and memory reporting controls in native themes. The VM name stays clickable on narrow screens. Long host fingerprints wrap in Settings.

## 2026.11.22e — Consistent host and VM workspaces (beta)

- Narrow panes use a section picker for host resources, backup sets, schedules, templates and VM activity. Wide panes retain the selectable list. Selecting the current item again keeps the open editor.
- Task and recovery details use aligned labels and values. Backup coverage, forms and tables share compact spacing across native themes.

## 2026.11.22d — Redesigned VM Summary (local beta)

- View guest identity, an address, configured resources and attached devices beneath the live readings. Expand the address list for every interface and CIDR reported by the guest agent. Platform details include the full VM UUID.
- Open a specific disk or adapter from its summary row. Power, console and native Unraid links are grouped beside the VM name.

## 2026.11.22c — VM summary and hardware navigation (local beta)

- The VM summary shows live CPU, memory and network readings above its configuration. Keyboard inspection of historical samples continues through updates.
- Hardware and Settings reopen the selected section after browser Back, Forward and reload. Narrow windows use section pickers. Settings drafts follow category navigation until you apply or discard them.
- Saving assigned vCPUs or startup and maximum memory shows the job outcome beside the editor. The editor reads the saved values back. Its task link opens the matching VM activity.

## 2026.11.22b — VM memory reporting (local beta)

- The inventory and memory chart show Unraid’s host-side memory estimate alongside guest-reported usage. Expand the guest reading in a VM row or open Hardware → Memory to inspect reporting and enable or disable it for the current boot. New guest readings appear at the monitoring interval.

## 2026.11.22a — VM inventory and live readings (local beta)

- The inventory shows CPU, guest memory and incoming and outgoing traffic for each VM alongside its assigned resources. The host summary and VM rows share one RAM feed. Filters and keyboard focus remain in place during updates. On narrow screens the list displays the readings beneath each VM name.

## 2026.11.21q — Snapshot links in open tasks (local beta)

- Tasks and VM Activity check whether the selected task’s snapshot still exists. If it disappears, its link is disabled in place. An unavailable catalogue is retried automatically.

## 2026.11.21p — VM discovery in Tasks (local beta)

- Tasks recognizes newly registered VMs while the page is open. A snapshot task opens the recorded checkpoint as soon as its VM becomes available. Inventory checks run independently of monitoring.

## 2026.11.21o — Live snapshot availability (local beta)

- An open timeline checks for changes while visible. Removing the selected snapshot or its VM shows an inline explanation and keeps the originating task accessible through browser Back.

## 2026.11.21n — Backups and snapshots in the task journal (local beta)

- Open the recorded local backup or managed snapshot from Tasks and VM Activity. Back and Forward retain the task and recovery point. A restore task opens the chosen snapshot, including when multiple VMs use the same snapshot name. External copy tasks can open the exact standalone set or incremental point on their destination after local retention.

## 2026.11.21m — Devices in the task journal (local beta)

- Open the disk or network adapter recorded by a task from Tasks or VM Activity. Browser history and Back to task preserve the original selection. A missing or ambiguous device has an explanation in the task details.

## 2026.11.21l — Task navigation (local beta)

- Open a journal task in Tasks or in the Activity view of a participating VM. Browser Back, Forward, reload and bookmarks keep the selected task ID, including older journal entries.

## 2026.11.21k — Snapshot timeline navigation (local beta)

- Select a snapshot in the VM timeline and reopen it with browser Back, Forward, reload or a bookmark. If the snapshot is missing, its link opens an unavailable message and keeps the remaining timeline accessible.

## 2026.11.21j — Snapshot schedule navigation (local beta)

- Open the same snapshot policy in Backup center, VM Automation or the VM snapshot timeline. Saving a time or retention change keeps the selection, including after browser Back, Forward and reload.

## 2026.11.21i — External copy and restore test schedule navigation (local beta)

- Open a VM’s external copy or S3 restore test schedule from the central planner and return directly from VM Automation. Saving, browser Back and Forward, and reloading keep the schedule type and VM. A missing VM is identified in the planner.

## 2026.11.21h — Backup schedule navigation (local beta)

- Open a shared backup schedule in the central planner or from any member VM. Saving, renaming, reloading and using browser Back or Forward preserve the selected schedule. Old links identify removed schedules or changed membership.

## 2026.11.21g — Backup selection and browser history (local beta)

- Open a backup in its source VM from Backup center. Back and Forward retain the backup set, source VM and central filters. Reloading either view rechecks the repository and shows when a selected set is unavailable.

## 2026.11.21f — Keep the selected VM disk (local beta)

- Open a pool's disk reference, review and save a disk change in place, and open its task when needed. Browser Back and Forward restore the pool and VM disk selection.
- Recheck the VM and image path when returning to a disk. A removed or replaced image has no editable controls in its old history entry.

## 2026.11.21e — VM navigation (local beta)

- Open Virtual machines, Resources and Backup center from the host bar. Each VM has a section menu beside its details. Narrow panes use section and device selectors.
- Bookmark a VM adapter by UUID and MAC. Back and Forward preserve the selected adapter and the originating resource or filtered inventory.
- Changing the network connection keeps the reviewed job beside the adapter. View task opens the VM activity record. A confirmed change refreshes the saved connection.

## 2026.11.21d — Live workload on the central VM overview (local beta)

- The VM list now shows workload CPU, guest memory and inbound/outbound network rates from the latest local RAM samples. Each metric shows how many active guests contributed. Updating the readings keeps the search box, filters and open creation form in place.
- Preserve the libvirt balloon timestamp used to decide whether guest memory readings are current.

## 2026.11.21c — Recovery options in backup schedules (local beta)

- See file, disk and whole-VM recovery per selected VM before saving a backup schedule. The central and per-VM views use the saved domain configuration and each VM’s existing downtime policy.
- Declare BitLocker in Backup downtime. The stopped full backup shortcut updates the schedule draft and requires existing permission for every affected VM.

## 2026.11.21b — Per-destination recovery files (local beta)

- Download and import a versioned S3 recovery file containing the destination location, key and fingerprint. The file can be used on an empty replacement host with separate S3 credentials. Existing hexadecimal key files remain readable.
- New encrypted destinations require distinct keys. Existing configurations remain readable on upgrade.

## 2026.11.21a — External recovery and Windows file recovery (local beta)

- Copy an incremental point and its required ancestors to a mounted NAS or an S3 destination. Retrieve a point as a new independent disk backup after local chain loss. Both Backups views use the same reviewed jobs.
- Optionally encrypt S3 objects before upload using an operator-held recovery key. Existing destinations retain their settings.
- Export a sector-verified Windows recovery disk for read-only attachment on a Windows workstation. A cold original-identity restore requires explicit confirmation that the source cannot automatically start.
- See [backup qualification](docs/BACKUP_QUALIFICATION.md) for the guest, storage and release-line evidence.

## 2026.11.19d — S3 copy retention (local beta)

- Set a destination-specific limit per VM. Preview retained, protected and eligible copies, their sizes and the reason for each decision in Settings or in central or per-VM Backups.
- Optionally clean older copies after a verified copy to the same destination. The worker checks retained payloads, outstanding recovery, bucket versioning and provider enforcement of conditional deletion. Interrupted cleanup is reported in Tasks.

## 2026.11.19c — Cloud transfer progress and bandwidth (local beta)

- Follow S3 uploads, retrievals and restore-test downloads in Backups, Tasks and VM Activity. Each task reports its current phase, estimated time remaining, measured payload speed and independently verified bytes.
- Set a shared upload and download limit per S3 destination, with an optional daily window in a selected timezone. Existing destinations default to unlimited.

## 2026.11.19b — Scheduled cloud restore tests (local beta)

- Configure one restore test per VM from the central backup scheduler or VM Automation. Choose the S3 destination, eligible backup age, local weekdays and time, verification window and guest check.
- Track overdue tests on the operation pool across service restarts. Enable Unraid notifications for a warning when verification is late and a recovery message after the next successful scheduled boot and cleanup.

## 2026.11.19a — Disposable cloud restore tests (local beta)

- Review available restore pool space and guest memory from an external backup set in central or per-VM Backups. Download and checksum a fresh test copy, boot a transient VM without network adapters, and remove its files after testing.
- Choose guest OS verification or the Windows Secure Boot, software TPM and BitLocker check. Both backup views show the same successful restore test date after cleanup.

## 2026.11.18g — Copy destinations and VM protection history (local beta)

- Add, edit and test SMB/NFS, S3-compatible or paired Unraid destinations from the central copy scheduler or VM Automation. Saving a destination preserves the scheduling draft.
- See the latest local recovery point, last verified outbound copy and last successful isolated restore boot separately in central Backups and each VM’s Backups tab. Dates open the source set or the corresponding task. The last successful copy and boot records survive ordinary task expiry.

## 2026.11.18f — Platform profiles and backup maintenance (local beta)

- Prepare a stopped BIOS VM for native Unraid UEFI, add a software TPM 2.0, or edit its guest interface. Configure guest NUMA cells and host placement. Assign or remove complete VFIO-bound GPU/audio groups and edit PCI option ROM exposure.
- Schedule copies of the latest completed local full set to a paired host, NAS or S3 destination. Open the same per-VM policy from the central scheduler or VM Automation.
- Export folders as verified TAR archives and verify a selected incremental chain and all its ancestors without reconstructing a full disk.
- Compact the VM overview, collapse configuration forms and retain the position of the resource charts when changing their time range.
- Report Fedora runtime properties and recognize the Fedora system-emulator location. Native Unraid 8 installation still requires its plugin SDK and qualification on the actual platform.

## 2026.11.18e — Windows hardware qualification and storage guards

- Reject NIC queues for the generic virtio-net model before submission. Explain the supported virtio model and allow an explicit paired model/queue edit.
- Check disk storage identity and Btrfs attributes before admitting direct-I/O tuning. Refuse checksummed Btrfs images and offer buffered alternatives without changing inode flags.
- Add isolated Windows I/O-thread scope, reference-protection, continuous I/O and cold-boot verification scenarios. Record failed storage qualification separately from passing operation checks.
- Installed and checked on the owner’s Unraid 7.3.4 host. The running Linux VM, stopped Windows VM and existing Windows snapshot passed the installation comparison.

## 2026.11.18d — Hardware editors and prepared PCIe capacity

- Add component-specific saved editors for CPU/topology/features, disk tuning, adapter model/MAC/queues, native metadata, memory backing, timers, watchdog, existing display/input/audio and supported standalone USB controllers. Preserve unrelated XML and credentials, and expose pending differences.
- Reserve free Q35 root ports while stopped, retaining existing device addresses. Recognize native secondary hd* VirtIO disks and validated exclusive-share/ZFS child-dataset image locations.
- Add live/saved power-event policies and I/O-thread creation, tuning and removal with independent scope verification and recovery inspection. Block removal of referenced threads.
- Rename stopped VMs while retaining UUID/data paths, refusing name collisions, managed saves and snapshot catalogues.
- Keep firmware/TPM conversions, mixed USB/PCI controller transformations and unqualified memory layouts guarded. Live disk growth still requires the grow-only host API.
- Local beta only. See the hardware expansion plan and results for qualification; no production VM changes or public upload are part of this build.

## 2026.11.18c — Connected NIC hotplug and live macvtap changes

- Prefer live-and-saved network changes on supported running VMs. New adapters connect immediately by default, with an explicit option to keep the link disconnected.
- Reconnect macvtap/bond/VLAN destinations live, including bridge/direct conversion, preserving MAC, PCI address, model and link state. Explain the brief connection interruption and required guest hot-unplug support.
- Recognize existing conventional PCI bridges and i440fx slot 2. Retain explicit preparation guidance when no live-capable slot is available.
- Journal detach, attach and saved-update stages; verify actual connections and preserve external edits. Interrupted work requires inspection and is never replayed automatically.

## 2026.11.18b — Direct VM power controls

- Start, gracefully shut down and resume directly from Power, with inline progress and automatic state refresh on the current VM tab.
- Confirm restart, pause and dependency startup in a compact inline prompt. Explain saved hardware changes and list dependency order.
- Retain durable plans, CSRF protection, idempotency and state checks. Reattach running tasks after reload, suppress duplicate clicks and require task inspection after uncertain outcomes. No automatic forced shutdown or reset.

## 2026.11.18a — Direct optical media controls

- Replace separate ISO insert/eject review forms with one CD-ROM media card: native ISO picker, Load ISO and an accessible eject icon. Actions stay on Storage and refresh the observed media after verified completion.
- Explain live, live-and-saved and next-start scope for the selected drive. Show differing active/saved media and keep drive removal inside Drive settings.
- Retain server-side validation, CSRF, immutable plans, pool journals and independent verification. Prevent duplicate submissions, cancel unsubmitted work after navigation and require task inspection for uncertain/partial outcomes. Never force guest eject or replay automatically.

## 2026.11.17q — ISO media on ZFS share datasets

- Accept read-only ISO media on genuine, directly mounted ZFS datasets inside a local pool, including read-only datasets. The same validation serves CD-ROM insertion, adding optical drives and the VM installer wizard.
- Bind reviews to the file, pool and every intervening dataset identity. Reject missing pools, foreign or stacked mounts, boot-device aliases, symlinks, hard links and ZFS snapshot-directory paths. Writable disk and recovery storage guards remain unchanged.
- Explain supported ISO locations at each media picker. The original ISO is never resized, copied or modified.
- Verified saved/live/both insertion, media replacement and ejection on an isolated Unraid 7.3.4 kernel with writable and read-only ZFS datasets. ISO checksums remain unchanged.

## 2026.11.17p — Complete incremental chain retention

Review old complete chains centrally or per VM, retaining verified newer bases and all needed branches. Retire owned libvirt checkpoints individually, quarantine exact files and explicitly resume interrupted cleanup after task inspection. Add a separate opt-in VM policy for scheduled full-base rotation and whole-chain retention (suggested two chains, seven points). Unknown references, incomplete captures, damaged survivors or pool drift block deletion. No recurring boot-device writes. This candidate is local; requested 2026.11.17o is installed and its central/per-VM incremental options are verified.

## 2026.11.17o — Initial incremental disk backups

Create a full QCOW2 base and capture subsequent changed blocks through libvirt checkpoints. Review the same dependency chain centrally and per VM, schedule continuation, and reconstruct an independent full disk backup for supported restore, file recovery or external copy. All ancestors are preserved. Existing snapshots, RAW disks, missing checkpoints and incomplete scheduled captures are blocked with guidance. Windows boot qualification and incremental UEFI/TPM recovery remain pending. This version is installed; chain pruning is added by the local p candidate.

## 2026.11.17n — Isolated file recovery

Browse clean ext4 and NTFS volumes from verified local RAW/QCOW2 backups, centrally or per VM. Export an ordinary file to a new restore-pool directory with independent checksum verification. A temporary, unprivileged VM isolates filesystem parsing from the host. Encrypted volumes, unsupported images and unsafe paths are blocked. Interrupted output stays incomplete and is never replayed automatically. Installed and verified centrally and per VM on the owner’s server.

## 2026.11.17m — NAS and S3 backup destinations

Configure mounted SMB/NFS shares and S3-compatible HTTPS storage for verified external backup copies. Browse and retrieve the same sets centrally or per VM, preserving the original identity and recovery artifacts. Credentials stay separately on the local state pool. Conditional publication, checksum verification and reviewed interruption recovery prevent silent overwrite or local fallback after a lost share. Tested with real SMB and a simulated S3 endpoint in an isolated kernel; actual NFS and cloud-provider qualification remain pending.

## 2026.11.17l — External backup copies

Copy a completed backup to a paired Unraid host from central backup management or the VM’s Backups tab. Transfers use a separate restricted SSH identity, preserve the original manifest and verify every artifact before completion. Interrupted tasks require inspection; a fresh copy review resumes whole files already received. Incoming copies stay outside automatic local retention. This first copy backend does not support generic NAS or cloud storage.

## 2026.11.17k — Bonds and macvtap in the network overview

Select network bonds, direct host interfaces and macvtap devices to see the VM adapters using them. Trace VLAN and macvtap parents, distinguish active connections from saved settings and open the matching adapter. Custom macvtap names and disappearing runtime devices are recognized from host metadata.

## 2026.11.17j — Central storage and network overview

Select a local pool, bridge or VLAN to see its VMs and device attachments. The overview distinguishes current use from the saved configuration, shows empty resources and links directly to the matching VM device.

## 2026.11.17i — Shared backup schedules

Select multiple VMs in one named backup schedule. Each selected VM links back to the same schedule in Backups and Automation. The scheduler backs up members in sequence and checks each VM’s own downtime and retention rules.

## 2026.11.17h — Central backup management

Manage backup schedules, retention, downtime and manual backups in the host Backups view. See the latest completed set per VM, search the repository and switch between the host and VM views with the same item selected.

## 2026.11.17g — Task journal navigation

Browse retained journal records in Tasks and VM Activity. Recent VM activity now includes older VM-specific tasks and dependency starts even on busy hosts. Schedule links can open a retained task by ID.

## 2026.11.17f — Advanced VM settings icon

Show the Advanced VM logo on the System Settings tile and in native page titles. The Settings tile and Plugin Manager use the same export from the editable vector artwork.

## 2026.11.17e — Plugin Manager listing

Use standard Unraid title styling, a short description and a local plugin icon. The Community Applications listing uses the same artwork.

## 2026.11.17d — Store package cleanup

Install only the WebGUI, service, required runtime files, licenses and the short Plugin Manager description. The interface identifies this release as a beta. Development documents and test material stay in the source repository.

## 2026.11.17c — Host platform detection

Identify Fedora, Fedora-derived uCore hosts and newer Unraid versions before installing the 7.x package or starting the service. The read-only platform report works without root, libvirt or a configured pool. General settings and downloaded diagnostics include the detected platform.

## 2026.11.17b — USB device eligibility

Reserve devices with vendor-specific USB interfaces for the host. Their USB class does not identify their function. The reason is shown next to the selected device.

## 2026.11.17a — Storage editing and recovery validation

- Disconnect secondary SATA and SCSI disks while retaining the original file. Move a stopped guest's disk between free controller ports. Remove optical drives and empty removable controllers.
- Compare the running and next-start configuration in VM Overview. Review boot priority, CPU scheduling weight and eligible USB assignments in Hardware.
- Create an installation VM from ISO with a Linux or Windows profile, or make an independent full clone of a supported stopped BIOS guest.
- Capture a complete stopped recovery point from Snapshots. Backups can stage a disconnected copy, register it and verify its boot through the guest agent.

## 2026.11.16x — Storage controllers and device creation

- Group disks and optical drives by their libvirt controller and address, including separate active and saved locations.
- Create RAW and QCOW2 disks on a selected pool, attach existing images, add SATA or VirtIO SCSI controllers and provision empty or ISO-backed CD-ROM drives.
- Offer common capacities and custom units for disk growth, creation and VM memory. Place power actions in a single dropdown.

## 2026.11.16w — Guest addresses for console clients

- Use the same guest-agent connection as Overview to resolve the VM address for RDP files and guest WebUI links.

## 2026.11.16v — VM controls and console menu

- Start, gracefully shut down, restart, pause and resume the selected VM with a reviewed task. Edit its saved display title, description and native autostart. Open hardware editors directly from Overview.
- Choose inline or new-window browser consoles, desktop Remote Viewer, RDP and configured guest WebUIs according to the host and the VM.

## 2026.11.16u — Automatic information panels

- Read guest information, guest-reported capacity, host hardware and host inventories when their panels open. With monitoring enabled, the visible panel refreshes without resetting draft edits.
- Show recent RAM logs, notification delivery, schedule status, existing pairing information and recovery inspection on opening the relevant section. Key creation, recovery actions and integrity checks still require an explicit action.

## 2026.11.16t — Native path inputs

- Open the Unraid file tree by clicking a directory, disk image or ISO path input. A folder click fills the field while keeping the tree open for deeper navigation. A file click fills the field and closes the tree.

## 2026.11.16s — Storage selection

- Choose a mounted data pool or an existing private telemetry directory in Persistent history. Existing installations continue using the state directory until a separate location is applied.
- Browse storage and provisioning directories, disk relocation destinations, virtual disk images and ISO media in the WebGUI.

## 2026.11.16r — History write status and pool recommendations

- Show the last committed pool write and the next scheduled round in Persistent history. Retain the last successful timestamp across restarts.
- Allow whole-minute intervals from 1 to 1,440. Suggest an interval using the saved pool’s verified member devices. A dedicated USB data pool is offered a six-hour interval. The Unraid boot device is excluded.

## 2026.11.16q — Pool history by default

- New installations enable pool history with a 12-hour write interval. Collection stays in RAM until a validated state pool is configured. The preference can be switched off before selecting a pool. Upgrades keep the saved preference and interval.

## 2026.11.16p — Chart periods and guest information

- Choose the last hour, 24 hours or seven days for all four VM charts. Read retained state-pool history after a restart, including when monitoring is off. The default history write interval is 12 hours.
- Read the guest hostname, operating system, kernel release and IPv4/IPv6 addresses by interface on demand.

## 2026.11.16o — VM overview and performance history

- Group VM identity, host, uptime, configuration, disks and network adapters in the Overview. Save plain-text notes per VM.
- Chart CPU, memory, network and disk rates using UUID-scoped libvirt statistics.
- Keep disk attachment and removal available while the Windows balloon driver changes the observed memory allocation.
- Write optional history to the state pool every 12 hours by default, with the interval configurable independently of sampling.

## 2026.11.16n — Attach and disconnect virtual disks

- Show application modes for the selected disk, target and PCI slot. Check the image and its references before enabling review.
- Support saved-only VirtIO attachments and removals on fixed Q35 slots. Guest hot-unplug is verified before changing the saved definition.

## 2026.11.16m — Remove a network adapter

- Select a bridge, access-VLAN or direct/macvtap adapter to see its removal modes and the effect on guest connectivity.
- Remove eligible devices live, from the saved configuration or from both. An exclusive PCI slot without hotplug support permits saved removal.
- Verify asynchronous unplug against the reviewed VM instance and adapter before altering the saved configuration.

## 2026.11.16l — Network adapter attachment

- Open Network on a running VM with direct interfaces and inspect the full adapter pane.
- Choose an existing host bridge, direct interface or VLAN while adding a VirtIO adapter. See prepared slots, live availability and next-start options immediately.
- Verify the live tap and host connection as well as the requested VLAN, MAC, PCI slot and initial link state.

## 2026.11.16k — Live bridge and access VLAN changes

- Switch a running VirtIO, E1000 or E1000e adapter between Linux bridges, set a single access VLAN on a VLAN-filtering bridge, or restore the bridge default.
- Choose live-only, live and saved, or next start in the adapter pane. Direct/macvtap connections show the full stop/start requirement.
- Verify the host tap, VLAN and domain instance at execution. Inspect live and saved outcomes after interrupted changes.

## 2026.11.16j — Editable VM hardware and provisioning libraries

- Edit assigned startup and maximum memory, fixed vCPU counts and an existing adapter's host bridge or VLAN interface. Preview, save and verify the persistent configuration for the next full VM start.
- Select a published template, source backup, transfer file or source VM to see its details, available actions and prerequisites.
- Open the selected VM directly in Unraid's native configuration editor for advanced hardware layouts.

## 2026.11.16i — Global settings

- Select a category to compare its editable settings with the saved host values and see which prerequisites apply. Template and provisioned VM directories have their own category.
- Inspect saved pool destinations on demand. Keep pending edits when switching categories and review all changed categories before applying them together.

## 2026.11.16h — Automation and activity menus

- Select a backup schedule, snapshot schedule or startup prerequisite. Each schedule has its own next run, history and conditions. A linked execution opens the matching task.
- Select jobs by journal ID in VM Activity and host Tasks. Status updates preserve the selected task and its review while unrelated jobs change. Startup ownership conflicts and recovery restrictions appear beside the relevant action.

## 2026.11.16g — Recovery menu labels

- Wrap long record names, dates and policy labels in the native Unraid sidebar.

## 2026.11.16f — Snapshot and backup selection

- Browse restore points with a device-style menu. The selected record shows its recovery modes, cleanup policy and blocking conditions. Opening the tab reads metadata once.
- Show the disks and recovery state declared by a completed backup, its retention status and the snapshots preventing original-UUID registration. Creating backups and changing policies have separate entries.

## 2026.11.16e — Native select controls

- Keep the selected value and dropdown arrow visible when Unraid applies its fixed control height.

## 2026.11.16d — Storage and network device menus

- Select a disk, optical drive or adapter to see its settings and operation-specific restrictions. Each review belongs to the selected device and application mode.
- The device list includes active-only and saved-only devices. New attachments have their own menu entries.

## 2026.11.16c — Native theme layout

- Keep hardware tables and controls inside each card when the Unraid theme applies its own text wrapping and root font size.

## 2026.11.16b — Device selection and settings navigation

- Selecting a disk checks its growth conditions and lists matching snapshot names before enabling review. The read-only check repeats when the target changes.
- Hardware and Settings use a full-width section menu. Controls explain prerequisites, valid inputs and application scope.

## 2026.11.16a — Offline disk growth

- Grow an exclusive RAW or QCOW2 disk on a fully stopped VM, including on Unraid 7.3.4. The preview shows the current image capacity. Growth takes effect on disk immediately.

## 2026.11.15p — Restore capacity check

- A restore now counts verified disk and firmware copies toward the space already allocated. The final capacity check reserves the remaining metadata space before publishing the staged files.

## 2026.11.15o — Native Unraid display devices during recovery

- Retain the native Unraid QEMU launcher, VNC sharing policy and supported local QEMU clipboard/mouse channel when recovering a full backup. Preserve supported guest RX filter settings on restored network interfaces. Reject external endpoints and unknown channel extensions at review.

## 2026.11.15n — Backup downtime and original-identity recovery

- Give individual VMs explicit permission for graceful shutdown during manual and scheduled complete backups. Configure the shutdown timeout in the VM’s Backups tab.
- Stage complete backups under the original UUID and name. Verify files before switching registration and retain the previous XML and storage. [Backup and recovery guide](docs/BACKUPS.md)
- Identify the local libvirt metric source in Monitoring settings. [Metric sources](docs/OPERATIONS.md#metric-sources)

## 2026.11.15m — Power-loss recovery

- Flush source autostart removal before unregistering a moved VM. Commit operation checkpoints and schedule claims with SQLite EXTRA synchronization on the selected pool. The previous beta could lose the most recent checkpoint or restart the source after it had disabled autostart. [Recovery procedure](docs/OFFLINE_RELOCATION.md)
- Add a cold-boot test with two independent simulated hosts. Compare both registries, guest boot markers and the recovered journal stage at handover boundaries. [Stable release gates](docs/STABLE_RELEASE_READINESS.md)

## 2026.11.15l — Offline host relocation

- Move supported stopped guests over pinned SSH with reviewed disk and bridge mappings, durable transfer receipts and explicit recovery after an interruption. Source files are retained and destination autostart is off. [Operator guide](docs/OFFLINE_RELOCATION.md)

## 2026.11.15k — Host overview and Windows hot-add verification

- Display local and pinned remote inventories on demand. Pair dedicated SSH credentials, restrict the remote command to a versioned read-only protocol and report disconnected or duplicate hosts individually. [Setup](docs/HOSTS.md)
- Verify Windows DIMM additions through a fixed guest-agent CIM query and show the tested Windows CPU limitation at review. Verified SSD-to-data and return pivots under continuous Linux guest writes. [Acceptance](docs/HOTPLUG_RELOCATION.md)

## 2026.11.15j — Settings on the native WebGUI

- Send the native form token and independently verify a plugin-specific header. Unraid 7.3.4 consumes both standard inputs in its PHP prepend. Reload the plugin page after updating.

## 2026.11.15i — Live CPU, RAM and disk relocation

- Show active and saved hotplug capacity per VM. Prepare a stopped VM and add live vCPUs or memory with independent guest-agent verification.
- Mirror an eligible running disk to a reviewed pool directory. Verify live and saved paths, retain the original and offer inspected recovery for interrupted moves. [Operator guide](docs/HOTPLUG_RELOCATION.md)

## 2026.11.15h — Offline VM transfers and cloud-init guest validation

- Export stopped VMs to a portable versioned set. Import verified sets, standalone RAW/QCOW2/VMDK/VHDX images and supported single-VM OVF packages into independent stopped domains.
- Add a separate pool-backed transfer directory, reviewed import/export actions and recovery inspection. Validate SHA-256/SHA-512 OVF manifests and compare external images after conversion.
- Verify template first boot over isolated public-key SSH in Debian 12.15. Boot a reimported UEFI guest and verify its TPM-sealed payload and firmware variable.

## 2026.11.15g — UEFI and software TPM recovery, templates and startup

- Capture supported stopped swtpm 2.0 state, UEFI firmware, variables and disks together. Recheck staged TPM state before defining an isolated recovery VM.
- Publish generalized BIOS templates and deploy independent VMs with fresh identities, disconnected links and optional local NoCloud initialization.
- Configure startup prerequisites and finite readiness checks per VM. Opt in to array startup or review a manual dependency run from Automation.

## 2026.11.15f — Restore a selected snapshot

- Restore every managed writable disk on a stopped VM to a chosen disk checkpoint. Keep the previous contents in a named pre-restore point, verify logical disk equality and preserve the VM UUID.
- Inspect interrupted restores and finish verified registration or close unswitched staging through Tasks. Keep staged images after an interrupted operation.
- Stage supported BIOS live backup sets as isolated VMs with a fresh identity, verified independent disks and a separate definition review.
- Opt in to native Unraid notifications for protection outcomes and skipped schedules. Notification queues and delivery status use bounded RAM.

## 2026.11.15e — Per-VM snapshot schedules and rotation

- Keep multiple managed disk snapshots per VM on Unraid 7.3.4. Configure weekdays, local time, timezone and keep count in the Snapshots tab.
- Retire excess managed points after verified creation. Check ownership and references before each merge and unlink. Preserve unresolved state for inspection after an interrupted rotation.
- Recognize the previous beta's single-point ownership records and keep independent backup and snapshot execution histories.

## 2026.11.15d — Live disk backup and external snapshots

- Add crash-consistent and guest-quiesced libvirt pull backups, guest thaw supervision, per-mode retention and optional live backup scheduling.
- Create one external disk checkpoint across supported running-VM disks. Verify ownership, commit and pivot each disk before retiring an overlay on Unraid 7.3.4.
- Show reviewed actions in the VM tabs and retain uncertain results for inspection. Add Linux/ext4, multi-disk and interrupted-cleanup integration coverage.

## 2026.11.15c — Backup retention and optical media

- Add per-VM opt-in retention for new manual and scheduled stopped-VM backups. Enforce the keep count only after a verified replacement. Preserve unmanaged sets and recovery sources.
- Record retirement stages on the state pool and expose interrupted cleanup in task inspection.
- Add reviewed ISO insertion, replacement and ejection on supported optical drives, with separate live and saved verification.
- Open a running VM's native graphical console from its detail page.

## 2026.11.15b — Scheduled stopped-VM backups

- Add per-VM time, IANA timezone and weekday schedules under Automation, with explicit saving and native English/Dutch controls.
- Admit only already stopped, supported VMs through the existing reviewed backup engine. Never stop or start a VM implicitly; skip conflicts and overdue slots.
- Record occurrence claims and calendar watermarks durably on the selected pool before enqueueing. Reconcile interrupted submissions without replay, including the two-database commit gap.
- Add DST gap/fold, half-hour timezone, clock rollback, restart, pool-loss, idle-write and browser regression tests. No schedules are enabled by an upgrade.


## 2026.11.15a development beta

- Added checkpointed stopped-VM backups, offline chain flattening into independent RAW images, configuration/UEFI capture, source drift checks and durable publication. Unsupported dependencies are refused.
- Added verified isolated recovery staging, new VM identities, network isolation and a separately reviewed definition step that leaves the VM stopped with native autostart disabled. Existing VM files and definitions are preserved.
- Added independent restore destinations, recovery controls, English/Dutch messages and a native cached-package-only local beta installer. No automatic update endpoint is fabricated.
- Verified a real 30 GiB QCOW2-backed test VM backup and staged RAW recovery on Unraid 7.3.4, including independent image comparison and unchanged original VM state.
- Reduced repeated mount parsing during checksum reads while retaining pinned descriptors, periodic checks and mandatory final validation.

## 0.1.0-dev / 2026.11.15

- Added an explicit per-VM snapshot timeline with native/libvirt identities, known-format validation, dependency availability and allocation observations. Unknown data stays visible and read-only.
- Added pool-only backup repository primitives: immutable versioned intent, bounded streaming, SHA-256 readback, durable completion markers and incomplete-set retention. No VM backup job is exposed yet.
- Added host/per-VM read-only backup inventories with separate completion, integrity and restore-validation presentation.
- Added reviewed asynchronous backup integrity tasks, durable idempotent submission, metadata/mount drift checks and interrupted-check inspection without replay. VM changes can remain disabled. Native intact/corrupt synthetic-set tasks passed.
- Added failure, corruption, path/identity, native synthetic-pool and browser tests. Native metadata checks and 366-message English/Dutch/fallback checks pass on 7.3.4; 26 browser fixtures pass. Real VM backup/restore and snapshot mutation remain unimplemented.

## 0.1.0-dev / 2026.11.14

Initial local development foundation. Native pages and authenticated gateway, modular frontend, static task service, guarded pool storage, durable jobs, bounded RAM monitoring/logging, optional paginated pool history with read-only access, English/Dutch catalogs and experimental scalar VM operation adapters.

Includes reproducible package tooling, publication metadata generator, dependency notices, CI definition and local failure/gateway/browser tests. No public release, complete Unraid host acceptance or completed backup/snapshot/provisioning workflow is claimed.

UUID-based metric continuity, bounded collector concurrency, expired-buffer cleanup on reads, and gap-aware CPU/assigned-memory display. Host acceptance remains pending.

Limited native daemon/PHP/translation smoke test passed on Unraid 7.3.4. Disk-growth availability now reflects the host's grow-only guard support instead of offering an action that preview will reject.

Separate state and backup destination settings, with overlap/mount validation and no implicit data movement. Missing unchanged pools no longer block a no-op Apply or disabling monitoring. Backup jobs remain unimplemented.

Native page integration uses the System Settings category, explicit HTML rendering and content-versioned assets so reproducible package timestamps cannot leave an old frontend cached after updates.

The supervisor exposes a failed state after its restart budget is exhausted; the authenticated gateway explains this failure while the daemon is unavailable. Explicit startup resets the bounded retry sequence.

Manual native package installation/reinstallation/removal, native page and locale contracts, isolated event hooks and restart-budget failure/recovery passed on Unraid 7.3.4. Temporary package/runtime data were removed; the designated VM and existing operation journal were unchanged. Full Plugin Manager and browser/theme acceptance remain pending.

State-directory changes now refuse to abandon unfinished or uncertain operations, including after service restart or disable. Existing journals are checked in read-only mode without database initialization; unknown schemas and missing recovery storage block switching. Local regression tests and isolated native SSD-pool checks passed with existing VM/journal data unchanged.

Read-only Hardware tab: active/saved CPU mode, topology and pinning; explicitly loaded host CPU/PCI/driver/IOMMU information; potential active/saved assignment overlaps with incomplete-data warnings. Native sysfs, stopped-VM summaries and 203-message translation checks passed on 7.3.4. Local browser fixtures cover keyboard, Dutch and narrow light/dark presentation.

History opens only for new observations; failed/empty collection rounds perform no history initialization or empty-batch writes. Storage checks preserve read-only superblock options, reject ambiguous mount stacks and recheck ownership/permissions. Links inherit readable theme colors.

Per-field active/saved CPU quota, disk and NIC views, scope-aware targets and immutable expiring change reviews. Edited forms discard pending/stale responses; worker preflight compares observed values and refuses drift before or between live/persistent updates. Basic limit editors reject advanced policies and shared groups. Native saved-state read/review contracts passed without VM changes; live/guest acceptance remains pending.

Live NIC link updates stream native-generated device XML through RAM stdin with an explicit live flag, preventing the native convenience command from falling back to saved configuration after VM shutdown. Local stop/restart and preserved-fragment tests pass; native read-only XML generation is verified. No temporary device XML or recurring boot writes are introduced.

Native translation validation now compares every catalog value in English, Dutch and fallback modes (236 messages). The build rejects native-INI key delimiters that could silently drop a source message.


### Network adapter development checkpoint

- Added reviewed bridge VirtIO adapter attach/detach with explicit live/config scopes, prepared i440fx/Q35 PCI slot checks, MAC ownership checks and VM/MAC locks.
- Added explicit host bridge inventory, link-down defaults and immutable frontend reviews with English/Dutch messages.
- Added bounded asynchronous removal verification and preserved exact device XML. Uncertain outcomes retain recovery records without replay.
- Fixed sysfs inventory to ignore non-interface control files such as `bonding_masters`.
- Verified a native saved-only add/remove cycle on the designated stopped 7.3.4 test VM, restoring its original XML exactly. Running-guest hotplug remains unvalidated.

### Disk device development checkpoint

- Added an existing-image RAW/QCOW2 VirtIO attachment/removal editor with explicit scope, secondary targets and prepared PCI slots.
- Added pool/file identity, image metadata, shared-source and conservative snapshot-catalogue guards. The initial blanket catalogue guard was superseded by the read-only reference adapter below.
- Durable plans now carry disk identity through submission and recovery, with physical-file locks and live instance checks. Asynchronous removal never deletes the image or retries automatically.
- Local checks and 20 browser fixtures pass. Native read-only image inspection and snapshot rejection pass on 7.3.4. Live native disk hotplug acceptance remains pending.


### Snapshot references and native saved disk acceptance

- Replaced blanket snapshot rejection with bounded read-only ownership checks across active/saved domains, libvirt snapshots, known 7.3.4 native QEMU catalogues and offline backing chains. Unknown/shared/missing/changed dependencies remain blocked. Active image layers are never opened with qemu-img.
- Added duplicate/nested-field rejection, catalogue size/read budgets, physical-file alias checks, active-chain coverage and drift rechecks without catalogue or recurring boot writes.
- Fixed secondary-disk eligibility when libvirt orders a newly added disk before an explicitly bootable disk. Boot disks and `vda` remain protected, with first-disk protection when no explicit disk boot order exists.
- Verified fresh RAW/QCOW2 saved-only add/remove cycles through four durable jobs on the stopped 7.3.4 test VM. Original XML and image content matched afterward. The initial positional-rule failure was cleaned up by a separately reviewed detach, with recovery records retained.

Package assembly excludes hidden workstation metadata and refuses symlink inputs.
