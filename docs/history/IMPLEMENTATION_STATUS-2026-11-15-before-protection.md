# Implementation status

Snapshot: 2026-11-15. Development build `0.1.0-dev`; package version `2026.11.15`.

**The full implementation request is still in progress. No phase has passed its Unraid host acceptance gate.** The actual owner environment is **Unraid 7.3.4**, verified over SSH (the earlier 7.4 report was corrected). The owner designated a disposable VM, an SSD-pool state directory and a separate data-pool backup directory. Root-owned 0700 test directories were created and a limited native foundation test ran with a temporary RAM-based executable/configuration and VM mutations disabled. The daemon was stopped afterward. A 24 KiB empty operation database remains in the authorized pool state directory. A subsequent temporary native package installation/reinstallation/removal and service supervision test passed. The package and service were removed afterward; no VM definition, disk or public repository was changed. No boot settings file was created.

## Implemented locally

| Area | Code delivered | Limits of evidence |
|---|---|---|
| Build/package | Static Linux amd64 Go binary; deterministic Slackware package; SHA-256; `.plg`, CA wrapper and profile generator; licenses | Manual native install/same-version reinstall/removal pass; full Plugin Manager/update/cache/reboot path untested; public URLs absent |
| Web boundary | Native-session check, native CSRF token, authenticated gateway, root Unix socket, named API operations | Real gateway tested locally and via native PHP CLI; native menu/page contracts pass; browser/nginx integration untested |
| UI | Overview, groups/tags/favorites/search/filters; active/saved summaries; separate settings; task and recovery views; responsive local assets | Mocked browser tests; native themes and locale integration need host validation |
| Inventory | VM UUIDs, state, active/saved XML-derived fields, disk/NIC summaries, operation reasons | Eight native domains read without inventory errors; version/help fixtures captured; broader guest fixtures and console remain |
| Hardware | Active/saved CPU topology and pinning; explicit host CPU/PCI/driver/IOMMU reads; potential assignment overlap display | Native sysfs and stopped-VM comparisons pass; 26 browser fixture tests pass; passthrough changes and complete conflict detection are not implemented |
| Jobs | Durable intent, resource locks, preview expiry/revision, stable submission keys, serial worker, separate scope verification | Local failure injection and native journal initialization/read pass; no real QEMU interruption tests |
| Recovery | Interrupted tasks retained with locks; read-only outcome inspection; explicit acknowledgement; no blind replay | Implemented scalar and NIC device operations can be inspected; automatic complex-chain reconciliation is not implemented |
| Storage | Direct-pool mount/identity checks, root-owned private directory, pinned directory fd, bounded databases, operation-space reserve; independent state/backup destination settings | Native direct-ZFS-pool journal open and recovery-aware state-directory changes pass; mount loss, ZFS quotas and full-pool behavior remain untested |
| Monitoring | 60-second defaults; bounded UUID-keyed RAM metrics; CPU/assigned-memory display; cancellation on disable | Native collection of eight domains and on/off test pass; 100-domain simulated test passes; no 24-hour trace or native stress run |
| Logging | RAM warnings/errors, repeated-code coalescing, independent disable, 15-minute debug expiry, safe compatibility report | Diagnostics intentionally exclude raw XML, names, paths and secrets |
| Persistent history | Optional separate SQLite, seven-day retention, bounded batches, read-only UUID-scoped history pages, total budget including rollback journal | Local read/write, pagination, no-read-writes and no-empty-batch-write tests pass; Linux pool persistence tests remain |
| Resource adapters | Grow-only disk resize; vCPU/emulator/existing I/O-thread pinning; vCPU quota/period; disk I/O limits; NIC link/bandwidth; balloon target | Experimental, off by default; local contracts and five native saved-configuration reviews pass; no guest mutation tests |
| Disk adapters | Existing-image VirtIO attach/detach, direct-pool and inode/mount validation, plan-aware recovery, bounded unplug verification | Local add/remove tests pass. Native RAW/QCOW2 saved-only cycles pass with original XML restored. Read-only 7.3.4 snapshot/backing references distinguish unrelated snapshots from shared images; unknown formats/chains block admission |
| NIC adapters | Reviewed bridge VirtIO attach/detach, prepared PCI slots, MAC ownership/locks, bounded asynchronous verification | Native saved-only add/remove passes with exact original XML restored. Live guest/Q35 acceptance still pending |
| Snapshot inventory | Explicit native/libvirt timeline, known-format recognition, visible unknown/missing dependencies, observed file allocation | Native designated stopped VM entry and two files matched; mutation/chain cleanup and other release formats remain unimplemented |
| Backup repository | Pool-only staged files, immutable versioned intent, checksum readback, durable completion marker, compact read-only set inventory and durable background integrity checks | Local failure tests and native synthetic data-pool publication pass. No VM backup/restore coordinator, retention or recovery claim |
| Localization | English master extraction/check; Dutch catalog; native PHP functions; shared dynamic message set | Native page rendering passed with 151 messages; current 366-message native catalog checks pass in English/Dutch/fallback; real WebGUI session/theme/browser tests remain |

Disk growth requires the hypervisor's `blockresize --extend` guard. It is unavailable on builds that do not advertise that flag. Unknown backing chains, shared sources and unsupported storage are rejected. A stopped unrelated QCOW2 VM with an unresolved chain can conservatively block growth until chain ownership is established. This restriction is intentional; do not bypass it with `qemu-img` on a live image.

The task list currently returns at most 500 records, prioritizing unresolved outcomes. The operation journal stores at most 10,000 records and retains unresolved records indefinitely. RAM metric responses are bounded to 120 samples/2 MiB; samples now use stable UUIDs. Historical records from older name-keyed development builds are not reassigned by guessing names. UUID-shaped domain names stop the sample round because virsh can resolve a missing UUID as a literal name. Pool reads return at most 120 observations per page and never initialize a database. These limits are not claims of the complete planned dashboard.

## Remaining implementation

| Phase | Remaining work before acceptance |
|---|---|
| 0 | Complete sanitized domain/storage/native snapshot fixtures and active-domain coverage; component versions/help captured on 7.3.4; obtain 7.2/7.4 coverage |
| 1 | Complete Plugin Manager manifest/update/cache/reboot coverage and real browser integration; exercise full/read-only/replaced pools. Manual package lifecycle, native page contracts, isolated event hooks and bounded supervision pass |
| 2 | Broader resource graphs, console, expanded device visibility, notifications, pagination, long-run and 100-VM/multi-tab stress, native localization/theme tests |
| 3 | Live disk attach/detach acceptance and broader snapshot-reference formats, running-guest NIC hotplug acceptance, tested network backend changes, USB/ISO integration, CPU priority controls, remaining per-device editing workflows and baseline guest acceptance tests |
| 4 | Live and stopped backups, independent thaw watchdog, complete TPM/NVRAM/dependency capture, integration of implemented manifests/checksums, staged restore, snapshot catalogue mutation adapters, chain-safe pruning, retention and protection scheduling |
| 5 | Templates, offline clones, image downloads, NoCloud seed, image/OVF import, portable export, timezone/DST scheduler, startup DAG/readiness and native autostart ownership |
| 6 | Prepared vCPU/RAM hotplug, guest acceptance, validated memory-state snapshots, live block copy/pivot and retained-source cleanup |
| 7 | Restricted SSH pairing/host overview, offline relocation/handover and duplicate-start prevention |

The backup destination setting is available independently of the state directory; it does not perform backups or move existing data. Optional history still uses the state directory.

No backup, snapshot, restore, clone, import, scheduler or remote-host mutation endpoint is exposed as a completed feature. Snapshot and backup inventory are available as read-only views; the UI labels mutation workflows as unimplemented. Cross-host live migration and automatic failover remain research only.

## Validation evidence

Local checks cover configuration no-op persistence, durable jobs/resource conflicts, interrupted-task retention, stale previews, partial live/config outcomes, input boundaries, bounded output, monitoring cancellation, UUID continuity and bounded concurrency across 100 simulated VMs, read-only history pagination, disabled-producer retention expiry, debug expiry/coalescing, disk-chain classification and share aliases. Browser tests use realistic fixture data, not a live host. PHP gateway checks exercise actual HTTP authentication, CSRF rejection and request routing without a daemon.

The package was installed temporarily using native installpkg on 7.3.4, reinstalled with upgradepkg and removed with removepkg. The writable installation layer and package database were verified as RAM-backed. This covers the manual package route; the Plugin Manager manifest/update/reboot lifecycle and authenticated browser integration remain untested. A reproducible package and passing local tests do not establish VM data safety, recoverability, zero 24-hour boot writes, native theme compatibility or support for every Unraid release. See `HOST_TESTS.md` for those outstanding gates.

## Native foundation evidence (2026-11-14)

Unraid 7.3.4, PHP 8.4.27, libvirt 12.2.0, QEMU/qemu-img 10.2.3. A temporary daemon using a root-only Unix socket passed inventory (eight domains), explicit metric refresh, empty durable-journal initialization, rejected mutation submission, unchanged-Apply file timestamp, background collector enable/disable and graceful socket cleanup. The designated VM stayed stopped and its saved XML hash was unchanged. Native translation checks covered 147 messages: default English, Dutch, missing-locale English fallback and explicit English.

This does not certify complete browser/nginx authentication, Plugin Manager lifecycle, full-pool behavior, VM mutations, backup recoverability or 24-hour boot-write behavior. Configuration for this smoke test was in RAM; no boot settings file was used.

The installed virsh lacks `blockresize --extend`. The CLI now reports disk growth as unavailable in inventory, matching preview enforcement. The underlying grow-only flag was introduced in libvirt 12.3.0; the plugin does not silently remove that guard on older hosts. Other live-operation adapters still need guest acceptance tests.

A separate storage-settings smoke test passed on the same host: independent SSD state and data-pool backup destinations, unchanged-Apply timestamp preservation, rejection of overlapping/boot/user-share/missing paths, unchanged journal checksum and an empty backup destination. Monitoring/history stayed disabled; settings were in RAM. The temporary daemon and RAM files were removed. This tests destination configuration only, not backup creation or restore.

## Native package and service evidence (2026-11-14)

The manual package lifecycle passed install, concurrent/repeated start, drain/stop, same-version reinstall, restart after reinstall and removal. An unexpected exit of the identity-checked plugin daemon triggered a restart; five exits exhausted the bounded retry budget. The service then reported `failed` and the installed PHP gateway returned the specific HTTP 503 failure explanation. Explicit start cleared that state and restored gateway access. Only this plugin's event scripts were invoked; no array event or host shutdown was triggered.

Native PageBuilder registered the VM and System Settings pages. Native PHP rendered both pages with 151 messages for default English, Dutch, explicit English and a missing-locale fallback, using private RAM sessions. Anonymous rendering withheld bootstrap data. These CLI contract checks do not establish visual/theme behavior or browser/nginx authentication. Browser access was unavailable in this test session; visual validation remains pending.

Unchanged Apply created no boot settings file. The designated VM stayed stopped, its inactive XML hash and the existing operation journal hash were unchanged, and package/runtime/staging cleanup passed. No full acceptance phase is claimed from this narrower evidence.

## Recovery-directory safety evidence (2026-11-14)

Changing or clearing the state directory now checks the existing journal in SQLite read-only mode before saving settings. Unfinished/unknown tasks and retained locks block the switch; missing, corrupt or unsupported recovery data cannot be silently abandoned. Empty directories are not initialized by this check. Unchanged Apply and unrelated disabling controls still work when old storage is unavailable.

Local race-tested regressions cover all unfinished states, terminal states, retained locks, records beyond the first 500 displayed tasks, foreign/newer/corrupt databases, orphan side files, symlinks and mount-identity rejection after inspection. Native testing on 7.3.4 used a separate temporary SSD-pool fixture and RAM configuration: cold-start and disabled-service checks rejected abandoning unresolved records, temporarily renaming only the fixture directory blocked switching, resolved records permitted switching, and an empty directory acquired no database. The original VM definition/state, existing operation journal and boot settings remained unchanged; the fixture and daemon were removed. This is not a full pool-unmount or crash-recovery test.

## Hardware and write-minimization evidence (2026-11-14)

Read-only CPU/PCI/IOMMU inspection and active/saved CPU summaries are implemented. The native hardware test matched 12 logical CPUs, 35 PCI devices and 24 IOMMU groups to independent sysfs reads, read eight VM definitions and checked the stopped test VM's CPU fields against inactive XML. Monitoring/history/mutations stayed disabled. Native translations covered 203 messages in English/Dutch/fallback. The temporary RAM daemon was removed; the existing VM, journal and boot configuration were unchanged. See `HARDWARE.md` for partial-visibility limits.

Storage guards now retain read-only superblock options, reject ambiguous stacked mounts and recheck directory ownership/permissions. History persistence selects new samples before opening SQLite. Failure-only rounds and empty VM inventories create no history file; old pending samples can still flush after a later failed collection. Local regressions exercise these cases. Native sustained history writes and the 24-hour boot-write trace remain outstanding.

## Scalar review and live-scope evidence (2026-11-14)

Active/saved CPU quota, disk and NIC settings are visible side by side. Review captures current per-scope values, rejects incompatible targets and invalidates stale form responses. Execution compares the reviewed values before submission and again before the saved half; observed drift does not overwrite concurrent changes. The native quiet-mode emulator affinity format is supported. Missing/ambiguous values, advanced bandwidth policies and shared throttle groups fail closed.

Five native saved-state reviews passed on the designated stopped VM, plus the explicit unsupported-NIC bandwidth rejection and read-only link XML generation. No jobs or VM mutations were submitted. Local race tests cover live/saved drift and loss/restart of a running domain during link handling. The link adapter now uses explicit-live update-device with RAM stdin instead of the convenience command's inactive fallback. Sixteen browser fixtures pass, including delayed-response invalidation and active/saved target selection. All 236 English messages have Dutch counterparts. Full live-operation and guest acceptance remain pending.

At the scalar-review checkpoint, the native hardware run used the new daemon and compared every value in the complete 236-message English/Dutch/fallback catalogs. All matched. Three new semicolon-bearing source keys had exposed native INI parsing loss; their wording was corrected and the locale build now rejects unsupported key delimiters. Existing VM XML, state, journal checksum and boot settings were unchanged; the temporary daemon and RAM files were removed.


## Native saved NIC cycle (2026-11-14)

One new link-down bridge VirtIO adapter was added and removed through the real journal/task engine in an isolated SSD-pool test directory. Both config-only tasks and their idempotent submissions passed. The designated VM stayed stopped and its saved XML matched exactly afterward. The existing parent operation database was unchanged. The test executable was removed, and no boot settings or installed plugin were left. The first attempt had stopped before mutation on a sysfs control file; that case now has a regression test. See `NETWORK.md` and `HOST_TESTS.md` for restrictions and retained test records. This does not complete phase 3 or establish running-guest hotplug support.

The current daemon also passed explicit native network inventory (73 interfaces, seven Linux bridges), prepared saved PCI-slot comparison, and all 258 English/Dutch/fallback translation values. These reads did not enable monitoring, change settings or mutate the VM. Temporary daemon/socket/staging were removed afterward.

## Disk-device development evidence (2026-11-14)

An existing-image disk editor and explicit-scope device adapter are implemented with persistent file/mount identities, physical-file locks and running-instance checks. Coordinator recovery uses the original plan and does not replay an uncertain command. Local RAW/XML/metadata cases, asynchronous refusal, preserved definitions, stale UI responses and journal recovery pass. Twenty browser fixtures pass, with 275 English messages and complete Dutch coverage.

A native read-only test used two newly created 1 MiB RAW/QCOW2 images on the authorized SSD pool. Actual image metadata and mount identities passed. The host's existing snapshot metadata correctly blocked both previews before submission. No disk attach/detach command, task or guest start occurred. The designated VM, existing operation database and boot settings were unchanged. Temporary images and the RAM executable were removed. This historical negative test predates the read-only reference adapter described below; it is not native hotplug acceptance.


## Snapshot references and native saved disk cycles (2026-11-14)

The read-only reference adapter now combines active/saved libvirt XML, libvirt snapshot XML, bounded offline image inspection and the known 7.3.4 native QEMU catalogue schema. It rejects unknown dependencies, duplicate fields, missing files, cycles and observed drift. Complete active chains are read from libvirt without qemu-img access. Known unrelated snapshots no longer prevent independent disk attachment. Fresh native previews passed for RAW/QCOW2, while both existing recovery references were rejected.

The first native saved-only cycle found libvirt reordering a newly attached disk before the explicit boot disk. Attachment succeeded; removal preview was refused. The eligibility fix respects explicit boot identity rather than assuming XML position. A separate journaled detach restored original XML, and a regression test covers this layout.

A fresh full cycle then passed all four RAW/QCOW2 add/remove jobs, idempotent submission, original saved XML equality and unchanged image content. The designated VM stayed stopped. Temporary images were removed only after every active/saved definition was checked for references. Journals remain on the selected SSD pool; RAM executables were removed. No plugin installation or boot settings file remains. This is config-only acceptance, not live guest hotplug, snapshot editing, backup or full phase completion.


## Protection inventory and repository (2026-11-15)

The Snapshot tab now reads both metadata sources explicitly, preserving separate source identities and showing unknown formats/missing files. One known native catalogue entry and two file-size/allocation observations matched independent 7.3.4 reads. Existing metadata, saved VM XML, state, journal and boot settings were unchanged. Native libvirt snapshot entries were absent, so those paths remain fixture-tested.

The internal backup repository supports immutable schema-1 intent, exact-byte streaming, independent SHA-256 readback, fsync-backed completion records and retained incomplete sets. It rejects unsafe files, changed metadata/identities, unsupported schemas and nested mounts. The host and per-VM backup views list compact metadata only on request; they never claim an integrity or restore test from a completion marker.

Synthetic native data-pool tests passed publication, checksum verification, duplicate rejection and interrupted-set isolation. Only 17 payload bytes were used; all synthetic files and RAM test binaries were removed. The configured empty backup inventory and UUID filter were independently checked without directory changes. An initial simultaneous storage test changed the parent directory timestamp and invalidated that read-only comparison; the inventory check was rerun separately. This is a test-isolation correction, not a VM backup/restore result.

All 26 browser fixtures and local Go race/vet, TypeScript, catalog, PHP authentication/CSRF and package checks pass. The complete 366-message English/Dutch/fallback catalog was checked through native translation functions. No phase is promoted by this narrower checkpoint. Live/stopped VM backup coordinators, thaw recovery, complete dependencies, restore, retention and snapshot mutation remain phase 4 work.


The additional integrity workflow passed two native journaled tasks with VM changes disabled: one intact synthetic backup succeeded, and one deliberately corrupted artifact failed. Duplicate submission returned the existing task. An incomplete set was rejected before submission. Verification left backup metadata/artifact timestamps unchanged; only the later deliberate synthetic corruption changed data. The original stopped VM, parent journal, RAM settings and boot configuration were unchanged. Synthetic files and daemon were removed. Recovery records remain at `/mnt/ssd-pool/advanced-vm-test/state/verify-1f0730d43905/operations.sqlite`.

Local restart tests confirm that interrupted verification is not automatically repeated and does not require the original VM to exist. Read-only task submission cannot execute an existing/new VM-change plan. Task results show observation timestamps and separate integrity success from restore testing. This still does not implement VM backup creation or restore.
