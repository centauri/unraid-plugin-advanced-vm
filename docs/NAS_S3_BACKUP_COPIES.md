# NAS and S3 backup copies

Local beta 2026.11.17m adds two destination adapters alongside the existing restricted Unraid SSH receiver. Full, completed backup sets can be copied and retrieved from both central Backups and a VM's Backups tab. The VM is never started, stopped, defined or otherwise changed by a copy or retrieval.

## Configure a destination

Open **Settings → External backup destinations**. Add up to eight uniquely named destinations. Apply saves destination metadata only. Opening the page or applying unchanged settings performs no configuration write.

For **SMB / NFS share**, mount the share using Unraid's normal facilities first, then use the native path field to select an existing directory. The adapter does not mount shares or install a network-filesystem service. The selected path must be a writable, original SMB/NFS mount under `/mnt`, without symlinks, bind aliases or nested mounts. Bounded I/O timeouts (`soft` or `softerr`) and atomic hard-link publication are required. Unsupported servers fail before backup payload is sent. Loss or replacement of the mount prevents further publication and never creates a substitute directory on the host root filesystem. Use a dedicated share directory with access restricted to backup administrators: NAS access and at-rest protection depend on the server's ACLs and storage configuration.

For **S3-compatible storage**, supply an HTTPS origin endpoint, region, existing bucket and a dedicated nonempty prefix. This version uses path-style requests. The endpoint cannot contain credentials, a path, query or fragment. Certificates must validate against the host trust store. HTTP, redirects and ambient AWS credentials are not used. After Apply, expand **S3 credentials** and explicitly save access/secret keys and, optionally, a session token. Credentials go to a root-only `0600` file on the selected local state pool. They are never returned to the browser or included in settings, job records, diagnostics or logs. Editing destination metadata requires saving credentials against the new revision. Removing a destination retains its secret file on the state pool, as well as all remote backups.

The S3 principal needs `ListBucket` for the selected prefix and `GetObject`/`PutObject` for its objects. Delete permission and bucket creation are unnecessary. Use a dedicated principal scoped to this bucket/prefix. **Request server-side AES256 encryption** sends the provider's SSE-S3 request header. Unsupported encryption requests fail; the plugin does not silently disable the request. The local 2026.11.21a beta also supports client-side encryption, described below. A complete backup may include reusable firmware, secret dependencies and software TPM state. Verify the provider's access controls and encryption policy before sending real recovery data.

The provider must support create-only `If-None-Match: *` writes. A probe against a fresh task-owned object checks this before any backup payload upload. A service that ignores the condition is rejected. At the time of the initial transport qualification, no particular cloud provider had yet been qualified: select and test the actual service before relying on it for recovery.

## Copy, inspect and retrieve

Select a completed local set centrally or under the VM. In **External backup copies**, choose the destination, review it and confirm **Copy backup**. This is an explicit network transfer under the ordinary mutation and durable-journal gates. Existing task results appear in both views. Automatic off-site schedules and remote retention are not included in this milestone.

Select **External backup copies** in the left-hand backup menu to browse a destination. The central view includes all VMs; the VM view filters by original UUID. Metadata is loaded automatically, with 50 scanned IDs per page and a 1,000-set destination listing limit. Listing is not an integrity verification. To use a completed external set, select **Review retrieval**, then **Retrieve backup**. The task reconstructs the full set in the configured local backup repository and independently checks every artifact. It preserves the original manifest, set identity, VM UUID and disk mapping, including optional NVRAM, firmware and TPM artifacts. An identical completed local set is verified without being replaced. A different set with the same ID is refused.

The retrieved set is an incoming copy, excluded from automatic local retention. Select it in ordinary Backups to use existing verification and eligible restore workflows. Retrieval itself does not prove that the guest boots or unlocks BitLocker. It is a verified transport of the previously recorded consistency level, not a new synchronized VM recovery point.

## Watching a transfer

Open a backup in central or per-VM Backups to follow an active S3 transfer. Tasks and VM Activity show the same measurements. The progress bar tracks the current phase. The speed is the combined payload throughput averaged over up to ten seconds. The time estimate uses the rate of progress in this phase. It appears after enough data has arrived and clears when progress stalls or local verification or boot checks begin.

Uploaded and downloaded bytes count backup part bodies as the HTTP client streams them. An interrupted upload can include buffered bytes whose arrival at the destination was never confirmed. The checksum counter shows confirmed verification separately. Successful reads of already uploaded parts count as downloads. A retry sends only missing parts. The checksum counter increases when an entire artifact passes its independent verification. HTTP headers, TLS framing and small control documents are excluded. Live counters and up to 64 recent transfer summaries use RAM. The durable task outcome survives a service restart.

In Settings → External backup destinations, set the bandwidth in KiB/s. New and existing destinations default to unlimited (0). A nonzero limit applies across concurrent uploads, downloads and read-back checks at that destination. To use a different limit during part of the day, choose a start, end and IANA timezone. The window can cross midnight and follows local clock changes. Click Apply changes to save the policy. The same fields are available when configuring a destination from a schedule.

## Destination retention

In **Settings → External backup destinations**, enter the number of copies to keep per VM (1–100). The default of 0 disables retention. **Preview retention** accepts an unsaved count. It lists the current sets, payload sizes, decisions and reasons. The same view is available in central and per-VM **Backups → External backup copies**. A preview uses read-only requests and never changes the policy.

To enforce the count, select **Automatically clean up after a verified copy** and apply the settings. Manual and scheduled S3 copies use the same rule. Enabling the policy alone does not start a sweep. The next successful copy considers older independent sets of the same VM from the same source host at that destination, including copies created before enabling the policy. Copies are ranked by backup creation time. The newest complete stopped-VM recovery point is retained in addition to the count if necessary. Incomplete sets, foreign sources, local recovery holds and sets with missing parts are excluded from the count and protected. A copy outside the retained window cannot trigger removal. Unknown metadata, possible dependencies or unresolved operations suspend cleanup.

The preview uses seals and object inventories. Immediately before retirement the worker reads back and hashes retained sets for that VM, including the replacement. These reads use the destination bandwidth budget and can incur egress charges. A changed inventory or policy stops the operation. The task records the replacement’s verification time before cleanup. An interrupted cleanup or a later acknowledgement preserves that time in both backup views. A journal checkpoint identifies each candidate. The worker conditionally removes the completion marker first, the named parts next and the descriptor last. Inspect an interrupted job in Tasks to see the candidate identity, state and remaining object count. A service restart never replays deletion.

Use a dedicated prefix with a single writer. A different client that independently deletes or rewrites retained objects can invalidate a recovery point. Automatic cleanup supports unversioned buckets only. In addition to existing listing, reading and create-only writing permissions, allow `s3:GetBucketVersioning` on the bucket and `s3:DeleteObject` on the plugin's `sets/*` and `probes/*` under the chosen prefix. Keep deletion rights scoped to that prefix. The worker tests both a mismatched and matching ETag against its disposable probe before touching backup data. Denied permissions or unsupported conditions defer cleanup. Preview and ordinary transfers do not require deletion rights. [S3 conditional delete semantics](https://docs.aws.amazon.com/AmazonS3/latest/userguide/conditional-deletes.html)

## Format, durability and interruption

The transport format is versioned independently from the unchanged native backup manifest:

- `sets/<set-id>/transport.json`: version 1, source host ID, 32 MiB chunk size and full native manifest.
- `sets/<set-id>/part-<artifact-index>-<chunk-index>`: immutable chunks, at most 32 MiB each.
- `sets/<set-id>/complete.json`: written last, after full independent read-back. Contains the canonical transport descriptor's SHA-256.
- `probes/<task-id>/transport.json`: a tiny create-only capability probe. No backup payload is stored here.

Both adapters publish without overwriting existing named objects. NAS writes a unique partial file, syncs it and atomically hard-links the final name. S3 signs conditional HTTPS PUTs using the S3 SigV4 protocol and Go standard-library HMAC/SHA-256 primitives, tested against the four official AWS signature vectors. Chunking avoids multipart sessions and provider-specific multipart cleanup. The source retains one reusable 32 MiB transfer buffer; streamed reads and metadata are bounded. Ordinary monitoring/logging limits and boot-device write policy are unchanged.

New chunks are read back immediately, then the whole remote set is read again before completion. This consumes approximately twice the payload in downloaded data for a fresh copy, plus listing and metadata requests. A provider may charge for these requests and egress. The review interface calls out read-back charges. Retrieval downloads the payload once and re-reads local files for final verification.

A failed or interrupted job keeps incomplete objects and recovery records. Inspect it through Tasks or Activity, acknowledge the observed outcome, then review a new transfer of the same set. Copy resumes complete chunks after comparing their bytes with the source. Retrieval resumes whole verified artifacts through the existing incoming-copy receiver. Corrupt existing chunks, changed identities, lost mounts or conflicting manifests block progress; the plugin never replaces them automatically. Uncertain operations are not replayed on daemon restart. Each transfer has a 24-hour overall deadline and S3 metadata requests have a five-minute deadline. A healthy rate-limited part transfer can continue while its body makes progress, with a five-minute inactivity timeout; a new reviewed task can continue a long interrupted transfer.

Completion records and local journals are durable operation data on the chosen storage, never boot-USB telemetry. S3 retention requires explicit opt-in. Tiny probe objects and NAS partial files left by a process crash may remain. Review and remove obsolete objects using the destination's own administration tools after resolving related tasks. Keep the source until recovery has been verified.

## Validation and limits

The isolated-kernel run used an actual Samba server and CIFS mount, plus an HTTPS S3 test endpoint with signed requests and explicit test credentials. It transferred and retrieved a 35,015,544-byte synthetic disk across a chunk boundary with configuration, NVRAM and TPM fixture bytes. Every recovered artifact matched. The S3 test rejected an interrupted second chunk, withheld completion and resumed successfully. Credential file permissions and revision binding were checked. Detaching the SMB mount invalidated an already open handle's guard and did not create a local fallback.

Unit and browser tests also cover conditional-write refusal, corrupt chunks, existing metadata collisions, preserved incomplete artifacts, authenticated/CSRF-protected entry points, credential separation, native NAS browsing and shared central/per-VM actions. The original run covered NFS mount policy. A later [qualification run](BACKUP_QUALIFICATION.md) exercised a Linux NFSv4.1 server over TCP, mount loss, and direct incremental restore. This run does not qualify a real S3 vendor, WAN behavior or a TPM-bound guest's boot recovery.

The simulator had a separate kernel, no external NIC and its own disposable Btrfs disk. The owner host's VM definitions, production Windows disk-layer metadata, native snapshot catalogue and plugin settings matched their pre-test baseline. The simulator powered down and its owned artifacts were removed. Production remains on its previously installed beta.

References: [S3 conditional writes](https://docs.aws.amazon.com/AmazonS3/latest/userguide/conditional-writes.html), [enforcing conditional writes](https://docs.aws.amazon.com/AmazonS3/latest/userguide/conditional-writes-enforce.html), [S3 header-signature specification and test vectors](https://docs.aws.amazon.com/AmazonS3/latest/developerguide/sig-v4-header-based-auth.html).

## Scheduled copies

Open **Backups → Backup scheduler → Scheduled external copies**, choose the VM and destination, then enable the schedule. The same configuration and execution history appear in **VM → Automation → Scheduled external copy**. Select a local time, timezone and weekdays. One independent copy schedule per VM can coexist with its capture and snapshot schedules.

At the due time the worker selects the most recently created completed local standalone set for that VM, including reconstructed full backups. It excludes received copies, dependent points and incomplete sets. A completed destination set with the expected transfer identity records **Already copied**. Transfer and resume use the same verification and journal as a manual copy. A busy worker or a missed time appears in the schedule history. Allow time after the capture when setting the copy schedule. Removing a destination requires updating its dependent schedules.

### Add and test a destination from a schedule

Choose **Add destination** or **Edit selected destination** in either copy scheduler. For SMB/NFS, select a directory on an already mounted share. For S3, save the bucket and endpoint first, then open **S3 credentials** and save the keys on the operation state pool. For another Unraid host, pin its SSH public key and pair the restricted backup-copy key. The receiver must enable incoming copies, select a writable backup pool and support the storage test protocol introduced in 2026.11.18g.

**Save destination** selects the destination and preserves your VM, time and weekday selections. **Test destination** checks the saved connection and storage. A NAS or S3 test lists the repository, writes a small create-only probe, checks collision handling and reads back the original bytes. Each explicit test leaves a small object under `probes/`, so it can run with credentials that lack delete permission. A paired Unraid host writes, syncs, reopens and removes its own temporary probe. Use **Save copy schedule** when the time and VM are ready.

### Read protection history

Central **Backups → Backup coverage** and **VM → Backups → Backup protection** show the same three dates for each source VM.

| Column | What the date establishes |
|---|---|
| Latest local backup | Creation time of the most recent completed local recovery point still in the configured repository. Includes incremental points and excludes received copies and templates. Opens the set. |
| Last verified external copy | Completion time of the last successful outgoing backup-copy task after destination verification. Opens that task, which identifies the set and destination. The date describes verification at that time. |
| Last successful restore test | Completion time of the last isolated restore boot with an observed guest OS response. Opens the test task. Staging, registration and local integrity checks do not advance this date. |

Each date can refer to a different recovery point. **No verified result recorded** means the available journal has no qualifying result for that VM. **Unavailable** indicates that the relevant source could not be read. Upgrading reuses existing successful tasks and retains the latest qualifying copy and boot records past normal task expiry. Tasks removed before the upgrade cannot be reconstructed.

## Test restore from UpCloud

Open **Backups → External backup copies** centrally or in a VM's Backups tab. Select the destination and a completed set. Choose **Test restore from UpCloud** and review the restore pool, free space, required space and guest RAM. Other S3-compatible destinations offer **Test restore from S3**. The test needs read access to the cloud objects and a configured local restore directory. A local copy of the set is optional.

**Start isolated restore test** admits one storage task on the pool. The test streams a fresh copy, reads the staged files back and checks every manifest digest. Allow room for one complete flattened set plus 64 MiB and enough available memory for the guest plus a 256 MiB host reserve. The remote backup is read-only throughout the test. The temporary VM has a new UUID, no network adapters and a guest-agent channel. The guest must have a working QEMU agent. The five-minute boot check begins after the download.

The Windows security profile additionally requires a stopped full backup containing Secure Boot firmware, NVRAM and TPM state. A fixed read-only guest check confirms the disposable VM's UUID, active Secure Boot, a ready TPM and a fully encrypted, unlocked system volume with active BitLocker and a TPM protector. The test supplies no console input or recovery key. Guest PINs, unavailable PowerShell/WMI or a disabled agent check can prevent unattended verification.

Success is recorded against the **source VM** after the test VM and its scratch directory have been removed. A failed guest check also runs cleanup. A service interruption, changed mount, replaced file or uncertain VM ownership can leave a recovery task. Inspect its generated VM name and pool directory before resolving it. The last successful test date stays unchanged on failure. The source VM, snapshots, source backup and cloud objects are outside the cleanup set.

## Client-side encryption and recovery keys

Use a separate key for each S3 destination. Enter the endpoint, region, bucket and prefix, then expand **Client-side encryption** over HTTPS. Enter a random 32-byte key as 64 hex characters and select **Use recovery key**, or choose **Generate and download recovery key**. Store a copy outside the Unraid server. The downloaded JSON file contains the secret key, its SHA-256 fingerprint and the four S3 location fields. Store this file like a password. Apply the destination and use **Load recovery file** under **S3 credentials**, then save your S3 credentials on the private operation pool. On a replacement server, enter the same location and import the file in **Client-side encryption** before applying it. A different display name or local destination ID is allowed. The importer checks the location and fingerprint. Legacy files containing only a hexadecimal key are also accepted. Test the destination before scheduling copies. A replacement host needs the original endpoint, region, bucket, prefix, recovery key and valid S3 credentials. Losing all copies of the recovery key makes encrypted backup data unrecoverable.

The plugin encrypts and authenticates each chunk, recovery descriptor, completion marker and probe using XChaCha20-Poly1305. Each object gets a fresh random 24-byte nonce. The envelope binds the logical object name to its ciphertext. Object sizes, identifiers and transfer timing remain visible to the storage provider. Settings contain a SHA-256 key fingerprint. The private key is stored alongside S3 credentials on the selected state pool. Choose a new destination when rotating keys and keep the previous key while its backups exist.

New encrypted writes go under `<prefix>/sealed-v1/<fingerprint>/`. Existing plaintext copies remain under their original prefix. Keep their destination available while they are needed. Give the S3 principal list, read and create access to the chosen namespace. Direct dependent copies also need access to `chains/` inside that namespace. Existing explicit deletion permissions for full-set retention apply only where the administrator grants them. Automatic cleanup of independent sets does not prune remote incremental chains.
