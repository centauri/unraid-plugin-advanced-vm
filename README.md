# Unraid Advanced VM

Native VM organization and capability-aware management for Unraid. GPL-2.0-only.

**Development build — the approved implementation plan is not complete. Native foundation, manual package lifecycle and bounded supervision tests have passed on Unraid 7.3.4; complete host acceptance is still outstanding. VM changes default to disabled.**

This repository includes native PHP pages, a TypeScript interface and a static Go task service. It provides VM organization, hardware inspection, reviewed resource/device operations, durable recovery records, bounded RAM monitoring/logging and optional pool history. Running VMs support reviewed live disk backups. On Unraid 7.3.4 the Snapshots tab supports multiple managed disk checkpoints, per-VM schedules and oldest-first retention. Stopped-VM backups now flatten supported RAW/QCOW2 chains into independent RAW images and capture configuration plus supported UEFI state. Isolated restore stages verified copies and can define a separate VM with a new UUID, no interfaces and autostart disabled. The original VM is preserved. Supported stopped UEFI guests can recover their software TPM 2.0 identity. Generalized BIOS templates produce independent VMs with optional NoCloud seeds. Per-VM startup policies support dependency and readiness checks. Per-VM stopped-backup schedules support timezones, missed-run skipping and durable duplicate protection. The [import and export guide](docs/TRANSFERS.md) covers offline disk images, OVF and complete portable VM sets. See [implementation status](docs/IMPLEMENTATION_STATUS.md).

In **VM → Storage**, select a disk or controller to disconnect, move or remove it. **VM → Overview → Pending changes** shows which saved settings take effect at the next full start. Create a Linux or Windows installer VM from the main overview, clone a supported stopped VM or boot-test an isolated recovery copy. [Storage](docs/DISKS.md) · [Provisioning](docs/PROVISIONING.md) · [Boot testing](docs/RECOVERY.md)

Open **Storage and network** to see which VMs use a local pool, bridge or VLAN. Select a device to open it in the VM, then return to the same resource. [Reading the host inventory](docs/RESOURCE_OVERVIEW.md)

Choose a managed recovery point in the stopped VM’s **Snapshots** tab. The review identifies the selected point and the new point that preserves the VM’s previous disk contents. The VM stays stopped after restore. The same tab controls snapshot timing, weekdays, timezone and keep count. [Snapshot restore and rotation](docs/SNAPSHOTS.md)

Use **VM → Backups → Backup downtime** to grant or revoke permission for graceful shutdown during full backups. From **Backups**, stage a complete set with the original UUID, then review registration in **Tasks**. Supported BIOS live sets can be staged as isolated recovery VMs. Enable optional native protection task notifications under **Settings → Notifications**. [Backup recovery](docs/BACKUPS.md) · [Notification delivery](docs/OPERATIONS.md)

Configure automatic backup cleanup under **VM → Backups**. The separate incremental chain policy can rotate full bases and remove complete old chains after verification. [Incremental chain retention](docs/INCREMENTAL_RETENTION.md). The default suggestion is seven successful enrolled backups. [Backup retention](docs/RETENTION.md)

Use **VM → Storage** to insert or eject ISO media, or **Open VM console** to launch the native graphical viewer. [Optical media and consoles](docs/OPTICAL_MEDIA.md)

Use **VM → Hardware** to reserve capacity and add live vCPUs or RAM. Use **VM → Storage** to move an independent disk while the guest runs. [Preparation, relocation and interrupted-task recovery](docs/HOTPLUG_RELOCATION.md)

Use **Templates** to create and deploy a generalized image. Set startup dependencies under **VM → Automation**. [Templates and startup](docs/PROVISIONING.md)

Use **Hosts** for the read-only local and remote VM overview. Pair remote hosts under **Settings → Hosts & Connections**. [Host setup](docs/HOSTS.md)

Move a stopped VM under **Import / Export**. The receiver verifies a complete copy before the source gives up its registration. [Offline relocation and recovery](docs/OFFLINE_RELOCATION.md)

## Build and check

Build dependencies: Go 1.27.3, Node.js 26.5.0, npm, Python 3.9+, PHP 8.3+ for gateway checks. Dependencies are locked in `go.sum` and `package-lock.json`. Node.js and Python are not installed on Unraid by this plugin.

```sh
npm ci
```

```sh
make test
```

```sh
npx playwright install chromium
```

```sh
make browser
```

```sh
make build
```

The Linux amd64 package and SHA-256 file are written under `dist/`. These are development artifacts. The repository includes a CI workflow; it has not yet been run on a public repository. [Operations](docs/OPERATIONS.md) explains package lifecycle and publication metadata generation.

## Design constraints

- Native Unraid sessions, CSRF and translations; local frontend assets.
- Root-only Unix socket; no control TCP listener, host Node.js or replacement hypervisor.
- Settings write to the boot device only on a changed, explicit Apply. No-op Apply leaves content and timestamps unchanged.
- Runtime data, ordinary logs and recent metrics stay in bounded RAM buffers. Required recovery records and optional history use a selected direct pool.
- Monitoring, logging and history can be disabled independently. Debug expires after 15 minutes. No external usage telemetry.
- Named commands with direct argument arrays, durable intent, stale-preview rejection and separate live/saved verification. No automatic replay after interruption.
- Existing UUIDs and unrelated domain XML are not rewritten by the implemented per-field operations.

## Documentation

- [Approved build plan](docs/BUILD_PLAN.md)
- [Implementation status and remaining work](docs/IMPLEMENTATION_STATUS.md)
- [Compatibility and validation matrix](docs/COMPATIBILITY.md)
- [Architecture and API](docs/ARCHITECTURE.md)
- [Operations and installation](docs/OPERATIONS.md)
- [Hardware inspection and limits](docs/HARDWARE.md)
- [Disk attachment, removal and safety limits](docs/DISKS.md)
- [Network adapters](docs/NETWORK.md)
- [Snapshot inventory and limits](docs/SNAPSHOTS.md)
- [Backup and isolated recovery workflows](docs/BACKUPS.md)
- [Scheduled VM backups](docs/SCHEDULES.md)
- [Recovery procedures](docs/RECOVERY.md)
- [Host acceptance tests](docs/HOST_TESTS.md)
- [Translation policy](docs/INTERNATIONALIZATION.md)
- [Historical Dutch design notes](docs/design-notes.nl.md)

Product text and technical documentation are English. A Dutch catalog is packaged; native English/Dutch catalog parsing and English fallback passed on Unraid 7.3.4; full WebGUI language switching still requires browser validation. The original Dutch notes are preserved as historical requirements. First stable single-host release follows phase 5 and all applicable acceptance gates, not merely a successful local build.

Recover ordinary ext4 or NTFS files from a completed set under **Backups → Recover individual files**, centrally or per VM. [File recovery and limits](docs/FILE_RECOVERY.md)
