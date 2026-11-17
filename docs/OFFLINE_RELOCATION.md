# Offline VM relocation

On the source, open **Advanced VM → Import / Export → Move a stopped VM to another host**. Both hosts need this version of the plugin. The destination retains the original VM name, UUID, disk targets and MAC addresses. The first destination boot is manual.

## Pair the destination

1. On the source select a mounted state pool and a separate transfer directory. On the destination select a provisioned VM directory on a mounted local pool. The source export and the received disks each need capacity for a full copy.
2. Under **Settings → Hosts & Connections** configure the destination address and pin its Ed25519 host key from its trusted console. Choose **Prepare offline relocation key** on the source. Install that complete restricted public-key line in the destination root account's authorized keys. Keep the `restrict` and forced-command options. Revoke this permission by removing that line.
3. Enable experimental VM changes on both hosts. The inventory key and relocation key are independent. Generating the relocation key writes its private seed once on the source state pool. A received transfer writes to the destination instance pool. The protocol has no external monitoring or flash-based transfer log.
4. Shut down the VM before the review. Remove any plugin startup policy involving its UUID on either host. Existing native source autostart can stay enabled for the copy.

## Review and handover

Select the source VM and destination. Leave the bridge override empty to preserve each adapter's bridge, or choose one destination bridge for all adapters. Review checks the pinned peer, distinct host identity, source revision, destination UUID/name and MAC conflicts, machine and CPU capabilities, XML schema, storage identity and available space. Use **Move VM** to submit the reviewed job.

| Durable task stage | Source | Destination |
|---|---|---|
| Export and transfer | Registered and stopped. The original autostart policy still applies. | Stores files in an exclusive directory and reads them back against SHA-256 checksums. |
| Disable source autostart | Still registered. The job verifies the saved UUID and name, checks that the native autostart link is absent and flushes the registration and autostart directories on the source before proceeding. | Verified files only. |
| Unregister source | The job rechecks the stopped source and removes its libvirt definition. It retains the original disks, supported firmware state and portable export. | Verified files only. |
| Activate destination | The job checks the full libvirt inventory and the persistent configuration directory for source absence. | Writes activation intent, defines the VM, verifies the stopped state and disk mapping, flushes the native registration, checks autostart and records completion. |

After success, boot and validate the destination VM. Enable destination autostart yourself when ready. Keep the source export and original files until you have validated guest data and recovery. The destination's received disk files become its working disks.

## Supported hardware

The initial profile covers x86-64 KVM guests with independent file-backed RAW or QCOW2 disks. Disk data is flattened into standalone RAW images. Supported bridged NICs retain their MAC, link state and device model. Supported UEFI guests carry their firmware and NVRAM. Supported software TPM 2.0 guests retain their permanent state and original identity. The receiver rewrites paths into its private directory and preserves admitted hardware, topology and opaque domain metadata.

Review rejects unsupported host devices, scripts, manually assigned host paths, unknown hardware fields, secret dependencies, managed saves and existing libvirt or Unraid snapshots. A refusal identifies the dependency where possible. CPU/firmware licensing and application behavior still require validation inside the destination guest.

## Interrupted jobs

Open the affected task in **Tasks** once both hosts and the selected pools are reachable. Restarting the source task service reopens the journal and marks unfinished work for recovery. It never schedules a VM start or activation retry.

- **Source present, destination absent, partial or staged.** Acknowledge after checking the source and its reported autostart state. If the job already disabled source autostart, restore it explicitly when you choose the source. A new reviewed move uses a fresh transfer ID.
- **Source absent, destination staged.** Use **Finish verified handover**. The job verifies source absence and checksums again before it registers the destination.
- **Activation unconfirmed.** The receiver recorded intent before libvirt confirmed a definition. A new inspection and explicit finish can complete the handover. If the domain already exists with the reviewed identity and disk mapping, the receiver verifies it and records the receipt.
- **Previously completed registration removed or changed.** An old request cannot recreate the completed VM. Inspect subsequent host operations and locate the current owner before restoring anything. A peer outage, unknown key, storage mismatch or conflicting registration keeps recovery pending.

Avoid concurrent changes through native VM Manager or another administrator while a move is pending. Manually restoring a source definition or rolling back a host's whole configuration volume can reintroduce a second owner. Resolve ownership on both hosts before such recovery. Libvirt documents the distinct effects of undefining active and inactive domains and the storage retention flags. [virsh reference](https://libvirt.org/manpages/virsh.html#undefine)

## Native acceptance

The tests use two independent embedded libvirt registries on a single Unraid 7.3.4 machine, a private network namespace, pinned loopback SSH and disposable pool directories. The BIOS guest proves its destination boot by writing a marker to the moved disk. The UEFI guest reads its existing firmware variable and unseals its original TPM-bound secret. The interruption matrix covers a truncated body, both sides of disabling autostart, source removal, destination intent, a lost libvirt reply and a lost SSH completion reply. The tests reopen SQLite and start a fresh task engine to recover. A separate cold-boot test cuts power to disposable simulated hosts with independent kernels and persistent registries. It checks the recovered journal checkpoint, both hosts’ autostart and guest state, explicit recovery and a BIOS disk marker. Use 2026.11.15m or later for the corrected source-autostart and journal durability behavior. Physical two-host and storage-controller power-loss validation remain open. [Cold-boot procedure and results](HOST_TESTS.md#simulated-host-power-loss)
