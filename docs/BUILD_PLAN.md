# Implementation plan and delivery contract

Approved scope: Unraid Advanced VM, Unraid 7.2+, GPL-2.0-only, public Community Applications distribution, English technical documentation and native localization. Owner communication is Dutch. The owner's test server was subsequently verified as Unraid 7.3.4; the owner deferred 7.4. SSH access, a disposable VM, SSD-pool state/restore storage and separate data-pool backup storage have been designated. Private connection details are kept outside this repository.

## Architecture

Native PHP WebGUI pages and a compiled TypeScript interface communicate with a Go service through a root-only Unix socket. The Go service invokes a restricted set of native libvirt tools using argument arrays. No replacement hypervisor packages, runtime Node.js, Docker or TCP control listener. Existing UUIDs, unknown XML and native metadata are preserved.

API v1 provides inventory, settings, capabilities, operation previews, idempotent submission, task status, cancellation before submission, and explicit acknowledgement of uncertain outcomes. Mutations require durable intent and post-operation verification. Native Manager does not share locks: detected drift aborts an operation; simultaneous native edits remain a documented race.

## Hard storage requirements

Boot settings are only written by explicit changed Apply operations. Runtime, ordinary logs and metrics are RAM based. Required operation records live on a selected direct pool; optional history is a separate database. No fallback to root or boot when a pool disappears. Recheck actual mount identity and pin the directory descriptor while a database is open.

Defaults: 60-second metrics, up to 24 hours, 64 MiB combined buffer ceiling including at most 8 MiB logs. Temporary debug expires at 15 minutes. New installations enable optional history once a validated telemetry destination or state pool is selected. Retention is seven days/256 MiB including side files, with 12-hour write batches by default (configurable from 1 to 1,440 minutes with device-aware recommendations). Metrics/logging/history/notifications are independently controlled. No external telemetry. Recovery data cannot be disabled or pruned while unresolved.

## Complete roadmap

0. Contracts: preserve original design, maintain compatibility matrix, collect sanitized host fixtures; verify actual native authentication, lifecycle and snapshot catalogue formats.
1. Foundation: .plg/package, native UI, service supervision, storage guards, explicit settings. Test installation/reinstallation/removal and missing/read-only/full pools without touching VM data.
2. Inventory: groups/tags/favorites/filtering, active/saved configuration, capabilities, jobs, bounded metrics/logging/history. Test no-op writes, 24-hour boot write tracing, disabled producers, stress, themes, accessibility, localization and hostile text.
3. Live management: disk growth and hotplug, NIC link/backend/hotplug/bandwidth, CPU pinning/quota, I/O limits, ballooning, USB/ISO. Require correct topology and guest support. Verify both live and saved outcomes; inject partial failures and concurrent edits.
4. Protection: native live full disk backup and explicitly permitted stopped-VM complete backup, including XML/NVRAM/TPM/dependencies. Checksummed manifests; no silent consistency downgrade. Restore stages into new files; verify boot. Snapshots use external QCOW2 chains, native catalogue adapters, reference-aware pruning and journaled commit/pivot. Defaults: seven successful backups; snapshots unscheduled, keep three when enabled. Test Linux/Windows/UEFI/TPM restore, freeze watchdog, pool loss and every destructive boundary.
5. Provisioning: offline full clones, generalized templates, new UUID/MAC/instance IDs, local NoCloud seed, validated image downloads, RAW/QCOW2/VMDK/VHDX import, limited OVF conversion, portable export. One timezone-aware scheduler, no overlap or catch-up backlog, startup DAG/readiness/timeout and explicit native autostart ownership. Test identity, malicious archives, import/export round trips, DST and dependency failure. This is the first stable single-host milestone.
6. Advanced: prepared CPU/RAM hotplug, verified memory-state snapshots where supported, live storage copy/pivot without premature source cleanup. No generic GPU/PCI hotplug. Test guest refusal, memory pressure and interrupted pivots.
7. Hosts: SSH with pinned host keys and restricted forced-command protocol; host-local execution remains authoritative. Offline VM relocation stages and verifies destination, prevents duplicate autostart and retains source. Test network partitions and incompatible hardware.

Cross-host live migration and automatic failover remain research, not promised release features. Incremental backups and deduplication are outside the initial complete-backup implementation. Unsupported storage and catalogue combinations remain read-only.

## UI

Top level: Overview, Templates, Backups, Tasks, Hosts. VM tabs: Overview, Hardware, Storage, Network, Snapshots, Backups, Automation, Activity and console link. Separate global General/Storage/Monitoring/Logging/Protection/Provisioning/Notifications/Hosts settings. Show active, saved and pending values, and live/both/next-full-stop-start applicability. Groups never move disks.

## Release gates

Test disposable guests only; host reboot/array-stop tests need a maintenance window or isolated host. No production power-cut testing. Record actual tested Unraid/PHP/libvirt/QEMU/guest combinations. Local mocks are not host certification. Package over HTTPS with SHA-256, minimum OS metadata, reproducible builds, GPL license, third-party notices, support/changelog, CA wrapper and root ca_profile.xml. Real repository URLs are required before generating release metadata. CA Validate/Scan and manual review precede catalog publication.

## Sources

- https://docs.unraid.net/unraid-os/using-unraid-to/customize-your-experience/plugins/
- https://docs.unraid.net/unraid-os/using-unraid-to/customize-your-experience/multi-language-support/
- https://docs.unraid.net/unraid-os/troubleshooting/diagnostics/capture-diagnostics-and-logs/
- https://ca.unraid.net/submit/help
- https://libvirt.org/manpages/virsh.html
- https://libvirt.org/kbase/live_full_disk_backup.html
- https://libvirt.org/formatsnapshot.html
- https://www.qemu.org/docs/master/tools/qemu-img.html

The historical Dutch design remains the detailed requirements source. IMPLEMENTATION_STATUS.md distinguishes delivered code from unimplemented milestones and unperformed host tests.

## Detailed workflow contracts retained for later implementation

### Backup boundary and restore

Live backups must use the native libvirt backup API with all included writable disks declared together. Freeze only while establishing the boundary, thaw immediately, and use an independent bounded thaw watchdog. A missing agent or failed freeze must not silently downgrade the selected consistency policy. Filesystem quiescing is not application consistency. A live disk backup must not claim synchronized TPM/NVRAM recovery state.

A complete backup requires an explicit per-VM downtime policy. Graceful shutdown defaults to 120 seconds; never force power-off automatically. Confirm QEMU and state writers have stopped, capture all disks, relevant XML, NVRAM, software TPM state, firmware identifiers and secret dependencies, and reject unsupported dependencies. Restart only a VM this job stopped, and only when current state still permits it. Initial backups are independent full sets, not incremental chains.

Versioned manifests record checksums, disk mapping, consistency and verification. Publish only after required artifacts are durable; retain clearly marked incomplete sets. Default retention is seven successful sets and never removes the last good set because a replacement failed. Restore verifies manifest/checksums/capacity, stages without overwriting the old VM, restores supported state, defines only after files are ready and verifies boot/guest checks. Identity-preserving recovery retains UUID. Side-by-side validation uses separate identities and isolated networking; TPM-bound guests require tested procedures. Distinguish completed, integrity-checked and restore-tested states.

### Snapshots and storage chains

Discover libvirt metadata and Unraid's version-specific native catalogue. Preserve unknown catalogue fields, compare actual chains and treat unsupported formats as read-only. Initially use external QCOW2 checkpoints for supported file-backed disks. Validate all disks before a multi-disk checkpoint. Disk-only live checkpoints differ from stopped checkpoints with NVRAM/TPM state. The timeline includes description, timestamps, consistency, chain references, allocated size and applicable actions.

Commit, pivot and cleanup are separate durable stages. Do not remove shared ancestors or files referenced by another domain, snapshot or job. Verify references after chain transition before deletion. Catalogue synchronization failure after successful chain modification is partial completion and blocks further chain work. Scheduled snapshots start disabled; enabling them defaults to three retained checkpoints. Unsafe pruning pauses further scheduled creation. Snapshots are not independent backups.

### Provisioning, scheduling and startup

Templates separate reusable definitions from VM identities. Initial clones are full and offline, with fresh UUID/MAC/instance identities. Use generalized images. Do not clone TPM-bound/encrypted guests through a generic identity-replacement workflow. Generate Linux NoCloud seed locally with identity, users, public keys and network data. No downloaded host scripts are automatically executed. Image downloads require explicit requests and publisher-checksum verification where provided.

Import RAW/QCOW2 and QEMU-supported VMDK/VHDX offline into new destinations. OVF support is limited to tested CPU/memory/disk/network fields, with unsupported fields reported before proceeding. Reject archive traversal, executable extensions and unexpected external backing files. Export a documented manifest with flattened images and supported recovery state.

Use one scheduler, timezone-aware definitions and durable execution records. Repeated daylight-saving slots run once; missed runs default to skip/report. Resource locks prevent conflicting protection/resize/relocation work. Startup dependencies form a validated DAG. Running-state, guest-agent, TCP and HTTP readiness checks have finite deadlines; failure blocks downstream starts and reports the chain. Native/plugin startup ownership transfers explicitly. Startup orchestration is not automatic failover or unsolicited restart policy.

### Advanced resources and hosts

CPU hotplug needs prepared maximum capacity/topology and guest acceptance. Ballooning, DIMM hotplug and virtio-mem are separate capabilities with distinct maximum/requested/observed values. Controllers and PCIe ports may need offline preparation. Machine type, firmware, CPU model and general PCI/GPU assignment use offline workflows unless a specific combination is tested. Show IOMMU/device conflicts without silently changing host isolation, VFIO bindings or boot options.

Live disk relocation uses native copy/mirror and pivot, initially without conflicting snapshot chains. Independently verify active and saved paths, retain the source until safe cleanup, and reconcile a lost pivot response before action. Multiple hosts use pinned SSH host keys and a dedicated forced command limited to this plugin's protocol; no unrestricted remote command API. Host-local journals remain authoritative across dashboard disconnects. Offline relocation stages complete state, maps destination networks/hardware, disables competing source autostart and retains source data through destination validation. Recovery must never automatically start both copies.

The architecture, operations, recovery and host-test documents give the implementation dependencies and acceptance evidence for this plan. The implementation-status document records outstanding code separately from outstanding host tests.
