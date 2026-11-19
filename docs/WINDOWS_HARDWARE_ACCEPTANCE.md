# Windows hardware acceptance

18 November 2026. The target is an independently restored Windows 10 IoT Enterprise LTSC build 19044 guest on Q35, inside a separate Unraid 7.3.4 kernel, private libvirt registry and disposable Btrfs pool. It has no external network. The original Windows VM, its native snapshot and the running Linux VM are excluded from mutation.

## What the scenario checks

The saved preparation covers fixed CPU topology (two cores, two threads), memfd/shared memory backing, disk serial/cache/I/O/queue/thread assignment, VNC keyboard layout, native VirtIO NIC queues and four remaining free PCIe ports. Windows reports CPU topology and the boot-disk serial through its guest agent after a cold start. This does not qualify every display, audio, USB, timer or CPU-model combination.

During the live test, Windows repeatedly writes and flushes a deterministic payload while reporting its boot time, UUID and witness checksum. The plugin adds, tunes and removes I/O threads with live-and-saved, live-only and saved-only scopes. Independent QMP queries and operating-system thread IDs establish that the live threads actually exist. Saved-only changes must leave active XML byte-identical; live-only changes must leave inactive XML byte-identical. Windows must remain in the same boot and its write counter must advance at each phase.

The test refuses duplicate thread IDs, invalid worker-pool bounds, deletion of the active boot-disk thread, and deletion of a thread referenced only by the saved disk configuration. After clearing the disk reference while stopped, it removes the final persistent thread and cold-starts the guest again. The witness and flushed payload must retain their SHA-256 values.

I/O threads are QEMU host workers. Windows does not enumerate them as extra CPUs or devices. Adding an unused thread does not automatically move a disk onto it; disk assignment remains a saved setting.

## Findings and corrections

### Adapter queues

With the generic `virtio-net` model, libvirt accepted a definition containing driver queues but omitted the setting from the saved readback. Beta d correctly marked the operation as uncertain, but its preview should have rejected the combination. Direct native definition produced the same omission. Switching the stopped disposable adapter to the native `virtio` model and setting its queues through the plugin succeeded. No production adapter was changed.

Candidate e rejects queues unless the resulting model is `virtio`, and explains this before submission in the form. An explicit combined model/queue change is supported. Model changes cannot silently drop a previously configured queue value.

### Checksummed Btrfs and direct I/O

The first complete Windows operation run passed its thread, guest-I/O and witness checks, including a cold start, but the private Btrfs pool reported data checksum errors for the test disk. **That storage profile failed qualification.** The runtime stack reported kernel `6.18.58-Unraid`; no kernel-version assumption is used to treat it as safe.

Candidate e reads the selected file's storage identity and attributes during review and execution. Direct cache modes (`none` and `directsync`) are refused for checksummed Btrfs images. The explanation offers buffered `writeback` or `writethrough` with the `threads` backend. The plugin never changes inode flags automatically. The guard applies to the hardware-tuning workflow; it is not a repair tool or a claim to audit all pre-existing native VM definitions.

The rerun uses a freshly created disposable NOCOW file, marked before any data is written, and verifies its full contents and NVRAM against the original backup checksums before boot. It also exercises both new refusal paths and the buffered alternative. Btrfs error counters and the current kernel log are checked independently after the run. NOCOW removes Btrfs data checksums for that file; application-level checksums remain part of the acceptance test. This preparation is confined to the test copy.

Btrfs documents the interaction between direct writes, mutable userspace buffers and checksums, including newer-kernel fallback behavior: [Btrfs checksumming](https://btrfs.readthedocs.io/en/stable/Checksumming.html). The observed test failure is recorded separately; this reference alone does not prove its exact kernel-level cause.

## Evidence and limits

The exact candidate e package passed the clean rerun. Windows completed 675 one-MiB write/flush cycles, retained its boot identity during every live change, then cold-started with matching witness and payload checksums. All five Btrfs device error counters were zero and the new kernel log contained no storage errors. The owned test environment was shut down and removed after checking process, mount, loop-device and domain references.

[Machine-readable results](../tests/evidence/windows-hardware-2026-11-18e.json) record the package SHA-256, scope checks, failed earlier profile, preparation retries, local tests and protection checks. Saved/active XML, state and running instance of the protected Linux VM were unchanged. The protected Windows XML/state/autostart, native and libvirt snapshot records and disk/NVRAM metadata were unchanged. Production was on d during this Windows test. Beta e was subsequently installed and verified independently. Private console logs and real guest identities stay outside distributable artifacts. See the [installation and follow-up acceptance record](../tests/evidence/platform-and-protection-2026-11-18f.json).
