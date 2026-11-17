# Live CPU, memory and disk changes

## Prepare a VM

Open **Advanced VM → Overview**, select the VM and open **Hardware → CPU and memory hotplug**. Compare assigned and maximum vCPUs, installed RAM, the memory ceiling and used DIMM slots in the active and saved columns. A VM with four assigned vCPUs and a maximum of four needs a higher maximum at its next full start. A missing memory ceiling appears as a dash.

1. Gracefully shut down the VM when its downtime policy allows. Enable **Settings → General → Enable experimental VM changes** and apply the change.
2. On the stopped VM, enter the maximum vCPUs and memory ceiling under **Reserve hotplug capacity**. A memory value of zero preserves its current reservation. Keep the current CPU maximum to prepare only memory. For an explicit topology, select a maximum that fits complete sockets. On a four-core-per-socket VM, eight vCPUs reserve two sockets while the existing four stay assigned.
3. Review and save the definition. Memory preparation reserves at least four slots and creates one guest NUMA node if needed. A full start activates the reservation. Custom NUMA policies, huge pages, locked memory and complex CPU or memory layouts may require preparation in the native VM Manager.
4. Start the VM. Install and run the QEMU guest agent in the guest and configure its virtio channel. Opening the Processor, Memory or Preparation section reads guest-reported capacity. CPU reporting and memory-block reporting are probed independently.

## Add live resources

Select the desired **total** for CPU, or the **additional** MiB for RAM. Select **Apply live** for the current run or **Apply live and save** to persist the change. Review and confirm. The service checks headroom, VM identity and the configuration again when the task runs. Memory additions must align to both 128 MiB and the guest block size. The host must have the requested amount available plus a 256 MiB reserve.

The first backend supports ACPI x86-64 PC guests with prepared vCPU capacity and conventional DIMMs. Linux guests must bring the new memory blocks online. On Windows, the QEMU guest agent can run one fixed PowerShell/CIM query for the memory visible to the OS. Preview records the baseline. Verification requires the OS-visible increase to match the complete requested DIMM size. Guest commands and arguments are fixed by the plugin. For CPUs, the agent must report the requested number online. Tasks independently verify libvirt's configuration and guest adoption. Inspect an uncertain task before further changes. A guest that reports a new device offline might still have it attached. The plugin leaves guest onlining policy under the guest administrator's control. Balloon targets remain a separate operation. [Libvirt memory devices](https://libvirt.org/kbase/memorydevices.html) · [QEMU CPU hotplug](https://www.qemu.org/docs/master/system/cpu-hotplug.html)

## Relocate a running virtual disk

Under **VM → Storage → Live disk relocation**, choose a disk and enter an existing root-owned directory with mode `0700` on a mounted local pool. Select a directory separate from plugin state, backup, restore, transfer and template storage. A different pool can be chosen on each move. Review shows the source, destination and capacity. Allow room for the full virtual disk and 16 MiB of overhead.

Eligible sources are exclusive, writable file-backed RAW or standalone supported QCOW2 disks with matching active and saved mappings. Snapshot chains, native snapshots, checkpoints, image-backed dependencies, encryption and conflicting jobs prevent relocation. The service creates a new RAW file and starts a libvirt mirror. Once synchronized, it switches the live device, verifies its capacity and checks which file the VM will open after a full restart. It retains the source. Subsequent guest writes go to the destination.

If a task is interrupted, open the affected task in **Tasks**. The panel shows the active disk, saved disk, mirror and file identity checks. While the verified mirror still follows the original, **Cancel mirror and keep original disk** stops only that mirror. If the live disk has already switched and the reviewed saved definition still points to the original, **Save verified relocated disk for next start** completes that update. Both actions require a fresh inspection. For an unknown identity, changed definition or unavailable pool, restore access and inspect the mapping before attempting any restart. Source and staging files stay available for inspection. [Libvirt blockcopy and blockjob](https://libvirt.org/manpages/virsh.html) · [QEMU live block operations](https://www.qemu.org/docs/master/interop/live-block-operations.html)

## Validation

The isolated Linux guest on Unraid 7.3.4 started with one vCPU and 512 MiB. The guest agent confirmed two online vCPUs and 768 MiB after a persistent hot-add. Following a full restart, live-only additions produced three vCPUs and 896 MiB while its saved definition kept two vCPUs and 768 MiB. Guest writes on a RAW disk continued at its new path. A second QCOW2 disk was flattened and switched to RAW. Tests interrupted both sides of the switch, repaired divergent live and saved paths, and verified both disks after restart. Other Unraid releases, CPU/memory removal and virtio-mem have separate acceptance requirements.

### Physical pools and Windows

On Unraid 7.3.4 the Linux writer continued through SSD-to-data and data-to-SSD pivots on two independently mounted ZFS pools. The return move used the first move’s published destination as its source. Both prior files stopped receiving writes at their respective pivots. A cold start used the final SSD path.

An isolated Windows 10 IoT Enterprise LTSC 2021 build 19044 guest with QGA 110.0.2 and an i440FX 9.2 machine accepted a live 512 MiB DIMM. Guest-visible memory rose from 4,189,020 to 4,713,308 KiB. Windows CPU adoption failed in two live-only tests. With one socket it retained two online processors after libvirt assigned a third. When adding an entire second socket after a fresh boot, it retained one after libvirt assigned two. Both jobs reported recovery required. The observed guest and hypervisor values appear when you select the affected task in **Tasks**. For this configuration, schedule a stopped CPU change. Other Windows editions and machine types need separate validation. [QEMU guest-agent commands](https://www.qemu.org/docs/master/interop/qemu-ga-ref.html) · [Windows guest-visible memory](https://learn.microsoft.com/en-us/windows/win32/cimwin32prov/win32-operatingsystem#totalvisiblememorysize)
