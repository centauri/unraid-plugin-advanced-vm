# Network adapters

Select an adapter by MAC address in the Network menu. Its pane shows connection, link, bandwidth and removal controls with device-specific restrictions. Expand **Active and saved configuration** to inspect the bridge, direct host interface or libvirt network. **Add network adapter** opens a separate attachment form. Adding and removing adapters are separate reviewed operations, alongside the existing link/bandwidth editor. VM changes remain experimental and disabled by default.

**Edit network connection** selects an existing Linux bridge, eligible physical/bond interface or configured host VLAN. The displayed VLAN ID and parent come from the host. Review and save to keep the adapter MAC, model, guest PCI address and boot order. Choose the scope explicitly: a supported live change applies while the VM runs, and a saved-only change takes effect at its next full start. The operation does not configure a host VLAN or switch port. Trunks, virtual ports, custom tap devices and specialized direct modes use the native editor.

## Switch the connection of a running VM

Select the MAC under **Network**, then choose **Destination network** and **Apply network change**. A VirtIO, E1000 or E1000e adapter using a libvirt-managed tap on a Linux bridge supports **Apply live** and **Apply live and save** when the destination is also a Linux bridge. The initial selection is **Apply live and save** when both definitions support the operation; otherwise only applicable modes are offered. A live switch can interrupt traffic and may require renewing the guest IP configuration on a different network.

On a VLAN-filtering bridge with compatible libvirt, **Access VLAN (optional)** accepts one VLAN ID from 1 to 4094. Leave the field empty to use the bridge default. The guest sends and receives untagged Ethernet frames. Host bridge configuration, upstream switch ports and IP configuration are managed separately. A direct VLAN interface such as `bond0.23` uses macvtap. Supported adapters can change the lower interface through a journaled live reconnection, described below. The pane explains the applicable mode when the destination changes.

The service binds the review to the VM boot instance, adapter and host interface indices. It requests the live update by numeric domain ID and checks the active XML, tap master and access VLAN membership. The saved update uses the inactive adapter fragment. A combined operation with verified live state and an unverified saved update reports a partial result. Inspect the task to read both connections before acknowledging an interrupted change.

Linux bridge access tagging requires libvirt 11.0 or later. [Libvirt domain network interface documentation](https://libvirt.org/formatdomain.html#setting-vlan-tag-on-supported-network-types-only).

The [isolated 7.3.4 acceptance result](../tests/evidence/live-bridge-2026-11-16k.json) records the tested scopes, guest models and packet checks. The [scenario](../tests/integration/live-bridge-scenario) uses a private Unraid lab kernel, a fresh libvirt registry and a pool-backed job journal. Its inner Linux initramfs uses `/lab/grow-kernel` and `/lab/nicmodules/*.ko` containing the matching decompressed dependencies for virtio_net, e1000 and e1000e in load order.

## Reconnect a macvtap destination live

For an eligible running adapter, changing `bond0` to `bond0.23`, another direct interface, or a Linux bridge offers **Apply live** and **Apply live and save**. Changing from a supported bridge to a direct interface follows the same workflow. Bridge-to-bridge changes retain their existing, less disruptive update-device path.

Libvirt cannot change a macvtap lower interface with update-device ([QEMU hotplug adapter, v12.2.0](https://github.com/libvirt/libvirt/blob/v12.2.0/src/qemu/qemu_hotplug.c)). The plugin therefore explicitly removes the active adapter, waits for guest acceptance, then attaches its replacement at the same PCI address with the same MAC, model and link state. The VM remains running but this adapter briefly loses connectivity. The guest may need to renew its IP address. Custom tap profiles, VLAN trunks, network boot dependencies, shared slots, disabled hotplug ports and unsupported devices remain blocked with an explanation.

The operation records intent before detach, attach and save. Review binds the source, target, tap ifindex, host boot ID, VM instance and both device definitions. After detach, the destination must still match, the original PCI slot must be free and the MAC must have no other owner. Only after verified live attachment may the saved interface fragment be updated. An external saved edit is preserved and produces a partial result. No full domain definition is rewritten.

A guest refusal or uncertain timeout blocks further mutation. Task inspection shows the actual live/saved connections and the original MAC and PCI address, without replay. If an interruption leaves the live adapter absent, inspect and acknowledge the task before adding it again; the saved definition is retained until live verification succeeds. Acknowledging a task alone does not reconnect anything.

## Add and remove adapters

| Operation | Supported configuration | Behavior |
|---|---|---|
| Add | Existing Linux bridge (optionally one access VLAN), eligible direct interface or configured host VLAN, VirtIO, canonical unicast MAC, free supported PCI slot | Creates an adapter with an explicit guest PCI address; **Connect adapter** defaults on |
| Remove | Bridge or direct/macvtap in bridge mode, VirtIO, E1000 or E1000e, exclusive PCI slot and no network boot dependency | Uses the exact current interface fragment and waits for absence |
| Live | Running guest and prepared topology | Uses explicit `--live`; guest cooperation still determines hot-unplug acceptance |
| Saved | Persistent inactive definition | Uses explicit `--config`; does not start the VM |
| Live and save | The same bridge/MAC/PCI identity is valid in both definitions | Journals and verifies live and saved stages separately |

The initial x86 topologies are i440fx (`pci-root`, slots 2–31), existing conventional `pci-bridge` downstream buses (slots 1–31), and Q35 with existing `pcie-root-port` controllers. Slot 2 is preferred last for new assignments; existing adapters there remain eligible. Bridge controllers must have an unambiguous rooted parent chain. Occupied slots reserve all functions. Unsupported or unprepared topologies do not trigger automatic controller creation. Hostdev, user-mode and managed virtual-network adapters are viewable in the pane. Select the adapter by MAC address. **Remove network adapter** shows its connected network and only the scopes valid for that device. Saved removal is selected initially when available. The pane warns when removing the last adapter in an affected configuration.

Open **Add network adapter** and select **Destination network**. The form loads host choices immediately, suggests a fresh locally administered MAC and lists free guest PCI addresses for the selected mode. Choose a host VLAN (for example `bond0.23`) to attach a macvtap on that subinterface. On a VLAN-filtering Linux bridge, use **Access VLAN (optional)** for a single untagged guest port. The pane offers live and saved together only when both configurations have the same free slot. A stopped VM or one with free slots only in its saved definition uses the next full start. With no suitable slot, prepare the controller in Unraid before reviewing an attachment. **Connect adapter** is selected initially, so a live attachment has an enabled link immediately. Deselect it to stage a disconnected adapter. The guest still needs a compatible driver and correct IP configuration. Existing API clients that omit `linkState` retain the previous disconnected default. Opening or refreshing the form reads host network inventory; it does not start monitoring or alter host networking. Sysfs control files such as `bonding_masters` are not interfaces.

The daemon checks the MAC against host interfaces and every VM's saved/active definitions. Ambiguous or unreadable ownership blocks admission. A matching adapter in the same VM's opposite scope is allowed only if backend, host network, VLAN, model, PCI address and link match, allowing the saved half to follow a successful live attach. Resource locks cover the VM and MAC. The reviewed destination includes its ifindex, bridge filtering or host VLAN and parent identity. Live verification reads the kernel tap master and access VLAN for bridges, or the macvtap MAC and lower interface index for direct connections. Native Manager and other host tools do not share these locks; an external edit can still race the final command.

**Remove from the running VM only** waits for the guest to release its device and leaves the saved definition intact. **Remove from the saved configuration** keeps a running guest connected until its next full stop/start. Saved removal also works on exclusive PCI slots without a supported hotplug controller. **Remove live and from the saved configuration** requires matching MAC, model, PCI address, backend, network and access VLAN. It verifies live absence before changing saved XML. All three modes remove only the VM interface. The bridge, host VLAN and other guest adapters keep their configuration.

The service checks the reviewed interface fragment immediately before unplug. It binds live requests to the host boot ID and numeric libvirt domain ID. Unplug may be asynchronous. After a guest timeout, inspect the task before retrying. PCI passthrough, specialized direct modes, network boot dependencies, VLAN trunks and shared PCI functions display their blocking reason. The [isolated removal scenario](../tests/integration/remove-network-scenario) checks connectivity from independent peers before removal, during saved-only removal and after a cold start.

## Verification and recovery

Plans expire after two minutes and include per-scope device presence/fingerprints. Editing the form invalidates the review, including a response still in flight. API input contains named fields, never executable XML. Attach XML is generated from validated values. Detach streams the exact freshly read device fragment through stdin. Neither workflow writes a temporary XML file or redefines the full VM.

The live read path brackets XML with the running domain ID. Removal command acceptance is not completion: verification polls read-only state at 250 ms intervals for up to 15 seconds. The verification loop also detects a changed running instance. A refusal, timeout, mismatched device, stopped guest or unknown outcome leaves a recovery-required or partial task and retained resource locks. No automatic retry, forced guest shutdown, full-XML rollback or operation replay occurs. These reads remain active when monitoring is disabled because they verify a requested task.

Use Tasks to inspect and acknowledge uncertainty before requesting a new operation. Acknowledgement releases locks without reversing the change. Live-only removal leaves the saved adapter available on the next full stop/start. Saved-only removal leaves a running guest's active adapter in place until stopped. Read both columns before proceeding.

## Evidence and remaining tests

Local tests cover prepared/unprepared topologies, occupied functions, boot adapters, duplicate MACs, host collisions, bridge identity changes, both-scope attachment, delayed/refused removal, stopped/restarted guests, exact-fragment preservation, and uncertain command outcomes without replay. Browser fixtures cover mode-dependent targets, common slots, real-bridge filtering, MAC generation, immutable/expired/mismatched reviews and delayed responses.

On Unraid 7.3.4, a separately guarded native test added and removed one new link-down VirtIO bridge adapter in the designated stopped i440fx VM's saved configuration. Both durable tasks succeeded, duplicate submission returned the existing task, and the original saved XML matched byte for byte afterward. The existing adapter was not edited. The guest remained stopped. The initial attempt discovered `bonding_masters` during inventory and stopped before submitting any job; the corrected inventory passed the repeat test. Recovery records remain in an isolated SSD-pool test directory. The temporary executable was removed and no plugin boot settings were created.

This earlier native check covered the saved path. The isolated [adapter attachment scenario](../tests/integration/attach-network-scenario) exercises a running Linux guest with independent Ethernet peers and a subsequent full start. Windows guest driver behavior and Q35 hotplug need separate native validation.

References: [libvirt PCI hotplug topology](https://libvirt.org/pci-hotplug.html), [virsh device operations](https://libvirt.org/manpages/virsh.html#attach-device), [domain interface XML](https://libvirt.org/formatdomain.html#network-interfaces).

The packaged daemon matched an independent native inventory of 73 interfaces and seven bridges, as well as the saved test VM PCI slots. All 258 catalog values matched native English, Dutch and fallback resolution. That early milestone did not include browser interaction; the later 2026.11.18c record includes authenticated WebGUI inspection.

The [2026.11.18c scenario](../tests/integration/live-reconnect-scenario) covers connected hot-attach, macvtap VLAN switching with packet isolation, bridge/direct conversion, live-only saved-state preservation, cold-start persistence and prepared PCI/PCIe topology. See its [acceptance record](../tests/evidence/live-reconnect-2026-11-18c.json) for actual results and remaining limits.
