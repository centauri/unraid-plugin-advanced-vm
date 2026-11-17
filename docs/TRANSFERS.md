# Import and export

## Storage

Open **Advanced VM → Settings → Storage**. Select an existing **Transfer directory** for incoming files and outgoing sets. In **Templates & Provisioning**, select a separate **Provisioned VM directory** for new instances. Both must be root-owned directories with mode 0700, on direct local pool mounts. The operation journal uses its own configured pool. VM changes must be enabled to submit a task. Browsing the transfer directory requires no mutation permission.

## Export a VM

Shut down the source through its normal guest workflow, then open **Import / Export**. Select the source VM on the left and review the destination and required space. Submit the reviewed export and follow it in **Tasks**. Export accepts the stopped-backup disk and firmware configurations supported by this release. Detach installation media and the cloud-init seed after successful first boot before exporting. An ambiguous or unsupported dependency stops the review.

Each exported directory is named `set-<32 lowercase hex digits>`. Copy the entire directory to the destination host's transfer directory, retaining its name and private ownership and permissions. Exports are independent of backup retention. Use sparse-aware file transport to avoid expanding holes in RAW disks. Keep access private because the original saved XML, guest disks and any supported TPM secret state travel together.

### Portable format, version 1

| File | Contents |
|---|---|
| `intent.json` | Set ID, VM UUID and name, time, stopped-full mode, consistency and artifact inventory. |
| `config.xml` | Original saved libvirt domain definition. |
| `disk-NN.raw` | Independent virtual disk contents. The manifest maps each file to its disk target. |
| `firmware.bin`, `nvram.bin`, `tpm.bin` | Required for the corresponding supported UEFI and software TPM configuration. |
| `manifest.json` | Versioned set information, exact sizes and per-file SHA-256 digests. |
| `complete.json` | Completion marker binding the set ID to the manifest SHA-256. |

Only completed sets appear as import candidates. Checksums detect changes to the copied set. Obtain sets and guest images from a trusted publisher.

## Import a VM

1. Place the complete set, standalone image, or unpacked OVF descriptor and its disk files in the transfer directory. A loose input must be a regular file with one hard link and no group or world write permission.
2. Open **Import / Export**. Select the input file on the left and enter a new VM name in its detail pane. For a loose image, select CPUs and RAM. An appliance or exported set supplies these from its description.
3. Review the new UUID, hardware, destination, required space and any omitted OVF features. Leave **Destination bridge** empty to omit guest NICs. For a supported BIOS guest, entering a local bridge creates fresh MAC addresses with link state down.
4. Submit **Import VM**. After the task succeeds, use the native VM Manager to review the definition and start the guest. Verify guest boot, storage and services before connecting its network.

| Input | Supported mapping |
|---|---|
| AVM version 1 stopped set | Original machine version, memory, vCPUs, disk targets and buses, supported firmware, NVRAM and software TPM state. |
| RAW, QCOW2, VHDX | Independent offline disk. QCOW2 external data, backing chains, internal snapshots and encryption are refused. The imported VM uses x86-64 Q35, BIOS and VirtIO storage. |
| VMDK | Standalone monolithic sparse and stream-optimized forms with one internal extent. Split disks and external extent files are refused. |
| OVF | One virtual system with declared CPU, memory, disks and logical networks. Disk references must name plain sibling files. Controllers map to VirtIO. Unsupported required hardware blocks review. Optional hardware omissions appear in the review. A sibling SHA-256/SHA-512 manifest must cover all disks and the descriptor. |
| OVA, signed OVF, encrypted or dependent disks | Unsupported in this release. The service does not unpack archives or fetch external resources. |

The importer converts external disks with the host's QEMU image tool in a private filesystem and network namespace. It compares each new RAW disk's logical contents with its source. It reads and verifies copied AVM artifacts against the manifest. The imported domain uses an independently generated definition and a new UUID. The original XML from an AVM set is archived in the instance directory. Host device assignments, CPU pinning, external commands and plugin-specific metadata are excluded from the generated definition. A copied guest keeps its OS identity and any supported TPM identity. UEFI imports are isolated. [QEMU image utility](https://www.qemu.org/docs/master/tools/qemu-img.html) · [DMTF OVF specifications](https://www.dmtf.org/standards/ovf)

## Interrupted transfers

Open the affected task in **Tasks**. A partial export retains its files and remains ineligible for import. An interrupted import retains its private `import-<review ID>` directory. Inspection compares the saved definition digest and the actual registered domain. Acknowledgement releases the task after review. File cleanup is a separate operator decision. Reusing the same submission key returns the original task.

