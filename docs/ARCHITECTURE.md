# Architecture and API v1

```mermaid
flowchart LR
    B[Native WebGUI and local TypeScript] --> P[Authenticated PHP gateway]
    P -->|root-only Unix socket| S[Go service]
    S --> V[Native virsh / libvirt / QEMU]
    S --> R[Bounded RAM buffers]
    S --> J[Pool operation journal]
    S --> H[Optional pool history]
    S -->|changed explicit Apply only| C[Small boot configuration]
```

## Ownership

Libvirt is authoritative for actual VM configuration. Plugin configuration owns organization and policies. A domain read produces raw active/inactive XML for revision checking and a typed summary for display. Implemented mutations use specific virsh operations and never reserialize the full domain. Unknown XML namespaces and unrelated metadata therefore remain outside plugin ownership.

`cmd/avmd` owns service startup and shutdown. `internal/server` owns API contracts; `jobs` owns intent, state transitions and serialization; `journal` owns SQLite transactions; `virt` owns the finite command adapter; `storage` owns mount/path checks; `telemetry` owns bounded buffers and optional history. `protection` owns bounded backup manifests, pool-only staged publication, read-only inventory and integrity primitives; it routes reviewed integrity tasks and separate checkpointed stopped-backup, isolated staging and definition workflows. `host` produces a read-only compatibility report and explicit bounded sysfs hardware inventory. Frontend types, DOM helpers, API transport and translation are separate modules under `web/src`.

## Transport

The service accepts HTTP over `/run/unraid-advanced-vm/api.sock`, mode 0600, in a root-owned 0700 RAM directory. It opens no TCP listener. PHP requires an Unraid login session for every request, validates the host CSRF token on every POST, and forwards only to the fixed Unix socket. The backend accepts one JSON document, rejects unknown fields and bounds request/output sizes. No API permits shell text, arbitrary executable XML, QMP or command execution.

| GET resource | Result |
|---|---|
| `status` | Build/OS status, hashed existing host GUID when available, runtime limits and debug deadline |
| `settings` | Current configuration plus an opaque `revision` |
| `vms` | UUID, state, active/saved summaries, revision and capability reasons |
| `networks` | Explicit host interface identity/bridge inventory from sysfs. No background sampling or persistence |
| `hardware` | Explicit sysfs CPU/PCI/driver/IOMMU observations, timestamp and missing-data warnings; no collector or persistence |
| `snapshots` | Explicit UUID-scoped native/libvirt snapshot inventory with completeness, source identity and file observations. No mutation or image opens |
| `backups` | Explicit configured-directory manifest inventory with optional UUID filter, bounded compact summaries and no automatic integrity claim |
| `tasks` | Bounded task list with unresolved outcomes first |
| `metrics` / `logs` | Bounded RAM observations; no background collection is triggered |
| `history` | Explicit read-only pool page; required `vmId`, optional RFC3339Nano `before`; at most 120 observations/2 MiB with `nextBefore` cursor |
| `diagnostics` | Explicit read-only component/version/advertised-feature report |

| POST action | Required fields / behavior |
|---|---|
| `settings.apply` | `settings`, `revision`; reject stale revisions; no-op does not write |
| `plan` | Typed `change`; validate operation/mode/target; read `beforeScopes`; RAM preview expires after two minutes |
| `submit` | `planId`, `key`; record durable task before queueing; same key/preview returns the existing task |
| `backup.verify.plan` | Typed `backup.verify` change, mode `verify`, set-ID target and owning VM UUID. Read only and allowed with VM changes disabled |
| `backup.verify.submit` | Reviewed `planId`, stable `key`. Accepts only read-only verification plans. Enqueues a durable task without requiring the original VM to exist |
| `cancel` | `jobId`; only queued, unsubmitted work can cancel |
| `inspect` | `jobId`; read live/saved outcomes of an uncertain task, without replay |
| `resolve` | `jobId`, inspected `revision`; close acknowledged outcome as failed, releasing locks without rollback |
| `metrics.refresh` | Explicit one-shot read, allowed with background monitoring disabled |
| `logging.debug` | `enabled`; RAM-only 15-minute deadline, never boot persistence |
| `service.drain` | Administrative lifecycle operation; refuse busy state, block further admission |

Settings revision is a response property, not a setting to persist. Strip it from the nested settings object and send it as the top-level request revision. Stable preview IDs also serve as browser submission keys; this works with local HTTP WebGUI installations without `crypto.randomUUID()`.

## Job lifecycle and durability

Queued → running/preflight → submit live/config → verifying → successful, partially applied, failed or recovery-required. Scope results are recorded separately. A command timeout is uncertain; it is not evidence that no mutation occurred. Only terminal success/failure/cancellation releases resources. Service restart marks unfinished work for inspection and keeps its locks. It never restarts the change.

The journal uses SQLite schema 1, synchronous EXTRA, DELETE rollback journals with a directory sync on commit and a 64 MiB database ceiling. Admission requires 64 MiB free capacity and a 16 MiB physically written reserve. The reserve uses random data so compression/deduplication does not eliminate the reservation. It can be released only to retry an ENOSPC/SQLITE_FULL outcome write. There is no guarantee against a filesystem becoming unwritable; the previous durable intent then remains the recovery evidence. A journal fault stops further mutation admission.

History uses a separate database capped at 112 MiB; a complete rollback journal still fits within the 256 MiB combined limit. Payload retention is capped below 80 MiB and seven days, with at most 48 MiB per batch. The default write interval is 12 hours. The administrator can select 1–1,440 minutes independently of sampling. The settings API retains the hours field for existing configurations and accepts whole-minute fractions. The history-status resource reads the saved pool only. It reports the worker schedule, the last committed batch and an interval recommendation from the physical member disks. The worker stores the batch timestamp and samples in one transaction. The ZFS and Btrfs probes enumerate pool members before lsblk traces their backing devices. Failure pauses persistence; no unbounded queue or alternate destination is created. Database version checks reject newer schemas. No schema upgrade beyond initial version 1 is currently implemented; later migrations must add pool backups and interruption tests.

## Remaining concurrency boundary

Native VM Manager does not share plugin locks. Previews, immediate preflight, guarded disk extension and post-operation readback catch observed drift. They cannot create an atomic transaction across two managers. Avoid editing a VM in both managers during a task. The implementation never restores an old full XML document to hide a partial outcome.

## Metric identity

The `metrics` and `history` sample format is `{at, data: {"<domain-uuid>": {"cpu.time": 123, "vcpu.current": 4}}}`. UUIDs are normalized lowercase. The collector reads domain UUIDs and requests each domain explicitly, with at most four concurrent read-only virsh commands and one 20-second deadline. This avoids mapping a name-only bulk result through a separately read inventory during rename/recreate races. Domain names and paths are not retained in statistics. UUID-shaped domain names are rejected: virsh may otherwise fall back from a deleted UUID to a different VM whose literal name equals that UUID. Incomplete collection rounds are discarded. An individual domain may have at most 512 retained numeric fields; total serialized samples are bounded to 2 MiB. The collector retains the vCPU count and sums a complete set of per-vCPU time counters. Network and block devices have hashed identity markers so a hotplug cannot join the rates of two different devices.

The command boundary follows the official [virsh domstats interface](https://www.libvirt.org/manpages/virsh.html#domstats). Native performance and version behavior still require the host acceptance run; the 100-domain test uses a simulated runner.

History readers pin the validated pool directory and open only an existing database with SQLite `mode=ro`. They validate the schema without migrations, check mount identity before/after reading, exclude expired entries and return only the requested UUID. Cursors advance across records without that UUID too. No legacy name-to-UUID inference occurs. Background history persistence remains independently configurable. The metric-range resource accepts one VM UUID, a window of 1h, 24h or 7d and an all or tail source. A full read merges pool and RAM observations by timestamp. Tail refreshes use RAM. UTC-aligned time bins preserve an actual reading and its original rate neighbour. Responses have a 2 MiB target. The guest-details resource is an explicit instance-checked read of the libvirt guest agent hostname, OS and interface groups. Shared concurrency limits bound expensive chart and agent reads independently of job execution.

Hardware details and conflict-check boundaries are specified in [Hardware inspection](HARDWARE.md). Persistent-history batches are selected before opening SQLite. Failure-only and empty-host collection rounds create no history database; pending successful samples can still be flushed after a later failed round. An empty batch performs no history open or append.

## Reviewed scalar changes

A plan contains the immutable requested `change`, configuration `revision`, `expires` deadline and `beforeScopes`. The latter maps `live` and/or `config` to `{value, extra?, observed?}`. Values are canonical strings: CPU lists are normalized, quota uses `value` for microseconds and `extra` for its period, and balloon memory separates the definition target from observed guest allocation. All scalar reads use read-only libvirt connections. Missing, duplicate or malformed values are errors, never implied zero limits.

Review validates each selected configuration independently. A target must exist in both definitions for `both`; a disk must also have the same source and format. The worker repeats the review before its first mutation and compares revision and requested configuration values. Naturally changing observed balloon allocation is excluded from that comparison. After a verified live change, it checks saved XML and saved scalar values again before applying the persistent half. Detected drift produces failure before submission or a partial outcome after live submission, without restoring stale XML.

The browser invalidates a review after any input, scope, target or operation change. A delayed response must match the original immutable request and current form generation. Submission uses that reviewed plan's stable key and expiry. This supplements backend admission and execution checks; it does not replace them.

Network link updates require particular care: the native `domif-setlink` command can fall back to saved configuration for an inactive domain. The live adapter uses its read-only `--print-xml` path, validates identity and link state, and streams the unchanged generated interface fragment to `update-device /dev/stdin --live`. It writes no temporary XML file. Running-domain IDs are checked around generation; the explicit live flag prevents persistent fallback if the domain stops immediately afterward. The config adapter uses explicit `--config`. Reads without a native explicit-live option also bracket observations with running-domain IDs. These are observed-race protections, not a transaction with the native manager. [Native virsh implementation](https://github.com/libvirt/libvirt/blob/v12.2.0/tools/virsh-domain.c)

The initial limit editors deliberately reject existing peak/burst/floor NIC policies, shared throttle groups and advanced per-disk limits. They never silently clear those policies to force a simple update. The backend uses native units and exposes them in the review. [virsh tuning contracts](https://libvirt.org/manpages/virsh.html)


## Network device changes

`nic.attach` and `nic.detach` use `target` for canonical MAC, `value` for the host network and `extra` for the guest PCI address. Optional `networkType` selects bridge or direct and `accessVLAN` identifies one bridge port VLAN. Older bridge-only callers may omit both fields. `mode` is live/config/both. The preview includes VM/MAC resource locks and per-scope presence plus a device fingerprint or bridge ifindex/slot. The final apply uses explicit-scope device operations with RAM stdin, followed by bounded read-only verification. See [Network adapters](NETWORK.md) for topology restrictions, asynchronous removal and recovery behavior.

## Disk device changes

`disk.attach` and `disk.detach` use `target` for a secondary VirtIO target, `value` for a canonical image path, `extra` for the PCI address, and the additive `format` field for `raw` or `qcow2`. Other operations reject `format`. Image paths are bounded at 4096 bytes. Inventory exposes prepared `diskSlots`, unused `diskTargets`, and per-disk address/removal eligibility.

Plans include `before.fileIdentity` and, for live execution, `before.liveInstance`. The plan-aware backend receives these immutable fields for both submission and recovery verification. A missing identity in an older/unknown disk plan is an error, not a reason to infer it. The existing JSON journal schema can store these additive fields without migration. Locks separately identify the source path and physical device/inode. `beforeScopes` captures image/mount identity and, when present, the exact device fingerprint. See [Virtual disks](DISKS.md) for admission restrictions and the bounded read-only snapshot/reference inventory.


Protection inventory and persistence contracts are documented in [Snapshots](SNAPSHOTS.md) and [Backups](BACKUPS.md). The backup writer is an internal library, not an exposed VM mutation endpoint. It must be composed with durable job locks and source-state verification before VM backup admission can be enabled.


## Read-only integrity tasks

The protection coordinator delegates every existing VM operation, including plan-aware device execution, unchanged to the native adapter. Its additional `ReadOnlyWorkflow` path can observe backup artifacts and persist task state; it must never create backups, alter VM state or repair artifacts. Mutating protection workflows need their own checkpointed coordinator.

A verification preview binds the configured repository, set/manifest identity, filesystem identities and native pool mount identity. Submission and worker preflight recheck that binding. Resource locks identify the set and pool; the existing serial worker prevents simultaneous storage jobs. No caller-supplied repository path is accepted. Read-only submission rejects both new and previously submitted VM-change plans, even with a reused idempotency key.

The worker reads every declared artifact off the request path and records `INTEGRITY_CHECKED` only after sizes, hashes and final metadata identity match. A failed/interrupted read never produces an integrity success. Results are dated observations in the state-pool journal, not permanent recovery claims written into the backup. A browser disconnect does not cancel work. Queued tasks can be cancelled. Restart retains interrupted tasks for inspection; inspection checks metadata only, reports integrity as not established and never repeats hashing automatically. This path works when the original VM no longer exists.

## Checkpointed protection workflows

`backup.complete` (mode `stopped-full`), `restore.stage` and `restore.define` (mode `isolated-validation`) use the normal mutation-gated `plan` and `submit` contracts. The browser never submits a repository path, command or executable XML. Backup selects its configured destination; staging selects the independent restore directory; definition selects a ready restore ID. The journal records intent before every side effect. Context interruption and uncertain outcomes retain locks and require inspection, never automatic replay.

The read-only verification interface cannot submit these workflows, including by reusing an existing idempotency key. Staged/defined result codes are `RESTORE_STAGED` and `RESTORE_DEFINED`; neither means guest boot has been verified. Backups report `BACKUP_COMPLETED` after artifact readback/publication. These task results never set scalar live/saved verification flags.

### Snapshot restore and recovery

The named operation `snapshot.restore` accepts the VM UUID, exact owned checkpoint name and mode `stopped-disks`. The immutable plan ties the selected identity, all source versions, secure definition hash, catalogue hash, pool identities and generated pre-restore point to a durable job. Source XML is used in memory. Recovery records store hashes and disk metadata. `inspect` can return a revision and `rollbackAction`. The authenticated `rollback.reconcile` POST checks the same job and revision, re-observes state and can finish metadata or close an unswitched attempt. See [snapshot restore](SNAPSHOTS.md) and [recovery](RECOVERY.md).
