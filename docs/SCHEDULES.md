# VM backup and snapshot schedules

Open **Backup center → Backup scheduler → Snapshot schedules** and select a VM. **Open VM schedule** opens that VM’s policy in Automation. The same policy is available under **Snapshots → Snapshot schedule and retention**. Both VM editors link back to the selected VM in the central planner. The selected VM and policy survive saving, browser Back, Forward and reload. Saving the retention count leaves existing snapshots in place until the next successful creation.


Select a backup or snapshot schedule on the left to view and edit its policy. Schedule status reads the last recorded outcomes and next occurrence for that VM and capture type. A skipped run shows its recorded reason. **Open task** follows a submitted occurrence by its durable job ID. Opening these views does not dispatch a schedule.


The scheduler supports one backup and one snapshot schedule per VM. Choose a stopped full backup, a filesystem-consistent live backup or a crash-consistent live backup. Existing schedules retain stopped-full behavior. Each schedule has a local time, IANA timezone and selected weekdays. Creating a schedule grants no shutdown permission. For a running VM, a full-backup schedule can request guest shutdown only after **VM → Backups → Backup downtime** has been explicitly enabled for that VM. The configured per-VM timeout also applies to scheduled jobs. A full backup of an already stopped VM leaves it stopped. Live backup modes retain their selected consistency policy. [Power handling](BACKUPS.md#per-vm-shutdown-permission)

## Shared backup schedules

Open **Advanced VM → Backups → Backup scheduler → New shared schedule**. Enter a unique name, select the VMs, set the time, time zone, weekdays and capture mode, then enable and save. Saving the group applies its settings to all selected members together. Each VM keeps its own downtime permission and retention policy.

A VM can belong to one backup schedule at a time. Moving a VM from its individual schedule requires explicit replacement. To move a VM between shared schedules, remove it from the first schedule before adding it to the second. Removing a member or deleting a schedule keeps its backups. Each VM shows the same group under **Backups → Backup schedule** and **Automation → Backup schedule**. Select **Open shared schedule** there to edit the full group, or **Open VM schedule** in the central planner to return to a member.

Members due in the current minute receive separate execution records. They wait for the worker and start in sequence. At each start the service rechecks the capture requirements, current VM state and downtime permission. A member that fails review gets a reason and the queue advances. An outstanding member expires at the next scheduled occurrence. Changing or disabling its rule invalidates the waiting occurrence. After a service restart, unsubmitted members are marked interrupted and existing tasks are reconciled by ID. Missed runs never trigger catch-up shutdowns.

On an isolated Unraid 7.3.4 host, a shared schedule produced two complete backups of the selected VMs. Their disk contents matched the sources and the third VM received no task. [Test results](../tests/evidence/shared-backup-schedule-2026-11-17i.json)

Older plugin versions do not support shared schedules. Remove shared schedules before downgrading and recreate individual schedules as needed.

## Configure and observe

Choose the state and backup directories first. Under **VM → Automation → Backup schedule** select **Enable this backup schedule**, a time, timezone and weekdays, then **Save backup schedule**. This is an explicit configuration write; editing controls does not write. Other VM schedules and settings are retained. Remove only that VM's definition with **Remove backup schedule**. The interface initially suggests the browser's timezone; confirm it explicitly before saving. Next occurrences are displayed with an explicit UTC timestamp.

Both **Enable service** and **Enable experimental VM changes** must be on for admission. When either is off, due occurrences are skipped with a recorded reason. A disabled per-VM schedule does not admit work. A new, changed or re-enabled schedule starts at a future occurrence. Saving settings never immediately starts a backup. Each admission rebuilds and revalidates the selected capture-mode review, including source state, mount identities, ownership, dependency support and space; changing a destination does not authorize new unsupported behavior.

The schedule activity shown on the VM or global Backups & Snapshots settings shows next occurrences, skipped/interrupted submissions and task IDs. A submitted occurrence is not a successful backup: follow its durable task through copy, verification and publication. The current activity view shows up to 100 recent matching records. Recorded diagnostic reasons and identifiers remain English; controls use native English/Dutch catalogs.

A VM in the wrong power state, an unsupported configuration, missing/full pool, active task or resource conflict prevents admission. An individual schedule skips an overlap. A shared schedule waits for the worker as described above. Capacity is checked before each copy. Cleanup follows the per-VM retention policy separately for stopped and live sets.

## Schedule disk snapshots

Select **VM → Snapshots → Snapshot schedule and retention**, set the count and timer, then save the policy. The state directory is required. Overlays live beside the VM disks, and scheduled snapshots use the same reviewed operation as manual captures. The backup destination is independent. A snapshot and backup for the same VM have distinct occurrence keys and calendar watermarks. A conflict at a due time skips that occurrence and records the reason. Open the task to verify capture and oldest-point cleanup. [Snapshot retention](SNAPSHOTS.md)

## Schedule a restore test from UpCloud

Open **Backups → Backup scheduler → Scheduled restore tests**, then choose a VM. **VM → Automation → Scheduled restore tests** edits the same policy. Choose a configured S3 destination, verification profile, maximum backup age, weekdays, time, timezone and verification window. A new policy starts disabled. The initial values are Sunday at 03:00, a seven-day age limit and a two-hour window.

At the scheduled time the worker selects the newest completed stopped-VM full backup for that VM at the selected destination, using its original capture timestamp. A test shares the existing storage worker and can wait for it until the deadline. Pool space and guest memory are checked before download. The disposable guest uses a fresh identity, isolated networking and the chosen guest checks. A running test may complete after its deadline. A restart reconciles submitted work and skips missed starts.

The status panel shows the next test, pending deadline, overdue time and latest successful scheduled test. Enable **Settings → Notifications** for native warnings and recovery messages. A missed or failed test opens one incident at the deadline. Later missed tests keep that incident open. Only a verified scheduled boot and cleanup for the same policy close it. Delivery failures are retried using the same event ID. While delivery is unavailable the latest transition for each VM is retained. A crash between native delivery and acknowledgement can cause redelivery of that event.

Deadlines, incidents, pending notifications and successful test times use the operation pool. Removing or disabling a policy retires its watch. A new destination or guest check starts a new watch.

## Clock and restart behavior

Schedules use civil calendar days, not fixed 24-hour durations. The first occurrence of a repeated wall-clock time is selected once; a nonexistent time during a forward clock transition is skipped. Selected weekdays are evaluated in the schedule's explicit timezone. Tests include Europe/Amsterdam's one-hour transitions and Australia's half-hour Lord Howe transition. Resolution follows Go's [timezone and interval APIs](https://pkg.go.dev/time); the executable embeds a [timezone database fallback](https://pkg.go.dev/time/tzdata).

The task service checks every ten seconds. Individual schedules require the scheduled minute to still be current when source review finishes. Shared schedules must claim each member during the scheduled minute. Delayed or overdue occurrences are recorded as skipped and the next future occurrence is calculated directly. Several missed dates are represented by one skipped record, not an unbounded queue. On service startup, already-due occurrences are skipped even if that minute has not ended. Timezone gaps are skipped during next-occurrence calculation, rather than creating a separate execution record.

A per-VM calendar watermark and atomic occurrence key prevent repeating a processed date after a clock rollback, rule edit or service restart. A forward jump skips overdue dates. Removing and recreating a schedule does not erase its existing watermark. Restore the original state directory after a storage outage; do not delete schedule records to force a retry.

## Durable admission and recovery

Scheduler state is in a separate `schedules.sqlite` beside `operations.sqlite` on the selected direct pool. Native settings remain small configuration on the boot device. The schedule database uses pinned pool access, schema/application identity checks, EXTRA synchronous transactions, a 16 MiB database limit and a 32 MiB limit including side files. It checks at least 8 MiB of free pool capacity before writes. Up to 100 scheduled backup VMs and 100 scheduled snapshot VMs and 1024 retained schedule watermarks are supported. The newest 1000 completed submission records are retained; claimed records are never pruned. The existing task journal owns operation reservations, execution state and resource locks.

Registration/rule edits write one watermark. A due occurrence durably claims its key and advances the next occurrence in one transaction **before** enqueueing the scheduled operation. Task submission uses that key for idempotency. After a crash or uncertain outcome write, reconciliation looks up the existing job: it links a confirmed task, or records an interrupted submission. It never repeats submission or copying. If lookup/storage is unavailable, reconciliation remains blocked and activity reports the error.

There is no distributed transaction across the two databases. The claim-first protocol intentionally prefers a skipped/interrupted occurrence over duplicate execution. It does not claim every due occurrence will run through a crash. The existing recovery task remains authoritative if copying was interrupted.

On Unraid 7.3.4, beta 2026.11.15p recovered a scheduled full backup after worker loss during checksum verification and after a simulated host reset during disk conversion. In both tests the service reported an incomplete set and left Windows stopped. Open the affected task in **Tasks** to check the VM and backup before a manual start. If the VM state changes afterward, inspect again before acknowledging the task. [Windows acceptance test](../tests/evidence/scheduled-downtime-2026-11-15p.json)

For a VM using ACPI, the shutdown timeout limits how long the backup task waits. If the guest is still running at the deadline, the task stops before copying and reports **Recovery required**. A guest that ignores the power button keeps running. A guest that handles the button later can still shut itself down after the deadline. The timed-out task does not restart it. Use the affected task in **Tasks** to check the current power and backup state. [Agentless Linux ACPI test](../tests/evidence/scheduled-acpi-2026-11-15p.json)

Idle ticks do not change either configuration or schedule database content/timestamps. No schedule database is created when no schedules are configured. Monitoring, ordinary logging and telemetry history remain independent: scheduler correctness records are not usage telemetry. Pool loss stops admission; there is no RAM/root/boot fallback. The scheduler has no external listener, cron file, host script or automatic network download.

Application-specific backup, notifications and startup dependency graphs with readiness tests require further milestones.

Scheduled backups honor the VM’s separately saved [retention policy](RETENTION.md).

## Planned recovery options

The shared scheduler and each VM's backup schedule show the file, disk and whole-VM recovery routes for the selected capture mode. The preview uses the saved libvirt definition. Disk ownership, storage availability, snapshots and guest readiness are checked again at execution. Only a successful boot test confirms bootability.

Under **VM → Backups → VM backup policy → Backup downtime**, mark **This VM uses BitLocker** for a known encrypted guest. This is an administrator declaration, independent of permission to shut down. UEFI or a TPM also prompts guidance about firmware recovery. For a live or incremental point the disks can be recovered, while a whole-VM restore requiring UEFI variables or TPM state needs a supported stopped full backup. Use a verified VHDX and unlock the volume in Windows for BitLocker file recovery.

**Use stopped full backup** changes the draft. A shared shortcut applies to all selected VMs and requires existing shutdown permission and a compatible full-backup profile for every member. Save the schedule to apply the choice. Editing a shared member opens the shared schedule. Each VM retains its own downtime policy.

The packaged planner was tested with a running Secure Boot Windows guest with an active BitLocker system volume and a second BIOS guest definition with a RAW disk. The WebGUI checks covered both planning screens, explicit shutdown permission, a mixed-permission group and an unsaved mode change. [Simulator results](../tests/evidence/schedule-recovery-2026-11-21c.json)

### Open a saved backup schedule

In **Backup center → Backup scheduler**, select the schedule and choose **Open VM schedule** beside a member. From that VM, **Open shared schedule** opens the common editor. A save updates all members. Browser Back and Forward return to the selected schedule and VM, including after a rename. Opening an old VM link after removing that member shows that the schedule is unavailable for that VM.

### External copy and S3 restore test schedules

In **Backup center → Backup scheduler**, select **Scheduled external copies** or **Scheduled restore tests** and choose a VM. **Open VM schedule** opens its matching editor under **Automation**. **Open in backup scheduler** returns to the same VM and schedule centrally.

Each VM has one slot per schedule type. Changing the destination or time keeps its link valid. Saving changes updates either view. Browser Back, Forward and reload preserve the selection. If the selected VM disappears, the central picker shows its UUID as unavailable until you choose another VM.
