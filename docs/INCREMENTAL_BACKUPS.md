# Incremental backup data plane

Status: initial implementation and isolated native validation, not an available backup mode. Installed beta 2026.11.17n continues to create independent full sets. The new code is not referenced by production job admission, scheduling, catalogues, restore or retention. No production checkpoint is created. It must not be enabled by merely adding a UI button.

## Implemented contract

`internal/incremental` provides a bounded, read-only Unix NBD client and a versioned dependent disk stream. It negotiates the exact `qemu:dirty-bitmap:<name>` metadata context from a libvirt-owned pull backup, verifies export capacity and read-only status, and reads dirty extents only. There is no TCP listener, NBD kernel device, write command, bitmap reset or automatic reconnect. Cancellation closes the socket; operations also have finite I/O deadlines. The eventual coordinator must verify ownership of the libvirt boundary throughout capture.

The `AVMDEL02` stream has a bounded canonical JSON header followed by ordered data or explicit zero records and a final terminator. It binds the source disk target and capacity, shared multi-disk boundary, parent set, parent manifest checksum, reconstructed parent disk checksum and parent checkpoint. Payload reads are split at 64 KiB boundaries. Dirty zero ranges are real changes, not omitted holes. The sealed stream checksum covers the header, record metadata, data and terminator. An interrupted writer receives no usable seal.

Reconstruction requires a separate empty regular file. It verifies the parent image digest, validates ordered non-overlapping ranges and counters, applies zero records over existing parent data, rejects incomplete/trailing/corrupt data, syncs the result and returns its readback SHA-256. The eventual publisher must compare this with the point's independently recorded image digest and keep any failed output incomplete. Reconstruction currently copies the entire parent and therefore needs full-image temporary space and pool I/O, even though capture reads only changed guest blocks.

Version 2 point metadata is deliberately separate from the existing version 1 full-set manifest. A point covers every disk at one boundary. Chain validation requires the complete base-to-target sequence, exact manifest digests, unchanged VM identity and disk mappings/capacities, distinct IDs and monotonically increasing creation times. Chains are limited to 64 points and 32 disks. The returned ancestor IDs are preservation/copy dependencies, never deletion candidates. Point validation alone is not proof that artifacts exist or are durable; publication still needs an integrated repository transaction.

## Verified behavior

The native test boots a disposable networkless Unraid 7.3.4 kernel and uses a private embedded libvirt driver. It creates two 16 MiB QCOW2 disks, makes one full all-disk boundary with a checkpoint, and then two incremental boundaries with new checkpoints. Test writes use QEMU's monitor on the disposable disks only. Production VM operations never receive a monitor passthrough endpoint.

For each incremental point and disk, 128 KiB are dirty, including 64 KiB explicitly written as zeros. The stored delta is 65,953 bytes including metadata. Reconstructed disks match an independently read full image from the same boundary byte for byte by SHA-256. A deliberately interrupted capture produces no usable seal and a fresh capture of the same boundary succeeds. The nested QEMU process is stopped and started between the two incremental rounds; checkpoint-backed capture still works. Reconstruction reopens persisted files, without relying on in-memory capture state. Missing bitmap contexts are rejected.

Unit tests additionally reject malformed NBD framing, wrong context IDs/cookies, oversized or overlapping ranges, gaps, cancelled reads, wrong ancestors, changed mappings, unknown versions, cyclic chains, malformed headers, corrupt/truncated/trailing payloads and nonempty or aliased output files. An unchanged point reads no guest disk bytes. The complete existing local test suite also passes.

These tests do not establish guest OS boot recovery, sudden power-loss bitmap validity, coordinator crash recovery, snapshot coexistence, RAW active-source support or compatibility across every supported Unraid release. The fixture writes known disk patterns, not a Windows installation. All isolated runs powered down and their owned files were removed after logs were saved.

## Required before enabling the mode

1. Add capability checks for actual libvirt/checkpoint support and QCOW2 bitmap health. Missing, inconsistent or uncertain checkpoints require a new full base; never silently advance the last successful point.
2. Integrate all-disk checkpoint creation, freeze/thaw policy, ownership checks, durable intent, pool reservation, timeout reconciliation and completion publication with the job engine. A failed capture may leave a checkpoint; its cleanup must be a separate verified operation.
3. Persist versioned points in a separate guarded namespace. Independently verify/reconstruct each completed point and protect all required ancestors before existing retention can run. Reject cycles and changed parents during every critical transition.
4. Add central and per-VM creation, chain status, space estimates, restore selection and scheduler options. Materialize a verified independent recovery set for existing restore and file recovery paths.
5. Implement ancestor-aware external copy/retrieval and safe synthetic-full consolidation before allowing automatic pruning of dependent sets.
6. Test journal interruption, full targets, missing/corrupt ancestors, checkpoint loss after an actual isolated QEMU crash, snapshot interaction, cancellation, and Linux/Windows boot restoration. Preserve existing full-backup behavior and the original protected VM throughout qualification.

References: [libvirt backup boundaries](https://libvirt.org/formatbackup.html), [checkpoint metadata](https://libvirt.org/formatcheckpoint.html), [incremental backup internals](https://libvirt.org/kbase/internals/incremental-backup.html), [QEMU dirty bitmap NBD context](https://www.qemu.org/docs/master/interop/nbd.html), [NBD protocol](https://github.com/NetworkBlockDevice/nbd/blob/master/doc/proto.md).

[Recorded native evidence](../tests/evidence/incremental-data-plane-2026-11-17.json)
