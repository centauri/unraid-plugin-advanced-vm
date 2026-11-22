# Backup qualification for local beta 2026.11.21a

| Recovery question | Acceptance and result |
|---|---|
| Does the chosen incremental point boot? | Three Linux BIOS/QCOW2 recoveries booted under separate test identities. The guest checked unchanged, changed, added and deleted files at the base, selected child and latest boundary. |
| Does Windows recover the exact incremental file state? | A disposable Windows 10 IoT Enterprise LTSC guest (build 19044, BIOS/Q35, 14 GiB QCOW2 system disk) booted from the reconstructed child point. Windows checked stable content, the selected revision, a new file, a deletion, and the absence of a later file. The original test VM stayed off. The recovery VM used a new UUID and had no NIC. |
| Can a remote point survive loss of the local chain? | A real NFSv4.1 server over TCP stored the base and child. The local points were removed from the catalogue. The simulator recovered the selected point, booted the guest and validated its files. Losing the NFS mount blocked publication and produced no fallback files. |
| Is client-encrypted S3 recovery possible? | The HTTPS SigV4 S3 test server retained ciphertext. Recovery into an empty repository reconstructed the expected disk. Tests covered altered payloads, object-name substitution, truncation, wrong keys, conditional creation and retention of independent sets. |
| Can a replacement host recover the original identity? | An empty simulator with a fresh operation journal, VM registry and data pool retrieved complete Linux and Windows backups from the actual UpCloud bucket. Both booted with their original UUID. Windows reported Secure Boot active, a ready software TPM, active BitLocker protection and an unlocked fully encrypted system disk. No recovery password was provided. A separate candidate test exercised the mandatory source handover confirmation and checked that registration leaves autostart disabled. |
| Can an administrator recover a BitLocker file while retaining NTFS metadata? | The plugin exported a verified VHDX. Windows attached it read-only and used the disposable recovery password locally. The default stream, alternate stream and the owner, group and DACL reported by Get-Acl matched, including after a metadata-preserving copy to another NTFS directory. |
| What happens with a full or disappearing pool? | On Unraid 7.2.8 and 7.4.0, real ENOSPC and mount-loss tests protected the source and last successful set. On both, a stopped full backup of a randomly populated RAW disk restored to a new UUID, stayed stopped with autostart off, and matched the original 24 MiB byte for byte. |

The complete-copy cloud boot used the installed 2026.11.19d recovery engine. The new registration safeguard and external chain operations ran with the candidate daemon. The packaged WebGUI ran against independent API fixtures. Two local builds of the final candidate matched byte for byte.

The NFS client and kernel server ran in a disposable simulator. This qualifies the protocol path, not a particular NAS appliance. Direct dependent transfer and client-side encryption were qualified against the signed HTTPS S3 simulator. The original UpCloud policy returned HTTP 403 for the incremental namespace. The follow-up below used a combined policy allowing ordinary sets and encrypted chains.

Use stopped full backups for a synchronized UEFI and software-TPM recovery point. The incremental backend records disk state only. Direct dependent copies are manually reviewed. Remote chain expiration and synthetic-full consolidation remain open.

[Sanitized test results](../tests/evidence/backup-qualification-2026-11-21a.json) · [Incremental backup workflow](INCREMENTAL_BACKUPS.md) · [Windows file recovery](FILE_RECOVERY.md) · [Cold host recovery](BACKUPS.md)

## Encrypted UpCloud round trip, 2026.11.21b

A disposable Linux guest wrote a baseline to a 34 MiB virtual disk, then changed one file, added another and removed a third. The source simulator used 2026.11.21a to upload the base and child to UpCloud. Independent range reads verified the encryption envelope on both descriptors and both sampled disk chunks.

A second simulator ran the packaged 2026.11.21b beta with an empty pool and registry. It received a separately held recovery file and valid S3 credentials. The destination rejected a different key. With the original key, the plugin retrieved the chain, reconstructed the selected point, verified the configuration and disk checksums, and booted an isolated guest. Its guest agent confirmed the changed, added, deleted and unchanged file states. The configured production destination also listed the existing full copies after the combined policy took effect.

[Sanitized test results](../tests/evidence/upcloud-key-recovery-2026-11-21b.json)
