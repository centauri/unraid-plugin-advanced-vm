# Host acceptance runbook

## Isolated storage and recovery acceptance

The 7.3.4 storage-edit scenario runs through the packaged Unix socket with a private libvirt registry, synthetic USB tablet and separate virtual Btrfs storage. It compares guest-readable markers and the entire RAW/QCOW2 contents across controller moves, disconnection, reattachment and a cold start. The companion guest hardware scenario exercises installation profiles, software TPM initialization, USB assignment, cloning and authenticated guest-agent boot reporting. A separate pool-failure scenario interrupts a real conversion by exhausting or detaching the simulated backup volume and verifies the previous set after recovering the volume. Run these scripts only in the guarded test VM.

The package lifecycle test boots the release's own kernel and userspace in a disposable VM without an uplink. Supply a local checksummed package, its preloaded manifest, the selected version in `/lab/compat-version`, a read-only OS image and a private Btrfs disk. The native manager installs and removes the plugin twice, including a duplicate-install request. The fixture checks that both the saved libvirt XML and disk contents survive. This test omits the licensed array and authenticated browser lifecycle.


A limited native foundation smoke test ran on Unraid 7.3.4 with PHP 8.4.27, libvirt 12.2.0 and QEMU 10.2.3. SSH access, an owner-designated VM, an SSD state directory and a separate data-pool backup directory are available. Complete acceptance gates below remain outstanding; host disruption still requires a maintenance window. Run unit/browser/gateway checks first and record actual component versions and binary/package hashes with each result.

Verified narrowly: test directories on the selected pool; SQLite journal initialization/read; eight-domain inventory and metric refresh; RAM configuration no-op timestamp; background collection start/stop; VM mutation rejection; unchanged saved test-VM definition; graceful daemon/socket cleanup; native PHP lint and English/Dutch/fallback catalog parsing. No VM was started, stopped or modified during these checks. The temporary daemon used RAM settings and was stopped afterward. These earlier checks used the standalone binary. Subsequent manual package and service checks are described below.

| Gate | Procedure | Required result |
|---|---|---|
| Inventory | Read component versions, active/saved XML, native snapshot format and actual mounts | Sanitized fixtures identify each supported/unsupported case without secrets |
| Lifecycle (manual package route passed) | Install, repeat install, update and remove on disposable environment; inspect process/socket/package state | No core files overwritten, duplicate service or VM/data deletion; valid cache reused |
| Pool policy | Select boot aliases, user share, missing path, read-only pool, wrong mount and private direct pool | Only the valid existing private pool accepted; no fallback directory appears |
| Separate destinations (limited smoke passed) | Select state and backup directories on different mounted pools; repeat unchanged Apply; reject overlapping/boot paths | Selection does not move VM/state files; no-op preserves settings timestamp; backup target receives no monitoring/history writes |
| Recovery-directory switch (limited native test passed) | With an isolated journal, attempt to change/clear its directory after restart, with unresolved/terminal tasks, retained locks and missing storage | Unresolved/unreadable records block the switch; resolved records permit explicit selection; no database initialization or VM command; unrelated disable/no-op still work |
| Hardware inspection (limited native test passed) | Compare CPU IDs/topology, PCI identifiers, driver/group links and active/saved XML; simulate missing data and shared-group assignments | Explicit read only; no monitoring/config/VM change; unavailable information never becomes a safe-assignment claim |
| Explicit config | Hash/stat settings; open UI and apply unchanged settings repeatedly | No content, mtime or write trace changes; one changed Apply produces one atomic replacement |
| Idle/monitoring | Trace plugin processes and descendants for 24 hours each with monitoring off/on | Zero plugin-attributed recurring boot writes; distinguish OS/other plugin writes |
| Disable producers | Disable collection during a read; disable history/logging/debug; observe processes, buffers and pool writes | Background producers stop; ongoing job verification remains correct |
| Capacity | Use isolated full/quota-limited pool; exhaust history and operation budgets separately | History pauses boundedly; mutation admission stops; unresolved intent survives |
| Replacement/loss | Lose or replace the isolated pool between preflight, intent and outcome writes | Wrong mount/root fallback refused; no automatic replay on restart |
| Stress | 100 simulated domains, repeated errors and concurrent browser tabs | Managed buffers stay within stated limits; collector count does not grow with tab count |
| WebGUI | English/Dutch, native English switching, light/dark themes, keyboard, mobile, hostile names | No execution of user text, blank translations or broken actions; auth/CSRF retained |
| Grow disk | Disposable RAW and QCOW2, guest I/O and checksums, optional backing/shared disks | Growth/capacity verified; shrink/shared/unknown chains refused; guest data unchanged |
| Pin/tune | vCPU/emulator/existing I/O threads; offline CPUs; quotas, disk limits and NIC controls | Targeted live/saved outcomes correct; invalid mappings rejected; unrelated XML unchanged |
| Balloon | Driver present/absent/refusing guest | Requested vs observed outcomes distinguished; no false success |
| Partial outcomes | Fail between live and saved update and during result journaling | Partial/recovery-required state with retained locks; inspected resolution without replay |
| Concurrent Manager | Change the same VM natively between preview and execution | Observed drift rejected; no restoration of stale XML |

On a shared boot device, use process-scoped tracing for attribution. A dedicated simulated USB device also permits measuring all block writes to that device after calibrating the counters with a known write. File checksums alone cannot detect same-content writes. Do not install a host tracing/kernel package or change global syslog policy merely to make a test pass. Never crash/power-cut the owner's production server. Array stop, reboot and host-shutdown tests need an agreed maintenance window or another isolated host.

## Later phase-specific gates

Phase 3 also requires guest acceptance/refusal of disk/NIC unplug, missing controller capacity, backend transition interruption and USB/ISO compatibility.

Phase 4 must restore Linux and Windows UEFI guests, software TPM and a controlled TPM-bound guest. Verify multi-disk consistency labels, complete firmware/secret dependencies, thaw after coordinator failure, checksums and staged restore. Interrupt copy, freeze, journal, commit and pivot. A failed replacement backup cannot delete the last good set. Native snapshot catalogue reconciliation and reference-aware pruning must be tested before any chain deletion is enabled.

Phase 5 must prove fresh UUID/MAC/cloud-init instance identities, seed users/SSH/network behavior, archive-traversal and external-backing rejection, supported OVF field mapping, export/import round trips, DAG cycle rejection, finite readiness timeouts, daylight-saving repeated slots, missed-run skip behavior and exclusive startup ownership.

Phase 6 requires prepared/unprepared topology, requested/observed RAM, guest CPU online/offline behavior, pressure/refused unplug and interruption on both sides of a live storage pivot. Source deletion follows independent reference verification.

Phase 7 requires pinned-key refusal, restricted command rejection, remote duplicate submission/disconnection, destination hardware/network mapping and interrupted offline handover. Demonstrate that recovery cannot automatically start both copies.

Record each gate as passed/failed/not run with exact evidence. No successful local mock or single-host result certifies every Unraid 7.2+ release. Stable single-host release requires phase 5 plus all applicable gates, CA Validate/Scan and manual review.

## Manual package lifecycle and native page checks

On 7.3.4, a temporary native installpkg/upgradepkg/removepkg cycle passed. Preflight verified the writable /usr overlay upper directory, /tmp staging and package database were RAM-backed; the package contained only its own plugin subtree. Default startup and unchanged Apply created no boot settings file. Concurrent starts produced one daemon. An unexpected daemon exit was recovered, five consecutive exits reached the bounded restart limit, the native PHP gateway returned the specific 503 explanation, and explicit start restored service. The plugin's start/stop event scripts passed when called in isolation; this did not exercise actual array lifecycle or host shutdown.

The test confirmed the designated VM stayed stopped with identical inactive XML, the existing operation database checksum was unchanged, and removal left no installed package, service, runtime or staging directory. These checks do not measure all boot writes or test VM changes.

`tests/native_pages.php` runs with the installed development package and an explicitly supplied private RAM session directory. It uses native PageBuilder and translation functions, verifies both menu registrations, renders both pages across four locale selections, checks content-versioned assets/native CSRF availability and rejects anonymous bootstrap output. `tests/native_gateway.php` uses an isolated CLI session to inspect the installed PHP gateway while the service is running, stopped and retry-exhausted. Neither test creates a browser login or changes global language settings. Native browser authentication, themes, layout and real language switching remain outstanding.

Before running these scripts elsewhere, verify that the test package is absent, the selected staging/session locations are RAM-backed, and the exact designated VM and journal identities have been recorded. Record package hashes before installation. Stop and remove only the test-owned package afterward; unexpected processes/files must block cleanup rather than cause broad deletion.

## Hardware read checks

A temporary RAM-only daemon and configuration on 7.3.4 matched independent sysfs observations for 12 logical CPUs, 35 PCI devices and 24 IOMMU groups. Eight-domain inventory remained readable; the stopped designated VM had no invented active definition and its saved CPU summary matched inactive XML. Monitoring/history/mutations stayed disabled, settings timestamps and the VM/journal hashes were unchanged, and no boot settings file was created. Native PHP read the 203-message hardware catalog in English/Dutch/fallback. Staging and the daemon were removed. These checks do not exercise device assignment or browser authentication.

## Read-only tuning contracts

`tests/integration/native_tuning_test.go` is skipped in ordinary local test runs. Explicit native execution requires `AVM_TEST_NATIVE_READONLY=1` and a designated `AVM_TEST_VM_UUID`. Its guarded runner permits a fixed read-command list, checks operand/flag counts, forces read-only connections and permits `domif-setlink` only with `--print-xml`. It never calls Apply or submits jobs. The Linux test executable must be staged in a verified executable RAM directory and removed afterward.

On 7.3.4, five configuration reviews passed against the designated stopped VM: vCPU pinning, emulator pinning, quota/period, NIC link state and disk throughput limit. Its non-bridge NIC was explicitly rejected by the initial bandwidth editor. The separate native print-only link XML check passed. This revealed and fixed the native quiet-mode emulator affinity format, which contains a bare CPU set. These checks are evidence for saved-value parsing/review and XML generation only, not live application or guest acceptance.

Before and after native execution, compare the designated saved XML, VM state, existing operation database checksum and boot-settings presence. The test run left all unchanged and removed its RAM test executable. Local failure injection additionally covers changed tuning before submission, drift between live and saved halves, changing observed balloon allocation, malformed/missing values, mismatched disk sources, advanced limits and network stop/restart races. The latter requires explicit `--live`, preserves the generated device fragment and never falls back to a config write.

Browser fixtures now include review invalidation during pending responses, changed fields/operations, expired plans, scope-specific target lists and active/saved storage differences. They do not access the denied native WebGUI origin or establish native theme/browser compatibility.

The latest native hardware run also checked all 236 current catalog values, not just representative labels, in English/Dutch/fallback. The new daemon matched the same sysfs and stopped-VM observations, and all before/after identity and cleanup checks passed. No previous package-lifecycle result is silently reassigned to this newer package.


## Saved NIC add/remove test

`tests/integration/native_network_test.go` is opt-in with `AVM_TEST_NIC_CONFIG=1`, `AVM_TEST_VM_UUID`, a fresh `AVM_TEST_NIC_MAC`, an existing `AVM_TEST_BRIDGE` and an empty private `AVM_TEST_STATE_DIRECTORY` on the selected pool. The extra runner boundary permits exactly one config-only attach and one config-only detach of that new link-down device. It checks that the designated VM remains stopped and that matching durable task intent exists before each command. All other commands are restricted read operations.

The corrected native test passed on 7.3.4. Both tasks were verified, duplicate submissions returned the same task, and saved XML exactly matched the pre-test definition afterward. No VM was started, no existing interface changed, and no full XML definition was submitted. The initial sysfs inventory attempt failed before any task submission because `bonding_masters` is a control file. Its empty journal and the successful run's two records remain in separate test subdirectories on the SSD pool. The successful journal also retains its 16 MiB operation reserve. The original parent journal and boot settings were unchanged. RAM executables were removed.

For further acceptance, use prepared running Linux and Windows guests, occupied/unprepared Q35 ports, guest refusal, stop/restart during unplug, bridge replacement and concurrent native edits. Verify separate live/config outcomes and retained locks after interruption. No forced shutdown is part of this test.

## Disk safety checkpoint

The opt-in `TestNativeDiskSafetyReadOnly` uses the designated stopped VM and fresh SSD images. Its runner allows read-only virsh and exact-path qemu-img info for explicit offline files only. It validates RAW/QCOW2 metadata and pool identity, accepts independent-image previews despite known unrelated snapshots, and rejects existing recovery files. No job or device command is submitted.

`TestNativeDiskConfigCycle` allows exactly four config-only device commands: attach/detach one fresh RAW image, then attach/detach one fresh QCOW2 image. Each command checks the stopped VM, exact disk/slot/path/format and durable intent. It rejects starts, live mutations, full definitions and image writes. Four task records, duplicate-submission identity, exact final XML and image checksums passed on 7.3.4. Journals are retained on the SSD pool. Cleanup removes images only after success and fresh all-domain active/saved reference checks; failure retains them.

The initial cycle exposed a positional boot-disk eligibility bug after successful attachment. `TestNativeDiskConfigRecovery` validates that original successful task and creates a new reviewed detach, preserving both records. It restored original XML. A subsequent fresh full cycle passed. This recovery procedure does not automatically retry an uncertain command. Running-guest hotplug and broader failure/recovery acceptance remain outstanding.


## Protection checkpoint (2026-11-15)

- Read-only snapshot endpoint: designated stopped VM UUID, known native catalogue entry, two stat/allocated-byte comparisons, unchanged catalogue inode/content/timestamp, saved XML/state/journal/boot settings.
- Read-only backup endpoint: explicit configured data-pool directory, empty host/UUID-scoped listing, unchanged directory entries and timestamp. Run separately from writers to avoid invalidating the no-write comparison.
- Internal repository: opt-in `TestNativePoolRepository` with an existing empty root-private `repository-*` directory beneath the authorized test backup path. Synthetic 9-byte config and 8-byte disk artifacts only. Successful publication/independent verification, duplicate refusal and a retained incomplete set were checked before exact test-file cleanup.
- Temporary executables/configuration/socket stayed in RAM. Test data stayed on the data-pool. Native 366-message English/Dutch/fallback catalog values matched the packaged sources.

Remaining gates: real VM backup boundaries and downtime policy, live freeze/thaw coordinator crash tests, shutdown-state firmware/TPM/secret capture, power-loss durability, Linux/Windows/TPM-bound restore, full/missing/read-only/moved pools, safe retention and chain mutation. Synthetic byte copies do not satisfy these gates.


Native integrity-task test: mutations disabled, isolated SSD-pool journal, synthetic data-pool set. Assert intact success, same task ID on duplicate submit, incomplete-set preview rejection, corrupt-data failure, two terminal jobs, unchanged original VM/parent journal/boot settings and unchanged artifact mtimes for the read-only success. Preserve the job journal and remove only the exact synthetic files after all jobs settle. Retained journal: `/mnt/ssd-pool/advanced-vm-test/state/verify-1f0730d43905/operations.sqlite`. No real VM backup or restore was performed.

## Native stopped backup, isolated restore and boot (2026-11-15)

On 7.3.4, the designated stopped Windows VM was copied through the actual task service to the independent data-pool destination. Its 30 GiB QCOW2/RAW chain was flattened into RAW, with saved XML, raw UEFI code and NVRAM. The task published after checksum readback; an independent `qemu-img compare` matched the original logical sectors. Duplicate submission returned the same job, and the read-only submission route rejected creation.

The actual restore workflow staged verified sparse files in the SSD restore directory, generated a new identity and remapped all disk/firmware paths while removing interfaces. Another independent image comparison matched the backup. A separately reviewed definition job validated all staged artifacts and registered a new stopped VM, with no interfaces and autostart disabled.

A bounded boot test started only that isolated recovery copy after checking host memory headroom. The guest agent answered and identified Microsoft Windows 10/build 19044/x86_64. Guest-agent graceful shutdown completed. Original saved XML and every other domain's state stayed unchanged. This is a successful boot test of this point/configuration, not a TPM/application-consistency or general platform certification. The beta UI does not automatically label arbitrary backups restore-tested.

Temporary RAM test daemons/configuration were removed. Successful backup, recovery files, stopped recovery VM and their SSD journals are retained. Later boot writes mean recovery files no longer match their original staging checksums; this is expected and must not be hidden by the ready marker. Public release and maintenance-window tests remain outstanding.

## Backup retention and optical media on Unraid 7.3.4

A private data-pool fixture produced two small, synthetic stopped-mode sets through the backup coordinator. With a keep count of one, the second publication removed the older set and the replacement passed an independent integrity check. Storage ownership inspection used real host domain XML, snapshot catalogues and mounts. The designated VM and the production backup repository were outside the synthetic capture. Local failure injection covers a failed replacement, changed policy and replacement, linked or unexpected files, active references, unresolved operations, recovery holds and interruption after quarantine.

An independent embedded libvirt/QEMU instance used a newly created, networkless 64 MiB test guest with a SATA CD-ROM. The plugin's normal review, apply and verification adapters inserted and ejected an ISO in saved configuration. With QEMU running they inserted, replaced and ejected ISO media live and verified combined live/saved changes. A live-only insert left the saved tray empty. The test used ISO 9660 files on the SSD pool and removed the private guest afterward. It measured hypervisor state, without a guest operating system reading the disc. Existing system VM states and saved definitions matched before and after.


### Live backup and external snapshots

Build the Linux amd64 test binary with `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go test -c ./internal/protection`. Run `TestNativeLiveProtection` and `TestNativeLinuxAgent` on an Unraid 7.3.4 test machine. Each requires a newly allocated, empty, private directory: `AVM_LIVE_FIXTURE=/mnt/ssd-pool/advanced-vm-test/live-<unique>` and `AVM_AGENT_FIXTURE=/mnt/ssd-pool/advanced-vm-test/agent-<unique>`. Tests create their own short-lived embedded libvirt sessions. The Linux guest uses a private tmpfs initramfs assembled from the installed kernel, guest agent, shell and modules. It has no network devices. Test sets and deliberate interrupted-chain evidence remain inside those two private directories until the operator disposes of the fixtures.

## Multi-point snapshot rotation

Run the opt-in native Linux agent and live protection tests on private SSD fixtures. The Linux guest writes four distinct markers around four due occurrences driven by a controlled scheduler clock. With retention set to two, inspect the two surviving catalogue entries, their parent relationships, removed overlay paths and current guest data. With the test VM stopped, flatten the relevant images independently and read each marker from ext4. The separate two-disk fixture holds a foreign reference and injects an interruption between interior commits. Check that the pending intent and both overlays are retained and subsequent mutation is refused.

## Selected snapshot and live backup restore

On 7.3.4, exercise the snapshot timeline and submit an offline restore in a private domain with multiple managed checkpoints. Record the original UUID, hardware, current guest marker and selected marker. Verify the restored disks by an independent offline read, boot the guest and write a new marker. Stop it, restore the generated pre-restore point, verify the original marker and boot again.

On two disks inject an interruption after preparing the first disk, after the definition switch, between catalogue and ownership publication, and before the terminal journal commit. Check that unswitched staging leaves the original definition intact, recovery refuses stale inspections, and repeated metadata finalization preserves the correct set without repeating disk operations. Verify that the recovered VM can be reviewed again.

For live backup restore, stage an eligible two-disk BIOS set and define the isolated VM through separate reviewed tasks. Compare each staged disk against its backup, confirm the new UUID, network isolation, stopped state and autostart setting, then start the private copy while the original VM runs. Read the native notification configuration and verify its actual archive location without sending outbound messages. [Native evidence](../tests/evidence/native-snapshot-restore-2026-11-15f.json)

## UEFI/TPM and provisioning acceptance

The native suite uses two exclusive pool directories and private embedded libvirt drivers. A Linux UEFI guest with swtpm 0.7.3 and a TPM 2.0 CRB device independently verified its EFI variable and TPM-bound secret on the recovered VM and the original. A second fixture deployed two independent BIOS instances, read back NoCloud files from the read-only seed and exercised startup ownership, missing agent readiness and successful dependency order. Windows BitLocker, cloud-init consumption inside a distribution image, an actual array cycle and Unraid 7.2/7.4 remain separate acceptance gates. [Native evidence](../tests/evidence/native-uefi-tpm-provisioning-2026-11-15g.json)

## Simulated host power loss

Run the opt-in two-kernel acceptance suite to test power loss during offline relocation. Both machines boot with the native Unraid kernel and libvirt, dedicated Btrfs storage and the candidate daemon. The controller kills only its own QEMU children. It tests source, destination and joint outages, native autostart, durable job stages and explicit recovery by reading both registries and the guest-written disk marker. [Reproduction steps](../tests/powercut/README.md) · [Measured results](../tests/evidence/simulated-powercut-2026-11-15m.json)

On 15 November 2026, 7.3.4 with beta 2026.11.15m passed six interrupted moves and a seventh cold boot after explicit destination autostart. A cut during copying or just before source autostart disable booted only the source. A cut after the disable kept the surviving source off. Cutting just after undefine restored a stopped source definition on Btrfs, and inspection kept ownership there. A destination power loss before define left both guests absent and permitted reviewed completion. Losing the destination's completion reply left one stopped destination and permitted verification of that registration. All six journal stages matched after reboot. The final destination boot wrote the guest marker. The physical host kept its original boot ID and its six running domain UUIDs.

## 2026.11.15h native acceptance

A Debian 12.15 VM deployed from a plugin template finished NoCloud first boot and allowed SSH with the requested user and key on an isolated bridge. Offline RAW, QCOW2, monolithic VMDK and VHDX imports passed logical disk comparisons. The OVF fixture verified CPU, memory, disk, network mapping and optional-resource reporting. An exported and reimported Linux UEFI guest read its original firmware variable and unsealed its TPM-bound secret. Windows BitLocker, additional guest distributions and native Unraid 7.2/7.4 validation remain open. [Native acceptance record](../tests/evidence/native-cloud-transfers-2026-11-15h.json)

## Live CPU, RAM and disk relocation on Unraid 7.3.4

The opt-in `TestNativeAdvancedResources` test boots a Linux kernel and a minimal guest agent in a private libvirt instance and network namespace. The task engine submits reviewed preparation, persistent CPU/DIMM additions, a live RAW move and live-only additions through the SQLite journal. Injected failures before and after pivot exercise stale inspection rejection, explicit mirror cancellation and persistent mapping repair. In-guest writes and a cold start check data routing and restart paths. See the [operator guide](HOTPLUG_RELOCATION.md) for counts and scope.

### Cross-pool and Windows acceptance

Set `AVM_CROSS_POOL_FIXTURE` to an empty private test directory on the second pool alongside `AVM_HOTPLUG_FIXTURE` to exercise the SSD/data return path. The native test checks distinct filesystem devices, guest write routing, retained source contents and the restarted disk path. A separate disposable Windows copy booted without network or host devices and verified DIMM adoption while rejecting live CPU adoption in two topologies. [Measured outcomes](HOTPLUG_RELOCATION.md)

## Full backup power policy and original identity

Run the protection package's Linux amd64 test binary on the lab host with `AVM_BACKUP_RECOVERY=1`, an empty private `AVM_TPM_FIXTURE` under the existing SSD test directory, and `unshare --net -- ./protection.test -test.run '^TestNativeUEFITPMRecovery$' -test.timeout 7m -test.v`. The embedded libvirt registry lives in RAM and the guest uses its own pool files. The fixture builds a UEFI guest from the host kernel, qemu-guest-agent, swtpm and TPM2 tools.

The guest can ignore one shutdown request. The test checks power state and backup publication on timeout, revokes consent between review and execution, then exercises a permitted shutdown. During registration it injects a failed journal checkpoint before define. It validates both replacement of an existing registration and recovery of an absent one. Each recovered guest must boot, read its UEFI variable and unseal the enrolled secret. Compare SHA-256 of the previous disk, NVRAM and TPM state after both restored boots. [Measured results](../tests/evidence/native-backup-original-2026-11-15n.json)


## Live disk growth under concurrent guest I/O

The [test payload](../tests/live-growth/scenario) is intended for the simulator's isolated userspace. Compile [the guest init](../tests/live-growth/guest_linux.go) for Linux amd64 with CGO disabled, pack it as `/init` in a newc/gzip initramfs and place the kernel and initramfs at `/lab/grow-kernel` and `/lab/grow-initrd.gz` in the outer simulator. Provide an empty libvirt registry, private Btrfs test pool, packaged daemon socket and the `avm-disk-lab` simulator hostname. For the `guarded` scenario, move the real simulator virsh to `/usr/bin/virsh.native` and put the [interlock](../tests/live-growth/virsh-interlock) at `/usr/bin/virsh` inside that disposable userspace. The `legacy` scenario uses the simulator's stock executable.

1. Use an isolated libvirt registry and a fresh 32 MiB VirtIO image. Exercise RAW and QCOW2 separately. Before boot, seed distinct sectors at 1 MiB and 30 MiB. Inside the guest, repeatedly verify the sentinels and synchronously write and reread a checksum-protected sequence record.
2. Preview a 64 MiB target. On a stock 7.3.4 simulator, verify that inventory disables growth and that directing the same request to the daemon also fails. Use an explicit CLI growth only as a storage control on the disposable disk. On the guard-capable reference stack, use the packaged daemon for preview, submission and task verification.
3. Require the guest to observe 64 MiB, write above the old boundary and refuse a preview back to 32 MiB. On the reference stack, hold a valid 80 MiB request at the virsh boundary after the service's final checks. Use an independent libvirt client to grow to 96 MiB. Require the guest to write at 88 MiB before releasing the held command. Check its exit status and the task's final state.
4. Shut down cleanly, read capacity from the offline image, and cold-boot. Require the guest to see 96 MiB, the original write sequence and data at all four offsets, including the region that the stale request would have removed. [Measured results](../tests/evidence/simulated-live-disk-growth-2026-11-15p.json)

## Boot-device write measurement

The [measurement payload](../tests/boot-writes/measure) runs inside each disposable simulator after package startup. It expects the simulator hostname `avm-flash-lab`, a fresh test UUID in `/lab/guest-id` and the profile in the exported `mode` environment variable (`monitoring`, `disabled` or `history`). Run the same release package on three isolated guests with private USB mass-storage devices mounted read/write at `/boot`, separate pool devices, and one defined VM providing statistics. Use one guest with ordinary monitoring, one with collection disabled, and one with monitoring plus pool history. Complete initial installation and settings changes before collecting the baseline.

1. Write, fsync and remove a control file on the private boot volume. Confirm its block-device counters increase. Sync the filesystem and record write completions, sectors written, discard completions and sectors discarded from the USB device's sysfs statistics. Record the settings inode, size, timestamps and SHA-256.
2. Apply the unchanged current settings through the packaged daemon socket each minute. Require `changed=false`, sync the boot filesystem and recheck every counter and file observation. Verify current VM samples when monitoring is enabled, an empty collector when disabled, and readable VM-specific history from the pool when enabled.
3. Use elapsed monotonic time. The full 24-hour profile requires at least 86,400 seconds, the same service process throughout, all assertions passing and a final success record. A shortened run records its own duration and outcome separately. Retain the last verified observation and mark an early exit as incomplete. The result covers steady-state writes. Installation, an explicitly changed configuration and shutdown have separate write policies. [Measurement record](../tests/evidence/simulated-boot-writes-2026-11-15p.json)
