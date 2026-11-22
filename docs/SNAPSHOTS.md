# Disk snapshots

For a coordinated stopped recovery point, select **Stopped recovery point**. The source must already be shut down. This workflow creates an independent full backup containing supported disks, firmware, UEFI variables and software TPM state on the selected backup destination. Open **Backups** to restore it or inspect backup retention. Disk-only checkpoints in the snapshot timeline keep their own schedule, cleanup policy and storage chains.

The VM **Snapshots** tab reads the selected VM's libvirt metadata and the known Unraid 7.3.4 QEMU snapshot catalogue. Select a record on the left to inspect its restore and removal conditions, parent and files. While the tab is visible, it checks again ten seconds after each read finishes. You can also select **Refresh snapshot timeline** at any time. A snapshot link can be bookmarked and opened again with Back, Forward or reload.

If the selected snapshot disappears, the tab keeps its selection and reports that the snapshot is no longer listed. If libvirt confirms that the VM itself is gone, the tab explains why the timeline is unavailable. A failed or incomplete read shows a verification message and the tab retries. When you open a snapshot from a task, browser Back and **Back to task** return to that exact task. If its VM has disappeared, the task opens in the central **Tasks** view. [Simulator navigation tests](../tests/evidence/navigation-2026-11-21o.json)

Each entry shows its source, name, description, parent, creation time, capture type and referenced files. Sparse allocated bytes are filesystem observations for individual files. They are neither unique snapshot size nor space that deleting a snapshot would reclaim. Current-VM use is derived from saved/active domain paths; it does not establish that other VMs or jobs do not reference a file.

## Create a snapshot

On Unraid 7.3.4, open the running VM's **Snapshots** tab, select **Create disk snapshot**, enter a unique name and optional description, and review the operation. Each new point captures all supported writable disks at the same boundary. The supported layout has 1 to 32 exclusive file-backed RAW or QCOW2 disks on direct pool paths. The VM, disk membership, storage identities and chain must match the verified inventory. Each storage pool needs headroom for the virtual capacity of its participating disks plus 16 MiB per disk. With an active retention policy, the review shows its keep limit and the number of older points due for removal.

The job journals its intent on the state pool, switches disks through libvirt's atomic disk-only snapshot operation, verifies active and saved mappings and publishes the checkpoint in the native catalogue and pool ownership record. A valid single point made with beta 2026.11.15d can become the first point in a longer chain. The snapshot captures crash-consistent disk state. Memory, firmware, TPM and application recovery require their own protection. [Libvirt snapshot XML](https://libvirt.org/formatsnapshot.html)

## Restore a selected point

1. Fully shut down the VM. In **Advanced VM → VM → Snapshots**, choose **Load snapshot timeline**. Each recognized point managed by this plugin has its own **Review snapshot restore** action.
2. Check the point name, disk count, staging space and generated `BeforeRestore-…` name. Confirm with **Restore selected snapshot**. Progress and the outcome appear in **Tasks**.
3. After success, start the VM when ready. To recover its previous disk contents, shut it down and select the named pre-restore point through the same workflow.

Restore applies to all writable managed disks together. The VM retains its UUID, interfaces and present hardware configuration. An existing libvirt generation ID changes so aware guests can detect time travel. The VM stays stopped. The checkpoint covers guest disk contents. Guest RAM, UEFI variables and application state lie outside this boundary. The service refuses managed saves, TPM and passthrough configurations, foreign points, unsupported disk dependencies, mixed ownership and unresolved jobs.

For each disk the service stages a private QCOW2 overlay with the selected contents. It safely rebases the new image onto the previous head and compares the entire logical image to the selected boundary. After all disks verify, one persistent definition change switches the VM. Headroom on each disk pool must cover the sum of its participating virtual capacities plus 16 MiB per disk. Large comparisons or divergent data can take time. Closing the browser leaves the job running. [QEMU image compare and safe rebase](https://www.qemu.org/docs/master/tools/qemu-img.html)

Existing points and the previous head stay in the chain. The restore itself performs no pruning. A later successful capture applies the per-VM limit to the resulting chain, including pre-restore points. A chain at its 62-point limit needs a free slot before a restore. Avoid simultaneous native VM Manager edits or starts while the plugin is preparing the restore. [Interrupted restore](RECOVERY.md)

## Schedule and keep points per VM

In **Snapshots → Snapshot schedule and retention**, select how many managed points to keep. The suggested count is three. Enable the schedule and set a local time, weekdays and IANA timezone. Select **Save snapshot policy**. The schedule activity panel shows due times, skipped occurrences and task IDs. Planned snapshots use a UTC timestamp in their names. A VM must already be running. Backup and snapshot schedules have independent settings and occurrence records. Schedule them at different times to avoid storage-job conflicts. [Schedule behavior](SCHEDULES.md)

Both manual and scheduled creations apply the saved limit after the new point is durable and verified. Excess points retire in disk ancestry order, oldest first. Decreasing the count affects the next successful creation. Disabling only the timer retains the policy for manual captures. **Remove snapshot policy** stops automatic creation and cleanup and preserves the existing chain. Without a saved policy, removal is manual. A policy accepts 1–62 retained points. Actual admission also depends on disk count, free space, catalogue size and the service's inspection limits.

## Retire the oldest point

**Review snapshot removal** is available on the oldest managed native entry. For a chain with multiple points, the service merges the oldest overlay into the original base using a non-active block commit. The guest keeps writing to its current head. The younger points keep their names and boundary data. Removing the final point manually uses an active commit followed by a verified pivot back to the base.

The service checks references from domains, libvirt metadata and native catalogues across the host, then journals and verifies each disk transition. After all disks agree, it publishes the surviving native parent relationships and point ownership. Before unlinking an obsolete overlay it checks its exact file identity, pool, remaining chain and references again. External catalogue edits, shared storage, an unknown chain or an unresolved operation stop the job. The native VM Manager has independent locks, so avoid concurrent disk or snapshot edits. [Libvirt block commit](https://libvirt.org/manpages/virsh.html#blockcommit) · [QEMU live block operations](https://www.qemu.org/docs/master/interop/live-block-operations.html)

If cleanup is interrupted, open **Tasks → Inspect**. A pending intent blocks further chain changes, including scheduled creation. Preserve all remaining files for reconciliation. [Snapshot recovery](RECOVERY.md)

## Identity and unsupported data

Libvirt records are queried by VM UUID. The native catalogue directory is associated by the VM's current name. It is marked as name-based because a renamed VM or reused name cannot establish historic UUID ownership. The two sources remain separate, even when snapshot names match. No automatic merge or catalogue repair occurs.

Known native QEMU entries require the version-tested disk/backing shape. Unknown records remain visible with a warning. Unreadable catalogues, missing files and invalid creation times produce an incomplete inventory. Unsafe names, symlinked catalogue paths, oversized data and observed inventory changes are refused. The API repeats domain, catalogue and libvirt snapshot reads to detect drift.

Capture type distinguishes disk-only metadata from recorded memory state. It does not establish filesystem/application quiescing, compatible firmware/TPM state, or a boot-tested recovery point. Snapshots depend on their underlying storage and are not independent backups.

## Contract and limits

`GET /v1?resource=snapshots&vmId=<UUID>` returns VM identity/revision, observation time, completeness, warnings and entries. Both the PHP gateway and daemon validate the UUID. Source messages remain English; the UI uses the packaged native translation catalogue. Metadata names/descriptions are rendered as text, never HTML.

Per-source catalogue entries are capped at 256. Native JSON is capped at 1 MiB, accumulated libvirt XML at 8 MiB, file observations at 4,096 and the response at 2 MiB. The operation uses a 25-second context. These limits fail visibly rather than silently truncating a mutation decision.

Native validation on 7.3.4 matched the designated stopped VM's one native entry and two referenced file sizes/allocated sizes against independent reads. The catalogue, saved VM XML, operation journal and boot settings remained unchanged. There were no libvirt snapshot entries on that VM, so those are covered by local fixtures only. Subsequent private tests on 7.3.4 covered RAW/QCOW2 multi-disk rotation and a live Linux guest. Additional Unraid releases and guest layouts still need validation.

The underlying model follows the [libvirt snapshot format](https://libvirt.org/formatsnapshot.html). The read-only adapter does not implement all formats accepted by libvirt.
