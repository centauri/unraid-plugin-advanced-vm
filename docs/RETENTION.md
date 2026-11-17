# Automatic backup retention

Open **Advanced VM → select a VM → Backups**. Enable **Automatically remove older backups**, choose how many successful sets to keep, and select **Save retention policy**. The suggested limit is seven. Each VM can use a different value from 1 to 100. Saving, lowering or disabling the limit preserves the files currently in the repository.

Both manual and scheduled backups use this policy. After the new set passes checksum readback and its completion record is durable, the job considers earlier completed sets enrolled for the same host, VM, state directory and backup directory. The newest N eligible sets within each capture mode survive. The service removes at most 16 older sets in one job, oldest first. The next verified backup can retire another batch. There is no idle cleanup timer or recurring boot-device write. Leave sufficient free space for the incoming full backup before cleanup can run.

The backup inventory shows which sets were enrolled at creation. Sets created with retention disabled, older manifests, incomplete sets, sets from a different policy namespace, and sets held for recovery are excluded from the count and deletion. The total visible can therefore exceed the configured limit. A restore operation pins an enrolled source before staging any recovery files. The pin remains after staging or registration because recovery may still depend on its original manifest. Restore failures also leave the pin in place.

Live disk sets and stopped full sets are counted independently. A live replacement cannot cause a stopped recovery set to be retired.

## What the task reports

A failed replacement leaves earlier sets in place. A successfully published replacement can report that cleanup paused. Inspect its task message for the reason. Causes include another unresolved operation, unavailable storage, changes to the replacement, unfamiliar files or unresolved host references. Inspect the named issue and allow the next verified backup to reassess the repository. Disabling the policy suspends future enrollment and cleanup. Re-enabling it on the same host and storage resumes management of previously enrolled sets.

Immediately before removal, the service recounts eligible sets, checks storage identity, inspects domain and snapshot references, and records the intended transition on the state pool. It moves a reviewed candidate into an exclusively created private directory on the same filesystem, then inspects storage references again. Only reviewed regular files whose identities still match may be unlinked. Direct kernel, firmware and auxiliary boot files are checked as well. An opaque QEMU extension, guest filesystem passthrough or custom TPM source pauses pruning. Concurrent edits through the native manager or an external root process do not participate in the service locks.

## Interrupted retirement

1. Open the backup task in **Tasks** and inspect its recovery details. Record the replacement set and the old candidate ID. The replacement has already passed publication checks.
2. Restore the original pool mounts if necessary. Locate the original candidate directory and the private `.avm-retire-<candidate-id>/set` directory in the configured backup repository. Some reviewed files may already have been removed.
3. Inspect the manifests, file identities, remaining artifacts, current VM and snapshot references and any recovery holds. Use the integrity check for the replacement. Preserve uncertain files for investigation.
4. Record the operator's findings before acknowledging the task. Acknowledgement releases its journal lock. A remaining quarantine directory continues to pause further pruning in that repository. The service never replays deletion on restart. Operator-directed reconciliation of an interrupted quarantine is currently manual.

Settings are written to the boot device only on an explicit changed Apply. Backup payloads, quarantine and restore holds live in the backup repository. Required job checkpoints live on the state pool. Diagnostic logs and monitoring switches operate independently.
