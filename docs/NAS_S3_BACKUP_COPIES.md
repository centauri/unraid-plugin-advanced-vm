# NAS and S3 backup copies

Local beta 2026.11.17m adds two destination adapters alongside the existing restricted Unraid SSH receiver. Full, completed backup sets can be copied and retrieved from both central Backups and a VM's Backups tab. The VM is never started, stopped, defined or otherwise changed by a copy or retrieval.

## Configure a destination

Open **Settings → External backup destinations**. Add up to eight uniquely named destinations. Apply saves destination metadata only. Opening the page or applying unchanged settings performs no configuration write.

For **SMB / NFS share**, mount the share using Unraid's normal facilities first, then use the native path field to select an existing directory. The adapter does not mount shares or install a network-filesystem service. The selected path must be a writable, original SMB/NFS mount under `/mnt`, without symlinks, bind aliases or nested mounts. Bounded I/O timeouts (`soft` or `softerr`) and atomic hard-link publication are required. Unsupported servers fail before backup payload is sent. Loss or replacement of the mount prevents further publication and never creates a substitute directory on the host root filesystem. Use a dedicated share directory with access restricted to backup administrators: NAS access and at-rest protection depend on the server's ACLs and storage configuration.

For **S3-compatible storage**, supply an HTTPS origin endpoint, region, existing bucket and a dedicated nonempty prefix. This version uses path-style requests. The endpoint cannot contain credentials, a path, query or fragment. Certificates must validate against the host trust store. HTTP, redirects and ambient AWS credentials are not used. After Apply, expand **S3 credentials** and explicitly save access/secret keys and, optionally, a session token. Credentials go to a root-only `0600` file on the selected local state pool. They are never returned to the browser or included in settings, job records, diagnostics or logs. Editing destination metadata requires saving credentials against the new revision. Removing a destination retains its secret file on the state pool, as well as all remote backups.

The S3 principal needs `ListBucket` for the selected prefix and `GetObject`/`PutObject` for its objects. Delete permission and bucket creation are unnecessary. Use a dedicated principal scoped to this bucket/prefix. **Request server-side AES256 encryption** sends the provider's SSE-S3 request header. Unsupported encryption requests fail; the plugin does not silently disable the request. HTTPS is transport encryption; client-side backup encryption is not implemented. A complete backup may include reusable firmware, secret dependencies and software TPM state. Verify the provider's access controls and encryption policy before sending real recovery data.

The provider must support create-only `If-None-Match: *` writes. A probe against a fresh task-owned object checks this before any backup payload upload. A service that ignores the condition is rejected. No particular cloud provider has yet been qualified: select and test the actual service before relying on it for recovery.

## Copy, inspect and retrieve

Select a completed local set centrally or under the VM. In **External backup copies**, choose the destination, review it and confirm **Copy backup**. This is an explicit network transfer under the ordinary mutation and durable-journal gates. Existing task results appear in both views. Automatic off-site schedules and remote retention are not included in this milestone.

Select **External backup copies** in the left-hand backup menu to browse a destination. The central view includes all VMs; the VM view filters by original UUID. Metadata is loaded automatically, with 50 scanned IDs per page and a 1,000-set destination listing limit. Listing is not an integrity verification. To use a completed external set, select **Review retrieval**, then **Retrieve backup**. The task reconstructs the full set in the configured local backup repository and independently checks every artifact. It preserves the original manifest, set identity, VM UUID and disk mapping, including optional NVRAM, firmware and TPM artifacts. An identical completed local set is verified without being replaced. A different set with the same ID is refused.

The retrieved set is an incoming copy, excluded from automatic local retention. Select it in ordinary Backups to use existing verification and eligible restore workflows. Retrieval itself does not prove that the guest boots or unlocks BitLocker. It is a verified transport of the previously recorded consistency level, not a new synchronized VM recovery point.

## Format, durability and interruption

The transport format is versioned independently from the unchanged native backup manifest:

- `sets/<set-id>/transport.json`: version 1, source host ID, 32 MiB chunk size and full native manifest.
- `sets/<set-id>/part-<artifact-index>-<chunk-index>`: immutable chunks, at most 32 MiB each.
- `sets/<set-id>/complete.json`: written last, after full independent read-back. Contains the canonical transport descriptor's SHA-256.
- `probes/<task-id>/transport.json`: a tiny create-only capability probe. No backup payload is stored here.

Both adapters publish without overwriting existing named objects. NAS writes a unique partial file, syncs it and atomically hard-links the final name. S3 signs conditional HTTPS PUTs using the S3 SigV4 protocol and Go standard-library HMAC/SHA-256 primitives, tested against the four official AWS signature vectors. Chunking avoids multipart sessions and provider-specific multipart cleanup. The source retains one reusable 32 MiB transfer buffer; streamed reads and metadata are bounded. Ordinary monitoring/logging limits and boot-device write policy are unchanged.

New chunks are read back immediately, then the whole remote set is read again before completion. This consumes approximately twice the payload in downloaded data for a fresh copy, plus listing and metadata requests. A provider may charge for these requests and egress. The review interface calls out read-back charges. Retrieval downloads the payload once and re-reads local files for final verification.

A failed or interrupted job keeps incomplete objects and recovery records. Inspect it through Tasks or Activity, acknowledge the observed outcome, then review a new transfer of the same set. Copy resumes complete chunks after comparing their bytes with the source. Retrieval resumes whole verified artifacts through the existing incoming-copy receiver. Corrupt existing chunks, changed identities, lost mounts or conflicting manifests block progress; the plugin never replaces them automatically. Uncertain operations are not replayed on daemon restart. Each transfer has a 24-hour overall deadline and each S3 request a five-minute bound; a new reviewed task can continue a long interrupted transfer.

Completion records and local journals are durable operation data on the chosen storage, never boot-USB telemetry. No remote retention or deletion is performed. Tiny probe objects and NAS partial files left by a process crash may remain. Review and remove obsolete objects using the destination's own administration tools after resolving related tasks. Keep the source until recovery has been verified.

## Validation and limits

The isolated-kernel run used an actual Samba server and CIFS mount, plus an HTTPS S3 test endpoint with signed requests and explicit test credentials. It transferred and retrieved a 35,015,544-byte synthetic disk across a chunk boundary with configuration, NVRAM and TPM fixture bytes. Every recovered artifact matched. The S3 test rejected an interrupted second chunk, withheld completion and resumed successfully. Credential file permissions and revision binding were checked. Detaching the SMB mount invalidated an already open handle's guard and did not create a local fallback.

Unit and browser tests also cover conditional-write refusal, corrupt chunks, existing metadata collisions, preserved incomplete artifacts, authenticated/CSRF-protected entry points, credential separation, native NAS browsing and shared central/per-VM actions. NFS mount-policy checks are covered; an actual NFS-server transfer remains unvalidated. This run does not qualify a real S3 vendor, WAN behavior or a TPM-bound guest's boot recovery.

The simulator had a separate kernel, no external NIC and its own disposable Btrfs disk. The owner host's VM definitions, PLSNL 01 MPOS disk-layer metadata, native snapshot catalogue and plugin settings matched their pre-test baseline. The simulator powered down and its owned artifacts were removed. Production remains on its previously installed beta.

References: [S3 conditional writes](https://docs.aws.amazon.com/AmazonS3/latest/userguide/conditional-writes.html), [enforcing conditional writes](https://docs.aws.amazon.com/AmazonS3/latest/userguide/conditional-writes-enforce.html), [S3 header-signature specification and test vectors](https://docs.aws.amazon.com/AmazonS3/latest/developerguide/sig-v4-header-based-auth.html).
