# Incremental chain retention and recovery

Beta **2026.11.17p** adds complete-chain cleanup and was installed on the owner's server. Its shared retention policy and central/VM round-trip navigation passed authenticated WebGUI checks. Correction **2026.11.17q** is now installed with the same cleanup implementation and an unrelated ISO dataset fix. Cleanup has not been enabled or run against production VMs. This host has no incremental points to prune, so actual deletion and interrupted-cleanup resume are verified only on the isolated test host.

## Shared controls

Open an incremental point in central **Backups**, or in **VM → Backups**. The same **Incremental chain cleanup** card reviews the number of complete chains to retain, the roots to remove, the retained roots and the number of affected recovery points. Editing a selection invalidates its review. Submission is a separate explicit action.

The shared **VM backup policy → Incremental chain policy** controls automatic rotation and cleanup. It is disabled by default. When enabled, the suggested values are **two complete chains** and **a new full base every seven recovery points**. A scheduled incremental capture rotates at the configured chain length. Cleanup runs only after a new full base has passed capture and reconstruction verification. Manual full bases also apply the enabled cleanup policy. Ordinary independent full-backup retention remains a separate policy.

Saving a policy deletes nothing and is the only settings/boot-device write. Job and retirement records live on the selected pool. Limits are 1–16 retained chains, 2–32 points between scheduled full bases, and a combined checkpoint budget of at most 48. Manual branches and incomplete captures can consume the remaining checkpoint headroom; the hard limit of 64 still blocks new capture when necessary.

## Eligibility and preservation

A chain is its independent full base and **every transitive descendant**, including branches. Chains are ordered by their latest completed point. A candidate outside the keep count must also be older in its entirety than a retained independent full base. A recent continuation of an older branch therefore protects the entire branch's chain. No interior point or required ancestor is pruned.

Cleanup requires a running, persistent VM with the same supported exclusive QCOW2 source mapping and a complete empty snapshot inventory. The plugin does not start it. Native snapshots, shared/backing disks, unrecognized checkpoints, changed source identities, missing/corrupt points, unexpected files, restore holds, unavailable pools and conflicting or unresolved jobs block deletion. Checks are conservative across the selected repository; incomplete records require inspection first.

Before touching tracking or data, the service verifies the kept chains' configuration/artifact checksums and pins their file identities. It verifies the candidates and stores exact file proofs. Kept files, mount identity, chain membership and task ownership are checked throughout deletion. A failed replacement cannot authorize removal of the last good chain.

The libvirt adapter deletes only named checkpoints proven to belong to the selected old points. It does not use `--children`, `--children-only` or `--metadata`. After each command, the inventory must equal the previous inventory minus exactly that checkpoint. Retained checkpoint mappings and the newest usable continuation point are rechecked before files are touched. [Official checkpoint deletion semantics](https://libvirt.org/manpages/virsh.html#checkpoint-delete)

This does modify the owned backup bitmap metadata in source QCOW2 files. It does not resize/change guest disk contents, define the VM, change power state or edit native snapshots. Native VM Manager and other root processes do not participate in plugin locks; observed drift fails closed, but concurrent root edits cannot be made transactional across managers.

## Interruption and explicit resume

Meaningful journal stages precede every checkpoint command, quarantine move and unlink. A timeout is uncertain; commands are never automatically replayed.

1. If checkpoint retirement is interrupted before quarantine, all old backup payloads remain. Inspect the task. After the domain is known idle, resolve its uncertainty and obtain a fresh complete-chain cleanup review. Already absent old checkpoints are observed rather than replayed.
2. Before moving files, persist a private `.avm-chain-retire-<id>/retirement.json` with the complete removal set, kept records and exact file sizes/hashes. Move each candidate directory into that quarantine and recheck host references before unlinking. Delete only individually verified regular files, never recursively; identifying metadata is removed after payloads.
3. A quarantined cleanup appears in central and per-VM Backups as an incomplete entry. Inspect and resolve its task first, then **Review interrupted cleanup → Resume chain cleanup**. Resume verifies kept artifacts again, checks that retired checkpoints are absent, rejects new dependencies, and removes only remaining files that match the durable proofs. It does not issue checkpoint deletion commands.
4. A corrupt/missing retirement record, unknown content, changed mount or changed source remains blocked for manual recovery inspection. Do not remove the quarantine to suppress an error. In particular, a failure while initially writing the record must be inspected before proceeding; its old payloads have not yet moved.

Capture and other cleanup stay paused while a pending quarantine exists, including after task acknowledgement. Successful cleanup atomically renames the now payload-free directory to `.avm-chain-retired-<id>` and retains its small audit record on the pool. Completed audit records are not incrementals or cleanup candidates. They count toward the bounded repository entry limit and are not automatically purged by this release.

## Validation and remaining limits

Unit tests cover chain/branch selection, protecting the last base, incomplete/unknown/quarantined entries, corrupted survivors, holds, host references, pool loss, changed files and resume after a partially removed payload. Configuration tests cover disabled defaults, pool requirements and bounded policies. Browser tests cover central/per-VM navigation, explicit review/submit, review invalidation, shared opt-in policy editing and resume.

The disposable Unraid 7.3.4 kernel test uses two QCOW2 disks and private embedded libvirt. It deletes an old base and child, continues from the retained point, verifies reconstructed images, interrupts both checkpoint removal and quarantined deletion, explicitly resumes, then runs automatic base rotation and retention. Guest block changes made before pruning must still appear in the following incremental capture. See [test evidence](../tests/evidence/incremental-retention-2026-11-17.json).

This is fault injection in an isolated test host, not a production-host power-cut qualification. Incremental Windows boot recovery, UEFI/TPM synchronization, snapshot coexistence, synthetic-full consolidation and 7.2/7.4 checkpoint behavior remain outside this release's verified scope. Incomplete **capture** cleanup is distinct from resuming an interrupted **retirement** and remains manual recovery work.
