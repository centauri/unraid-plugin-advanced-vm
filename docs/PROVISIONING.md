# Templates and startup dependencies

## Install from an ISO

In **Overview → Create VM from installation media**, select the guest type, name, installer ISO on a mounted pool, firmware, boot priority, CPUs, startup memory, system disk and optional network bridge. Linux uses a UTC clock and VirtIO networking. Windows profiles use local time and an emulated Intel adapter. Windows 11 initially selects UEFI with a new software TPM, 4 GiB of memory and a 64 GiB disk. The review names the new VM and disk. The defined VM starts with native autostart disabled. Start it from its power menu to run the installer.

## Clone a stopped VM

Open the source VM's **Overview → Clone VM**. The source must be fully stopped and compatible with the BIOS template profile. Choose a unique name and review. Each supported disk is flattened into an independent RAW file in the provisioned VM directory and compared with the source. The clone receives a fresh UUID and fresh MACs and starts disconnected with autostart disabled. Prepare unique guest credentials, machine identity and networking before connecting a clone. For a TPM-bound or UEFI identity recovery, use the complete backup and restore workflow. Interrupted clones retain their staging files for inspection.

## Create an independent template

1. In **Settings → Templates & Provisioning**, select existing root-owned 0700 directories for **Template directory** and **Provisioned VM directory** on direct mounted pool paths. Keep them separate from state, backups, restores and each other. The pools can differ.
2. Prepare a reusable BIOS guest in the guest OS. Follow its image preparation procedure for machine identity, credentials, host keys and cloud-init state. Take a stopped full backup of that image.
3. Open **Templates** and select the source backup in the left menu. Under **Create a template** on the right, name the template and confirm that the guest was prepared for reuse. Review the destination and space requirement. Select **Create template**.
4. Select a published template on the left. In **Deploy a VM from a template**, enter the new VM name and review it. **Define new VM** creates full, writable disk copies, a fresh UUID and new locally administered MAC addresses. The VM stays off with native autostart disabled. Its VirtIO bridge links start disconnected.

Published templates hold independent SHA-256-verified disk images and a VM definition in the template directory. Subsequent deployments can proceed after the original backup expires. Each deployed VM owns its disks in its instance directory. Firmware variables, TPM credentials, secret-backed disks, custom host devices and unsupported network topologies prevent ordinary template creation. Copying a disk does not generalize the installed OS.

### Optional Linux first boot

For a guest prepared with cloud-init and the NoCloud datasource, select **Add a NoCloud seed for first boot** during deployment. Supply a hostname, a Linux user and an OpenSSH Ed25519 public key. Leaving both IPv4 fields empty selects DHCP on each adapter. A single-adapter guest also supports an IPv4 prefix and an on-subnet default gateway. Review the bridge and enable the intended link before using guest networking.

The daemon creates a private 4 MiB FAT volume labelled `CIDATA` using the host's `mkfs.fat`, `mcopy` and `mtype`. It reads back the metadata, generated cloud-config and network configuration before attaching the volume read-only over VirtIO. The instance ID matches the new VM UUID. The named account uses public-key authentication with a locked password. User-supplied scripts, private keys and arbitrary YAML are outside this interface. After successful guest initialization, detach the seed through VM Manager before taking a stopped full backup. [NoCloud datasource](https://docs.cloud-init.io/en/latest/reference/datasources/nocloud.html)

## Start VMs in dependency order

1. Disable native VM Manager autostart for each VM the plugin will manage. Select a state pool and enable VM changes.
2. Under **VM → Automation → Startup dependencies**, enable management for a prerequisite VM. Choose its readiness check and timeout and save the policy. Each saved prerequisite becomes a separate menu entry on its dependent VM. Select one to inspect the prerequisite’s settings or open its own policy. The inventory reports native autostart ownership. Readiness probes run during an actual startup task.
3. Enroll its dependents and select the VMs each should start after. To verify the order, open the dependent VM, select **Review dependency startup**, then **Start reviewed VMs**.
4. To opt into array startup, select **Start this VM when the array starts** on each desired target and save. Its prerequisite VMs are included automatically. Removing a referenced policy requires removing its incoming dependencies first. To return ownership to VM Manager, remove the plugin policies before enabling native autostart.

A policy can wait for a running domain, a guest-agent ping, a TCP connection or an HTTP 2xx response. TCP requires a literal guest IP and port. HTTP and HTTPS require a literal guest IP and disallow credentials, query strings and redirects. HTTPS verifies the certificate for that address. Each readiness timeout is between 1 and 300 seconds. The graph supports 64 VMs. A lost prerequisite blocks its dependent and the task records the dependency chain. VMs that already started remain running. Independent branches can continue after a readiness timeout.

The native `started` event runs after libvirt startup. A root-only lifecycle route, a RAM marker scoped to the array cycle and a stable task key in the pool journal handle repeated delivery. Service restarts do not trigger a startup run. Review uncertain starts under **Tasks** before submitting a fresh operation. Host-wide array cycling remains a maintenance-window acceptance test.

## Interrupted provisioning

Inspect the task and the reviewed instance or library directory. Incomplete templates are excluded from deployment. The daemon retains partial files and never repeats a definition or removes a VM on restart. After a definition interruption, inspection compares the actual stopped VM, disk paths, network identities and autostart against the published source. Keep that source available during reconciliation. Acknowledging an observed outcome in Tasks releases the job locks. It does not remove retained directories.

Debian 12.15 with cloud-init 22.4.2 consumed the generated seed on first boot under Unraid 7.3.4. The native test logged in as the requested user with the supplied Ed25519 key, checked the hostname, instance UUID, datasource, MAC, static IPv4 and default route, then shut down the guest. [Native acceptance record](../tests/evidence/native-cloud-transfers-2026-11-15h.json)
