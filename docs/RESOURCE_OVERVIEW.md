# Storage and network

Open **Advanced VM → Storage and network** and choose a pool, bridge or VLAN on the left. The count is the number of distinct VMs with a matching device. On the right, select a disk, optical drive or adapter to open its settings in that VM. **Back to storage and network** returns to the selected resource.

| Device status | Meaning |
| --- | --- |
| Active and saved | The current VM and its saved definition both reference the device on this resource. |
| Active only | The active VM references the device here. Its saved definition has a different attachment or omits it. |
| Saved only | The saved definition references the device here. This is expected for a stopped VM and can also indicate a pending change on an active VM. |

## Pools

The overview lists mounted local Btrfs, XFS and ZFS pools, including read-only pools. Each pool shows its filesystem, available space and total capacity. Rows identify disk images, inserted optical media and backing files named in libvirt's disk chain. An overlay and its backing file can appear on different pools. The inventory reads the current and saved definitions. A detached snapshot or a backing file omitted from those definitions is outside its scope.

For an Unraid user share, the plugin resolves an exclusive share link or reads the file's SHFS `system.LOCATION` attribute. **Other or unresolved storage** includes missing files, ambiguous locations, physical devices and sources outside recognized pools. A share's preferred pool alone cannot establish where a particular disk image resides.

## Bridges and VLANs

Each VLAN shows its number and its bridge or parent interface. **VLAN 23 · br-one** and **VLAN 23 · br-two** are separate selections. A single adapter may appear under both its bridge and one or more VLANs. The adapter's MAC address identifies it in the VM network settings.

The overview reads Linux bridge membership, filtered port VLANs and supported libvirt network definitions. It also recognizes a bridge with a single VLAN uplink. A warning appears if the host cannot supply filtered port VLANs and the overview falls back to the VM configuration. Unresolved adapter sources appear under **Other or unresolved networks**.

The page reads the local host when opened and when you choose **Refresh inventory**. The timestamp identifies the observation. Reading this page creates no task or persistent inventory history.
