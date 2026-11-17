# External backup copies

Beta 2026.11.17l adds an explicit copy of a completed backup to another Unraid host running this plugin version or a compatible copy protocol. Both central Backups and a VM's Backups tab use the same panel, set identity and task history. The original VM need not exist. Neither host starts, stops, defines or edits a VM for copying.

## Pairing and destinations

1. On the receiving host, select mounted local pool directories for backups and operation state. In Settings → Hosts & Connections enable **Allow incoming backup copies** and Apply. This is disabled by default.
2. On the sending host, configure the receiving host's address, port and pinned Ed25519 host public key. Obtain the host key through its trusted console or its own plugin settings.
3. Select **Prepare backup copy key** on the sending host. Install the complete displayed `restrict,command="... --receive-copy <source-host-id>"` line in the receiving root account's `authorized_keys`, following Unraid's persistent SSH configuration. The plugin does not install remote keys or change sshd configuration automatically.
4. This identity is separate from inventory and VM relocation keys. It permits only the versioned copy protocol. It cannot run arbitrary commands, supply host file paths, delete backups or mutate a VM. The host's selected backup repository is the only destination.
5. Choose a completed set, select **Backup destination host**, review its actual destination and confirm **Copy backup**. The usual experimental mutation gate and mounted operation journal apply to the source task.

This document describes the plugin-to-plugin SSH backend. Beta 2026.11.17m also adds mounted NAS and S3 destinations, described in [NAS and S3 backup copies](NAS_S3_BACKUP_COPIES.md). Generic SFTP servers remain unsupported. Connection encryption does not imply encryption at rest: a full set can contain firmware variables and reusable TPM state. Preserve the repository's private permissions.

## Durable transfer and verification

The review binds the source manifest, source repository, SSH host key, destination host identity and actual mounted destination repository identity. Copies use the original set UUID/ID and preserve configuration, disk mapping, consistency and optional recovery artifacts byte-for-byte. A pre-existing ordinary backup or another source's copy with the same set ID blocks the operation; it is never replaced.

The source journals meaningful stages on its selected state pool. The receiver records a durable intent and copy owner inside an incomplete set before accepting artifacts. It serializes incoming requests using a repository lock and pins paths through the mounted pool. Individual payloads are streamed to private partial files, fsynced and checked against the manifest before rename. Publication independently re-reads every artifact and writes the completion marker last. The receiver performs no QEMU image or guest operations.

Both views show recorded source tasks and verification at completion. This is a historical observation, not continuous monitoring of remote retention, later corruption or deletion. On the receiver, the completed copy appears in the ordinary backup inventory, with its source host identity. Existing verification and eligible restore workflows can use its unchanged manifest.

Receiving copies does not inherit the source's automatic retention policy. Incoming copies are excluded from automatic local pruning, including if policy identifiers happen to match. Deleting or retiring a local source after a successful transfer does not delete the destination copy. Remote copy schedules and remote retention controls are not implemented in this version.

The receiver uses bounded memory and pool storage. Copying creates no recurring boot-USB writes. Explicit settings changes and package installation retain their normal write policy. Native tools and other plugins do not participate in copy resource locks; observed pool changes and invalid files are refused, but administrators must not manually edit the same backup set during transfer.

## Interrupted transfers

A timeout or lost connection is uncertain, even when all remote bytes arrived. Open the task in Tasks or VM Activity. Inspection probes metadata without publishing or replaying the copy. If the destination is reachable and its identity still matches, acknowledge the inspected outcome, then review a new copy of the same source set to the same host.

The new copy preserves fully received files, replaces only its own validated partial file and transfers remaining files. It independently verifies the entire destination before success, including when only the original completion reply was lost. Resume is at artifact boundaries, not arbitrary byte offsets. An incomplete metadata publication, foreign owner, corrupt completed artifact, changed destination or unsafe path stays blocked for manual inspection; existing data is not overwritten to force success.

Keep the original set and manifest until recovery is resolved. Unresolved task locks prevent conflicting plugin cleanup. A daemon restart marks unfinished work recovery-required; it does not silently repeat transfers. Disabling incoming copies also blocks subsequent probes until receiving is re-enabled.

## Validation

- Unit tests: durable task submission and duplicate idempotency, orphan backups, interrupted artifact resume, lost completion replies, metadata collisions, source corruption, symlink/hardlink rejection, wrong host/pool, full or lost pool, reserved names, duplicate JSON keys, source authorization and independent incoming retention.
- Browser test: the same completed set, destination selector, review and recorded copy result are reachable centrally and from the VM tab, including returning to central management.
- Isolated Linux test endpoint on the owner's designated SSD pool: real pinned SSH transport, a synthetic 8 MiB disk and firmware/TPM bytes, coordinator interruption and resume, independent hashes and an unchanged source. No libvirt operation is issued. This proves transfer integrity, not boot recovery of a copied TPM-bound guest.
- PLSNL 01 MPOS remained stopped. Its saved definition, disk-layer file identities, native snapshot catalogue and plugin settings matched the baseline after the simulator run.

A second physical host and WAN interruption testing remain release-coverage work.
