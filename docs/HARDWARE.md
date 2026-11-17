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
