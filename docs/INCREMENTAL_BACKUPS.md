# Incremental disk backups

Installed beta **2026.11.17o** adds reviewed capture, schedules, a shared central/per-VM catalogue and reconstruction to an independent full set. Its central/per-VM WebGUI options and snapshot blocking were checked on the owner's server. Local candidate **2026.11.17p** adds [complete-chain cleanup and automatic rotation](INCREMENTAL_RETENTION.md). No production checkpoint or incremental backup has been created. The native tests use disposable disks inside a networkless simulated host.

## User workflow and limits

1. Choose **Backups → a VM → Create backup → Incremental disk backup**, or the same action in that VM's Backups tab.
2. Select **New full base**, or a completed incremental parent. Review the consistency policy and reserved working space, then create the point. The first capture contains every writable disk in full; subsequent captures transfer changed blocks.
3. Open a point in either backup view. Both show the same identity, parent, chain length, stored bytes and reconstructed capacity. The central/VM links preserve the selection.
4. Choose **Review independent full backup → Reconstruct full backup** to create a new, independently checksummed version 1 disk backup. Open the resulting set for file recovery, external copy or supported VM restore. The original chain is retained. Reconstruction does not define or start a VM.
5. Central shared schedules and individual VM schedules offer crash-consistent or filesystem-quiesced incremental capture. An automatic first run creates a full base; subsequent runs continue the newest completed point. Neither mode authorizes shutdown, even when the VM has a separate shutdown permission.

Only a running persistent VM with supported exclusive file-backed **QCOW2 writable disks**, matching active/saved disk mappings and a verified empty snapshot inventory is admitted. Existing native and plugin snapshots are preserved and block incremental capture. RAW, shared/external backing arrangements and unknown checkpoints are rejected. Filesystem consistency requires a responding, thawed guest agent and the existing independent thaw watchdog. There is no silent downgrade to crash consistency.

These are **disk-only points**: guest memory, UEFI variables and TPM state are not synchronized. Reconstructed sets inherit existing live-disk restore restrictions (currently isolated supported BIOS guests); they are not complete UEFI/TPM replacement recovery sets. Guest boot and file-state checks passed for the disposable Linux BIOS fixture and a Windows 10 build 19044 BIOS/Q35 fixture. See the [guest boot qualification](BACKUP_QUALIFICATION.md). A TPM-bound Windows system requires a complete stopped backup for synchronized recovery.

## Chain durability and retention

Dependent points use private `inc-<id>` directories, separate from existing independent `set-<id>` backups. Intent is recorded durably before side effects. Each point contains saved XML, versioned metadata, full RAW base images or sealed delta artifacts, and a completion marker published only after artifact and reconstruction verification. The selected direct pool is revalidated throughout work. RAM holds sockets, finite command output and transient checkpoint XML. No new recurring boot-device write is introduced.

The full transitive ancestor chain is required. Legacy full-backup retention cannot select an `inc-*` directory. Installed o preserves all points. Local p adds separately reviewed whole-chain cleanup, checkpoint retirement and opt-in scheduled base rotation; see [retention and interrupted cleanup](INCREMENTAL_RETENTION.md). Synthetic-base consolidation is not implemented. Do not manually remove individual point directories. Admission stops at 64 tracking checkpoints, 64 chain points, 32 disks, repository entry limits or insufficient space. Tracking checkpoints consume QCOW2 metadata space in the source images.

A checkpoint is not itself a completed backup. Missing/unusable tracking state requires a reviewed new full base and never invalidates stored restore data. Configuration or disk identity changes prevent continuation from an incompatible parent. Plugin disk-chain changes are blocked while a recorded chain has tracking checkpoints. Native VM Manager edits cannot share plugin locks and are checked again before the next capture.

A failed or interrupted capture is retained as incomplete, requires task inspection and is never replayed automatically. Its owned export is ended only after verifying ownership. Inspection observes the point, checkpoint, active domain job and thaw status. A fresh manual review may continue from the last completed point. Automatic continuation stays blocked while incomplete points remain; acknowledgement of a task is not deletion of that point or automatic resumption. Local p provides a separate whole-chain retirement workflow; incomplete capture cleanup remains manual inspection work.

Reconstruction and verification currently require full-image scratch space and full pool reads/writes. Incrementals reduce capture transfer and retained artifact bytes, **not** all pool I/O. Standalone copies use the reconstructed set. Local beta 2026.11.21a also offers direct dependent transport to NAS and S3.

## Data format and implementation

`internal/incremental` implements a bounded read-only Unix NBD client negotiating the exact `qemu:dirty-bitmap:<name>` context. It verifies read-only export status and virtual size, validates framing/cookies/context IDs and reads dirty extents only. It exposes no TCP listener, host NBD device, write command, bitmap reset or automatic reconnect. Cancellation closes the socket and I/O has finite deadlines.

`AVMDEL02` binds disk target/capacity, all-disk boundary, parent ID, parent manifest, reconstructed parent SHA-256 and checkpoint. A bounded canonical header precedes ordered data/explicit-zero records and a final terminator. SHA-256 seals the entire stream, including metadata and zeros. Interrupted writers obtain no usable seal. Reconstruction accepts only a separate empty regular output, verifies the parent, rejects overlaps/truncation/trailing data, applies zeros, syncs and reads back the result.

Version 2 points validate the entire base-to-target chain, exact dependency hashes, stable VM identity and disk mapping, distinct IDs and increasing timestamps. Publication rechecks ancestors against the reviewed records. Older v1 readers cannot misinterpret a delta as a standalone disk backup. Materialization creates a new v1 `live-disks` set with independent artifacts and checksums.

## Validation

- Unit/contract tests: malformed NBD replies, cancellation, unchanged capture without data reads, changed and explicit-zero blocks, wrong/missing/corrupt parents, unknown schemas, cyclic chains, damaged deltas, unsafe output, pool loss and interrupted materialization. Job-engine tests cover admission, idempotency and durable terminal outcomes. Full retention preserves incremental ancestors.
- Native isolated Unraid 7.3.4 kernel, QEMU 10.2.3 and libvirt 12.2.0: two 16 MiB QCOW2 disks, full plus two incremental boundaries, 128 KiB dirty per disk including 64 KiB zeros. Each delta is 65,953 bytes. Reconstructed SHA-256 matches a separate full read of the same boundary.
- A nested QEMU stop/start between points preserves tracking. An interrupted stream cannot publish. The complete coordinator and job engine create a full base, incremental child and independently verified full set. Injected failure after boundary creation leaves an incomplete point, ends the owned export and blocks scheduling. A reviewed manual continuation succeeds. Removing its tracking checkpoint blocks another capture but still allows reconstruction from stored artifacts.
- Browser tests exercise both backup views, exact-point navigation, parent selection, live snapshot explanations, review invalidation and explicit reconstruction submission. Shared schedule modes use the existing scheduler and per-VM visibility.
- The owner's production Windows VM, disk chain, native snapshot and settings match the baseline after lab cleanup. The production host was not rebooted.

See `tests/evidence/incremental-workflow-2026-11-17.json` and the native test for precise scope. This is an initial beta, not evidence of guest boot recovery, sudden host power-loss survival, 7.2/7.4 checkpoint compatibility or snapshot coexistence. Those remain qualification gates.

References: [libvirt backup XML](https://libvirt.org/formatbackup.html), [libvirt checkpoints](https://libvirt.org/formatcheckpoint.html), [libvirt incremental backup internals](https://libvirt.org/kbase/internals/incremental-backup.html), [QEMU NBD extensions](https://www.qemu.org/docs/master/interop/nbd.html).

## Verify a restore point

Select a base or dependent point in either Backups view and choose **Review chain verification → Verify incremental chain**. The worker follows the parent manifests, verifies the configuration and stored disk artifact checksums for every ancestor, then rechecks chain identity. The task records the result in the operation journal. A mismatch fails the task. An interruption leaves the result unverified and the check can be started again. Verification reads the backup pool and needs no disk-image reconstruction space. Guest bootability requires a separate restore test.

## Transfer and recover a dependent point

From a selected incremental point in either Backups view, review its copy to an S3 or mounted NAS destination. The transfer includes every required ancestor and verifies existing immutable chunks before reuse. A point is published only after independent payload readback and its completion marker. Missing ancestors, mismatched descriptors and damaged chunks block a successful recovery. The transfer never deletes a remote ancestor.

Open the destination's incremental points, select the required point, and review retrieval. The worker reconstructs an independent local backup, checks each disk and publishes the new set after all checks pass. Local source points can be absent. Use the resulting set for the supported file recovery or isolated VM restore. Existing automatic external-copy schedules select standalone full sets. Direct dependent transfer is currently reviewed manually. Remote chain pruning and synthetic-full consolidation require separate policies.

Each remote point has its own `chains/<point-id>/` directory or S3 key prefix. `transport.json` records the original source, point manifest and parent descriptor digest. Numbered `part-*` objects carry configuration or disk bytes. `complete.json` binds the final descriptor digest. The reader follows and validates the entire base-to-tip chain before accepting the selected point. When inspecting the bucket manually, retain the whole chain including its completion records.
