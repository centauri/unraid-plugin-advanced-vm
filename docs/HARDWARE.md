# VM hardware

**Processor → CPU scheduling weight** adjusts relative shares under CPU contention. Choose the offered application scope and review the value. A quota caps CPU time separately. **Machine and firmware → Boot order** moves one recognized disk, optical drive or network option to first place and retains the relative order of the others. Libvirt may expose boot classes or individual devices. The saved order takes effect on the next full start.

**USB devices** lists the host port, product and active/saved owners. Choose the device and application mode. A live-only change ends when the VM stops. A saved change applies at the next full start. USB storage, hubs, network devices, vendor-specific interfaces, ambiguous product IDs and devices reserved by another VM are blocked. Check the owner's name and the review before detaching a device.

The section menu separates Processor, Memory, Hotplug preparation, PCI devices, Host hardware, and Machine and firmware. Select a component to compare active and saved values and see its available operations. Host CPU and IOMMU inventory is loaded on request.

**Memory → Edit assigned memory** starts with the saved startup and maximum memory in MiB. Enter the new values, select **Review memory change**, then **Save memory settings**. The definition takes effect at the next full stop/start. Equal values assign fixed RAM. A working balloon driver is required for the guest to reach a lower target. Hosts with prepared NUMA or memory-device layouts also expose their separate preparation and live expansion controls.

**Processor → Edit assigned processors** sets the saved vCPU count for fixed layouts. Existing sockets and threads are preserved by changing cores. A count that would orphan a pin or conflict with NUMA or per-vCPU assignments is blocked. Use **Edit full VM configuration in Unraid** for advanced layouts. Firmware and PCI sections link to the selected VM in the native editor.

Open a VM’s **Hardware → Processor** section to compare active and saved CPU settings: CPU mode/model, maximum vCPUs, topology, default CPU set, vCPU pinning, emulator pinning and I/O-thread pinning. A stopped VM has no active definition. A missing value is displayed as unavailable, not copied from the saved definition. Unspecified topology dies/clusters display their default of one only when a topology definition exists.

Opening the PCI or Host hardware section reads the host. It returns physical logical-CPU IDs, online state, socket/core IDs, thread siblings, PCI vendor/device/class identifiers, bound drivers and IOMMU groups. It uses the fixed Linux sysfs paths below, without external commands. No monitor is started, configuration saved or persistent hardware cache created. The observation time is visible. With monitoring enabled, the open section refreshes at most once every five minutes. With monitoring disabled, opening the section reuses an observation less than a minute old.

| Source | Read boundary |
|---|---|
| `/sys/devices/system/cpu/` | `present`, `online`, and each present CPU's topology package/core/sibling attributes |
| `/sys/bus/pci/devices/` | Valid PCI addresses, ASCII vendor/device/class attributes, driver and IOMMU-group symlink names |
| Active/inactive libvirt domain XML | CPU topology/pinning and PCI host source addresses; guest PCI addresses are not host identities |

The reader admits at most 4,096 CPUs/devices and 4 KiB per attribute, with a three-second request context checked between reads. It never opens PCI configuration space, BARs or ROMs, or accesses bind/unbind/reset controls. Kernel file reads are not forcibly interruptible in the middle of a system call; this is a bounded-size read workflow, not a hard real-time deadline guarantee. Missing/negative CPU topology and missing group/driver information stay unknown. API clients cannot supply sysfs paths. Hardware data stays behind the same authenticated native gateway and root-only Unix socket as the VM inventory.

## PCI assignments and possible conflicts

For explicit PCI passthrough (`hostdev type=pci` and `interface type=hostdev`), the view lists active/saved presence, the observed driver, group, member devices and any overlapping assignments in other loaded VM definitions. Matching addresses and different devices in the same observed IOMMU group are reported separately for active and saved definitions. A saved assignment in a stopped VM is a possible future conflict, not proof that two VMs currently own a device.

This is an inspection aid. An IOMMU group does not by itself establish that a device is safe or available for passthrough. The UI does not change host isolation, VFIO drivers, native bindings or boot arguments. It does not claim full conflict detection when a VM definition or source address is unavailable. Group checks require corresponding hardware/group data. USB, mediated devices and dynamically allocated PCI devices require separate inspection. Inventory reads are not atomic with edits in the native VM Manager; refresh and validate again before future assignment changes.

## Validation

Local tests cover host source versus guest PCI addresses, explicit PCI NICs, unknown addresses, offline CPUs, group zero, missing topology, malformed/bounded input, cancellation and unchanged fixture files. Browser fixtures verify explicit loading with monitoring disabled, active/saved differences, shared-group overlaps, unknown-state warnings, inert hostile names, Dutch text, keyboard access and narrow/light/dark layouts.

On Unraid 7.3.4, a temporary RAM daemon returned 12 logical CPUs, 35 PCI devices and 24 IOMMU groups matching independent sysfs reads. Eight VM definitions remained readable; the designated stopped VM's CPU summary matched its inactive XML. Native PHP catalog checks covered 203 messages in English, Dutch and fallback modes. The VM XML/state, existing operation journal and boot settings were unchanged. This does not validate live passthrough changes or the authenticated WebGUI browser path.

## References

The interpretation follows [libvirt domain XML](https://libvirt.org/formatdomain.html), [Linux CPU topology](https://docs.kernel.org/admin-guide/cputopology.html), [PCI sysfs access](https://docs.kernel.org/PCI/sysfs-pci.html) and [VFIO group semantics](https://docs.kernel.org/driver-api/vfio.html). No additional PCI database or runtime package is installed; descriptive vendor/product names are not currently resolved.

## Hardware expansion (2026.11.18d beta)

The field editors read active and saved values from libvirt. Each form submits only its changed, named fields. The server checks the complete resulting definition, binds the review to its current revision and rechecks immediately before applying it. A secure XML read preserves VNC passwords and other unrelated content. A changed definition is never restored from a stale browser copy. Pending changes include these additional fields.

| Location | Editable fields and scope |
|---|---|
| Overview → Edit VM information | Display title, description, and stopped-VM rename. Rename keeps UUID and disk paths. Existing native catalogue directories under either name, libvirt snapshots, managed saves, active guests and name collisions block it. |
| Overview → Unraid VM metadata | Existing native template name, icon, OS identifier and guest WebUI URL. URLs cannot embed credentials. The native template name is separate from the VM name. |
| Hardware → Processor | Fixed sockets/dies/clusters/cores/threads, CPU mode/model, cache exposure and migratable flag. Host capability/CPU comparison validates requested CPU models/features. Existing feature policies can be changed and named policies can be added. Saved-only; existing pinning and unrelated CPU XML survive. |
| Hardware → Memory | Existing startup/maximum and hotplug editors, plus memory source/access/allocation and page-merging policy. Prepared NUMA, huge-page and memory-device layouts retain their specialized preparation workflow and reject generic backing edits. |
| Hardware → Hotplug preparation | Reserve 1–16 free Q35 PCIe root ports while stopped. Preserve occupied addresses and existing identifiers; reject mixed/ambiguous bridge layouts. The requested count is remaining free ports, not total controllers. |
| Hardware → I/O threads | Add/remove threads and change polling/worker-pool parameters live, saved, or both. Assign threads to VirtIO disks through Disk tuning. Referenced threads cannot be removed. Existing CPU pinning remains under Processor. |
| Hardware → Power event policies | Response to guest poweroff/reboot/crash, independently live/saved/both. These operations do not send a power event. QEMU poweroff/reboot supports destroy/restart here; preserve and core-dump policies are offered only for crashes. |
| Hardware → Display and input | Existing virtual video/sound models, video memory/heads, VNC keymap/sharing, USB input type. Saved-only. Existing passwords/listen addresses/audio routing survive. Device creation and arbitrary audio backends are not part of these editors. |
| Hardware → Clock and watchdog | Existing clock/timer settings and watchdog action, saved-only. No claim of a verifiable live watchdog-action adapter. |
| Hardware → USB devices | Existing physical USB workflow plus saved model edits for standalone qemu-xhci/nec-xhci controllers. Companion-controller conversion is blocked. |
| Hardware → Machine and firmware | Same-chipset machine revision on a stopped BIOS VM, checked against host capabilities. Firmware conversions, existing NVRAM/TPM machine transitions and chipset conversion remain blocked with the native-editor route. No automatic conversion or replacement of firmware state. |
| Storage → selected disk | Cache, I/O backend, discard, zero detection, queues, serial and existing I/O-thread assignment. Saved-only; data files stay in place. Native hd* VirtIO secondary disks can use the existing guarded detach workflow. |
| Network → selected adapter | Model, MAC, queues and trusted RX filters, saved-only. MAC changes are checked against all VM scopes and host interfaces. Existing live destination and link controls are separate. |

Generic fields are bounded schemas, not an XML editor. Unsupported device layouts or unqualified conversions are refused, rather than converted implicitly. New display/audio/USB-controller model combinations have schema/unit coverage; they do not all have guest-driver qualification. Their saved-state readback does not prove guest acceptance.

### Storage compatibility

An exclusive native `/mnt/user/<share>` alias is accepted only when it resolves exactly to that share on one direct local pool, with no further path indirection. Writable RAW/QCOW2 images can reside on genuine ZFS child datasets. Mount-source identity must match the dataset hierarchy. Missing pools, foreign/bind/stacked/read-only/boot-device mounts, hard links and snapshot directories are rejected. This does not relax the separate direct-pool requirement for operation databases.

Recognizing `hdd` as VirtIO uses the bus, address, explicit boot role and file identity. `hd*` devices without an unambiguous boot role remain protected. Grow remains grow-only: a host lacking the guarded live-resize API still offers an eligible offline workflow, not an unsafe legacy live fallback.

### Execution and recovery

New saved edits use the existing `save_hardware_definition` job stage. Runtime policies record a checkpoint before each scope, use a host boot ID and numeric running-domain identity, and verify each result independently. Both-scope changes apply live first. A later saved-stage failure is partial; a timeout is reconciled from actual state. On restart, inspection reports observations without replaying the command. Thread removal checks disk, controller and multiqueue references.

No new background collection, periodic job, telemetry destination or boot-device write policy is introduced. The operation journal continues to live on the selected pool.

### Qualification

See `HARDWARE_EXPANSION_RESULTS.json` for bounded evidence. An isolated Unraid 7.3.4 kernel and private libvirt registry exercised a running Q35 Linux guest, direct ZFS child dataset and native exclusive-share alias. It verified prepared-port NIC hotplug and network traffic, hdd removal/reattachment with the same guest-visible SHA-256, fixed CPU topology/feature preparation, memory backing, metadata/timer/watchdog settings, saved adapter queues, live policy and I/O-thread add/tune/remove, reference refusal, cold-start persistence and stopped-VM rename. Production guests and their snapshots were not test subjects. This is not a compatibility claim for every Unraid release, guest driver or hardware model.

### Windows qualification and candidate e guards

See [Windows hardware acceptance](WINDOWS_HARDWARE_ACCEPTANCE.md) for independent live-thread and guest-I/O checks. Network queues require the native `virtio` model. Direct-I/O disk tuning inspects storage identity and refuses checksummed Btrfs images, offering buffered alternatives without changing inode attributes. These guards are installed and visible in the owner’s Unraid 7.3.4 WebGUI as of beta e.

## Stopped platform and NUMA editors

**Machine and firmware** offers a firmware boot menu and timeout, BIOS to UEFI preparation using the installed Unraid OVMF pair, and a fresh CRB or TIS software TPM 2.0. Prepare an EFI bootloader inside the guest and retain a stopped backup before switching firmware. EFI preparation uses a new UUID-specific variable file. The review checks both firmware files, native storage, domain capabilities and snapshot inventory. Existing variable files and TPM state block initialization. Changing only the interface of an existing emulator preserves its backend and can still trigger BitLocker recovery. Conversion of existing secure-boot keys, physical TPMs and encrypted TPM backends requires a separate procedure.

**Memory** supports a fixed guest NUMA topology of up to 16 cells. Allocate all vCPUs exactly once and distribute the complete configured memory in MiB. Removing all cells restores a flat topology. Existing hotplug, huge pages or advanced cell policies block layout replacement. Existing cells have separate memory access and discard controls. Host placement accepts explicit host node IDs for strict, preferred or interleaved allocation. Review verifies that the chosen nodes exist. Memory availability at the next boot remains a host runtime condition.

**PCI devices** offers complete GPU/audio groups already bound to vfio-pci. Review checks authoritative sysfs membership, active and saved domain ownership, device identities and host drivers. All functions are included in the same saved definition. Non-display/audio members, boot-device removal, ambiguous ownership and partial group assignments block the action. Libvirt assigns guest addresses at definition time. Existing PCI assignments also expose the option ROM BAR. Physical display output and guest GPU drivers require a hardware test.
