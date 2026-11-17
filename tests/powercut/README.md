# Cold-boot relocation acceptance

This opt-in test runs two outer QEMU machines in a private network namespace on an Unraid x86-64 host with nested KVM. Each boots a private copy of the host kernel and initramfs, authenticates to its peer with a pinned test key and runs the plugin daemon and native libvirt. The test init replaces normal Unraid array startup. Each machine has its own Btrfs pool and persistent libvirt registry on separate virtual block devices. Neither machine sees host shares, physical flash, the physical VM registry or an external network. The innermost BIOS guest writes its UUID to sector 2 when it boots.

## Run

Allow 6 GiB of free test storage and 6 GiB available RAM. The runner checks for a private empty directory owned by root, the exact direct SSD pool mount, an isolated network namespace and the expected test directory name. Use a local checkout or extracted copy of these scripts on the test host. Use Bash, stock Unraid tools and the matching OS image checksum files.

```bash
scratch=/mnt/ssd-pool/advanced-vm-test/powercut-$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')
mkdir -m 0700 "$scratch"
AVM_POWER_FIXTURE="$scratch" unshare --net -- bash tests/powercut/run
```

`AVM_POWER_BINARY` optionally selects a separately built Linux amd64 candidate. The default is the installed daemon. The runner prints the binary SHA-256. It reads the three OS images from flash once per run or uses `AVM_POWER_OS_DIR` for previously cached images, always validating the shipped checksums. All temporary data lives in the selected test directory or in the guests' RAM.

## Observations

The runner interrupts its own outer QEMU process with SIGKILL while a known operation is held at a test interlock. It verifies executable and parent PID before signalling it. Reboot uses the same virtual disks, direct I/O and fresh RAM. There is no guest shutdown, VM save or OS sync between reaching an interlock and the cut. Syncs establish the initial test configuration and the final operator-selected autostart policy.

Six interruption points cover partial transfer, the two sides of source autostart disable, source undefine before its reply, destination definition and a lost completion receipt. Tests cut source only, destination only and both, and exercise different restart orders. When an undefine reply is lost before its directory is flushed, either a surviving stopped source or an absent source is valid. The receiver may be registered only after the subsequent source-absence check. Each case requires the recovered journal stage to match its pre-cut value. The normal API must inspect both hosts before acknowledgement or reviewed completion. A final cold boot verifies operator-enabled destination autostart through the guest disk marker.

The runner writes one JSON observation per case to `results.jsonl`. It stops surviving test machines on exit. Copy the results, then remove the dedicated scratch directory after checking the launcher has exited and no process uses its files. The directory includes disposable SSH credentials. Published evidence contains only test outcomes. Storage-controller power loss, a physical second host, real Unraid array events and full machine power-failure guarantees are outside this experiment.
