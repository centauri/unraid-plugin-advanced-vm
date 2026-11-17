# Recovery procedures

## Boot-test a recovered guest

Select the completed set under **Backups** and use **Isolated restore** to stage it. Open **Test restore** for that set to review registration and then the boot test. Both steps are also available from the completed restore tasks. The test requires a fresh, unchanged registered copy, a separate UUID, disconnected networking, native autostart disabled and a guest-agent channel. It checks the actual guest OS response and the running libvirt instance. A successful test leaves the isolated copy running for inspection. A timeout requires inspection and keeps the boot unconfirmed. The procedure does not certify application health.

**Backup contents and verification** shows separate timestamps for an integrity check and a confirmed guest boot when their matching tasks are available in the journal view. Original-UUID registration and isolated boot validation are different workflows.

A stopped browser does not cancel a task. A successful command exit does not prove a guest accepted a change. A failed or timed-out command may have applied it. Do not retry an uncertain resize, detach, pivot, restore or snapshot operation blindly.

## Current scalar-operation recovery

1. Keep the selected pool and `operations.sqlite` intact. Do not remove resource locks or reset the database.
2. Restore the original mounted pool and directory identity if storage disappeared. Never create the missing path on the root filesystem as a workaround.
3. Restart the plugin service if its crash budget was exhausted. Interrupted records become recovery-required; no change is replayed.
4. In Tasks, inspect the current outcome. The service reads the VM and independently checks the requested live/saved values. Unknown or mismatching results stay visible.
5. Compare the observed result with guest behavior. Disk capacity growth still requires separate guest partition/filesystem expansion. Balloon targets may not be reached without guest cooperation.
6. Acknowledge only after inspection. Acknowledgement records a manually resolved failed task and releases its locks. It does not roll back a live change, shrink a disk or restore XML.
7. If another change is required, create a fresh preview against the current configuration and submit a separate operation.

For a live-and-save operation, a live success followed by saved failure is partial completion. Never restore the pre-operation full domain XML automatically: native Manager or another actor may have changed unrelated fields.

## Full pool or database failure

The journal uses synchronous transactions and keeps a preallocated pool reserve for an outcome write. Exhausting that reserve or losing the filesystem blocks admission. The previous intent remains authoritative recovery evidence. Preserve the database and any existing rollback journal together. Stop the service before a forensic copy. Do not delete database side files or run ad-hoc SQL updates against a running service.

An older binary refuses a newer schema. Downgrading the executable is not a database migration. Versioned migration backups and tested upgrade paths must be delivered with the first schema-changing release.

With DELETE journals, 2026.11.15m uses EXTRA synchronization for durable operation and schedule records on the selected pool. It flushes the directory entry removed by a commit. If a task was interrupted on an earlier build, inspect the actual source, destination and native autostart before deciding how to proceed. [SQLite durability modes](https://sqlite.org/pragma.html#pragma_synchronous) · [Offline move recovery](OFFLINE_RELOCATION.md)

## Protection and provisioning workflows

Use the staged recovery procedure for stopped UEFI/TPM sets. Damage to firmware or TPM artifacts blocks registration. The source backup and source VM remain available. Managed snapshot restore records a pre-restore point. Interrupted provisioning and startup require explicit review in Tasks. Live disk relocation remains a later milestone. [Backup recovery](BACKUPS.md) · [Snapshot recovery](SNAPSHOTS.md) · [Provisioning and startup](PROVISIONING.md)

## Changing recovery storage

An explicit change or clearing of **State directory** checks the existing journal before saving settings. Active, partial, recovery-required and unknown task states, as well as retained resource locks, prevent the change. This check reads the full journal rather than the first displayed task page and applies before a task engine has been opened after restart. Disabling the plugin does not bypass it.

If the old pool or directory is missing, unreadable, corrupt or has an unsupported schema, restore access before selecting another directory. Orphan database side files also require inspection. The check uses SQLite read-only mode and never initializes or repairs a database. No-op Apply and disabling monitoring/logging with the same state path remain available. A completed journal permits an explicit switch; its records stay at the old location and are not migrated or deleted automatically.


## Pending network removal

A successful detach submission can still be pending inside the guest. The task polls for actual device absence and does not resubmit removal. If the guest stops/restarts, refuses unplug or exceeds the verification deadline, inspect both active and saved adapters before acknowledging the task. Do not infer that a timeout restored the adapter or that live-only removal changed its saved definition. [Network adapters](NETWORK.md) describes the exact supported topology and recovery boundary.


## Backup repository records

A `set-<id>` directory without a valid matching `complete.json` is incomplete or invalid; it is never automatically promoted or deleted. Preserve it and its intent for inspection. A valid completion marker establishes only the recorded manifest, not current artifact integrity or successful VM restore. The current UI cannot restore or prune these sets, and the writer is not connected to a VM backup coordinator yet. See [repository publication and interruption](BACKUPS.md) for file roles and limits. Do not hand-edit completion records to mark failed copies as successful.


Interrupted backup integrity tasks retain their reviewed set identity. Selecting the task reads its metadata. To verify file contents, start a fresh integrity check. The original VM need not exist. Acknowledge the observation to close the interrupted task as failed, then request a fresh integrity review if needed. A previous successful task is a dated observation, not proof that subsequently changed files remain intact.

## Backup and restore interruption

Checkpointed protection tasks retain uncertain state after interruption. Inspect through Tasks. For backups, inspection reports whether a set is absent, incomplete, invalid or metadata-complete without recopying or asserting integrity. For staging, it reports whether recovery files reached the ready marker. For definition, it checks the new VM identity and stopped/isolation state without replaying `define`. Acknowledgement only closes the uncertain task; it never deletes files or VM definitions.

Restore pool access before inspecting missing destinations. Do not repeat a job ID or overwrite an incomplete directory. New reviews allocate new staging identities. Defining a staged recovery requires its original backup manifest, and verifies every staged artifact again. A running or changed recovery VM cannot be treated as a verified stopped definition merely because the earlier command returned successfully.


## Interrupted live disk backup or external snapshot

Inspect the task stage, running domain instance and storage identities before any recovery. For a live backup, inspect the guest filesystem freeze status, libvirt backup XML, export socket and scratch filenames against the recorded task. The watchdog attempts thaw independently. Confirm that the correct instance is thawed before acknowledging a filesystem-consistent job. An incomplete set has no verified consistency classification. Never abort a different domain job.

For a snapshot, record each target from both active and inactive domain XML, the backing chain, any active block job and the matching native catalogue entry. Check the durable checkpoint and intent files in the selected state directory. A mix of original bases and overlays after pivot requires operator reconciliation. Preserve every remaining base and overlay until all active/saved paths, catalogue records and other references are accounted for. Restore access to the same pool if it went missing. Do not start a new commit, rerun the failed task or remove files based on their names. Acknowledgement is refused while states disagree. A VM that was stopped after the interruption may need specialist offline inspection. No cleanup job is automatically replayed.

An interrupted rotation can leave different backing chains on different disks while the VM continues running. In Tasks check the affected point, per-disk chain observations, native catalogue and unresolved intent. The state pool holds the ordered points in `checkpoint-<uuid>.json` and the current transition in `checkpoint-<uuid>-intent.json`. Compare both domain definitions, block jobs and the catalogue against those records. Preserve the intent through diagnosis. Clearing a schedule or restarting the service cannot restart or complete a merge. After some interior commits the oldest point may already have been lost on those disks. Treat the set as uncertain until every disk and dependent point has been reconciled.

## Interrupted restore to a selected snapshot

Leave the VM stopped and retain the old and staged disk files. Restore access to the same mounts first. Open the affected task in **Tasks**. Inspection compares the reviewed original definition, selected point, verified new disk identities, actual mapping, native catalogue and pool ownership. The pool retains a separate verification receipt before the persistent definition switch.

- **Close interrupted restore and retain staged files** appears when the original definition and source chain still verify. It closes the failed attempt and releases its matching intent. Any temporary images remain on the disk pool for reference-aware cleanup.
- **Finish verified snapshot registration** appears when the saved definition already points to every verified restored disk. It completes any missing catalogue or ownership registration for the pre-restore point. It does not repeat disk copying or change the definition.
- If inspection cannot establish either outcome, the job continues to hold the resources. Preserve the receipt, journal, intent and all chain files for investigation. Forcing a generic acknowledgement cannot release a divergent chain.

The recovery button is tied to the inspection revision. Reload the inspection if any observed state changes.

The service keeps the disk verification receipt until the terminal task update is durable. If the daemon stops after the terminal update, an unreferenced receipt can remain on the state pool. It cannot trigger a new restore.
