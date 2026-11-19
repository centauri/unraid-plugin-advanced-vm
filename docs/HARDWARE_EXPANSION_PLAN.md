# Hardware management expansion

Status: bounded implementation delivered in local 2026.11.18d beta. Baseline: 2026.11.18c; audit of a running Q35 Linux guest. See HARDWARE.md and HARDWARE_EXPANSION_RESULTS.json for implemented schemas and qualification. Unsupported firmware conversions, arbitrary NUMA reconstruction and mixed/companion controller transformations remain explicitly guarded; this is not a claim that every XML field has a safe generic editor.

## Outcome and invariants

Offer native, section-based editors for the supported configuration fields, with current/saved values, inline reasons, immutable previews and durable jobs. Preserve UUID, disk contents, native metadata, passwords and unrelated XML. Runtime-generated aliases, paths and security labels are not editable. Never silently turn a live request into a saved-only change or restart a VM. No automatic edits to existing production guests, including dev-tillforge-01 and protected PLSNL 01 MPOS and its snapshot.

Use the existing PHP/Go task architecture, local frontend assets and English/Dutch catalogs. Named operations only; no arbitrary XML, command or QMP input. Logs and telemetry retain the existing RAM/pool policy. No recurring flash writes. New operations use the pool journal and VM/resource locks; active/inactive revision checks remain necessary because the native editor does not participate in these locks.

## Delivery sequence

| Phase | Work | Acceptance gate |
|---|---|---|
| A — Storage compatibility | Identify secondary VirtIO devices by bus, explicit boot role, source and PCI address, accepting native hd* names. Retain boot and shared-chain guards. Accept verified native exclusive-share aliases and genuine ZFS child datasets for relevant image operations. Keep the grow-only requirement on legacy libvirt. | Unit/contract tests for hdd vs protected hdc, wrong bus/duplicate target, shared images, aliases, foreign/bind/read-only/boot mounts. Simulator detach/reattach retains data; no product claim of legacy guarded live resize. |
| B — Hotplug preparation | Add a saved Q35 PCIe root-port reservation editor, preserving occupied addresses and unknown controllers. Show free/prepared slots and bring it together with existing CPU and DIMM preparation. Include active/saved limits and pending changes. | Root port allocation does not collide with multi-function slots or existing chassis/ports; no live reservation; rejected malformed/custom topology. Simulator cold start then connected NIC/disk hotplug. Existing CPU/RAM qualification retained. |
| C — Narrow saved hardware editors | Schema-based named fields for CPU mode/model/topology/features; disk cache, discard, I/O, queues, serial and IOThread assignment; NIC model/MAC/queues/RX filters; Unraid metadata; platform/machine/firmware, graphics/audio/input/USB, clocks and memory backing/NUMA. Each schema admits only a bounded, explicitly supported shape and uses host-derived choices where compatibility is needed. | Invalid values, unsupported layouts, duplicate identities, stale edits and arbitrary paths/fields rejected. Exact target-field readback and preservation of namespaces/unrelated XML/secrets. Browser checks for section placement, scope, field guidance, disabled states and pending differences. Machine/firmware changes require a stopped guest and explicit compatible firmware state; never auto-convert NVRAM or TPM. |
| D — Live management extensions | Named libvirt lifecycle-policy operations and IOThread creation/deletion/tuning with per-scope verification; deletion blocked when a disk/controller references the thread. Watchdog action offered only through an adapter whose live state can be read back and reconciled; otherwise saved-only. Device model, MAC/queue, timers, memory backing and platform edits initially use saved/offline workflows unless separately qualified. | Duplicate/stale/timeout/partial tests; live-only leaves saved XML unchanged; both verifies each scope. Simulator exercises runtime policies and thread add/pin/remove while preserving guest uptime. Unverifiable live watchdog state remains unavailable, with a reason. |
| E — UI, integration and release | English/Dutch native catalogs; appropriate existing Hardware, Storage, Network and Overview sections. Reuse controller navigation, capacity controls, inline notices and review widgets. Package a beta, retain recovery inspection and update documentation with exact evidence/remaining limits. | Go race/vet, TypeScript, locale/package/gateway checks, browser suite and isolated native scenarios pass. No dev assets in package, no public upload or host-wide disruption as part of these changes. |

## Operation contracts

Saved edits validate a named schema and actual target device, generate a minimal XML patch from fresh inactive XML, record source and result revisions, re-read the secure definition before applying and verify the requested fields afterward. Unknown elements are preserved. A changed definition cancels admission; an uncertain define result is inspected rather than replayed. Running guests may queue supported saved changes; structural prerequisites that need stopped-state inspection are explicitly offline. The UI must never confuse “saved while running” with “applied live”.

Live operations bind the host boot ID and libvirt running instance, journal intent before each command and re-read both scopes independently. Both-scope jobs apply live first; a saved-stage failure is partial/recovery-required. Cancellation ends at the first committed mutation. No blind rollback or replay after restart. Driver/guest refusal does not imply the operation was unapplied.

New PCIe capacity is prepared before boot. CPU maximum and DIMM ceiling/NUMA preparation reuse the existing guarded workflow, with no unsolicited onlining inside a guest. Reducing fixed CPU counts must not orphan pinning. Ballooning is not memory hotplug. The legacy host's missing atomic grow-only flag is not bypassed by a racy read-then-resize fallback.

## Field boundaries

- CPU: full fixed topology and explicit modes/features; prepared/per-vCPU/NUMA shapes need specialized validation. CPU model changes require next start. Live quotas and pinning already exist.
- Storage: distinguish image relocation, bus/controller move and tuning. Preserve native hd* VirtIO identity. Boot disk removal remains blocked. SATA/SCSI connection changes retain their existing saved-only boundary pending separate native qualification.
- Network: destination changes retain journaled live reconnect. New model/MAC/multiqueue fields are not treated as an ordinary destination change. MAC ownership includes all active/saved VMs and host interfaces.
- Firmware/platform: never replace an existing UEFI variable store or software TPM silently. Select compatible installed firmware and validated machine choices; unsupported conversions explain why they are unavailable.
- Metadata: name changes are separate from display title; native snapshot catalogues and name-derived resources need coordinated handling. Do not rename a VM with unresolved name-dependent state.
- Runtime policies: lifecycle changes are distinct from issuing shutdown/restart. Watchdog hardware and watchdog action are separate fields. QMP capability alone is insufficient without persistent-state and readback support.
- Security: generated DAC labels, emulator executable paths and arbitrary backend scripts are not user-editable. Never alter host VFIO/isolation/kernel settings.

## Validation environment

Use disposable guests in an outer Unraid kernel with private libvirt registry, pool-backed operation state and no external uplink. Capture protected production XML/state/snapshot/file identities before and after. Mount-loss/capacity tests use owned storage only. Gracefully stop guests, power down only the simulator, verify no open references and remove only the owned scratch directory. No 12-hour monitoring task is introduced.

A feature is complete only when its implementation, UI, targeted failure checks and documented qualification are present. Record unsupported combinations explicitly; do not promote them based on a successful XML definition alone.

## Delivery record

A and B have native isolated-host acceptance for the audited RAW/hd*/exclusive-share/ZFS/Q35 combination. C supplies the bounded editors listed in HARDWARE.md, including name/metadata, and preserves unknown XML. Firmware conversion, arbitrary NUMA reconstruction and companion-controller conversion require their own recovery/topology implementations and are not silently included. D supplies lifecycle policies and I/O-thread add/remove/poll/worker-pool tuning with live and saved verification; watchdog action stays saved-only because a safe live verification adapter is still absent. E includes local/race/contract/browser checks and an installable beta. Production installation and public publication are separate from this local build.
