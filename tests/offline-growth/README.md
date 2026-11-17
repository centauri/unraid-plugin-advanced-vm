# Stopped-VM disk growth acceptance

Run the scenario inside a disposable Unraid 7.3.4 simulator with nested KVM, an empty libvirt registry, an empty native snapshot catalogue, a private writable data pool and a packaged Advanced VM service with changes enabled. The scenario requires the simulator hostname `avm-disk-lab` and the kernel argument `rdinit=/lab/guest-init`. Its temporary virsh registrations and QEMU image interlock belong entirely to that simulator.

Use the Linux guest kernel and [initramfs payload](../live-growth/guest_linux.go) described in the [host acceptance runbook](../../docs/HOST_TESTS.md#live-disk-growth-under-concurrent-guest-io). Place them at `/lab/grow-kernel` and `/lab/grow-initrd.gz`. Cross-compile the test tracer and copy it into the simulator as `/lab/lockprobe` along with `/lab/image-interlock` and `/lab/scenario`.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o lockprobe ./tests/offline-growth
```

Run `bash /lab/scenario` with a fresh Btrfs test filesystem at `/mnt/ssd-pool`. To exercise an exclusive ZFS share, create the private simulator pool `lab-zfs` and dataset `lab-zfs/domains`, and set `OFFLINE_GROW_TEST_POOL=/mnt/lab-zfs`. The fixture creates the relative share link in the simulator. The daemon's recovery directory can remain on its separate test filesystem.

Both formats must produce `OFFLINE_START_WON`, `OFFLINE_LARGER_WON`, a successful job and `OFFLINE_PASS`. The inverse race pauses the genuine qemu-img at a QEMU permission lock while an independent libvirt client attempts to start the VM. The fixture compares the complete original 80 MiB, checks the new 16 MiB for zeroes and verifies guest reads after a cold boot. The tracer and interlock are test inputs and are excluded from the plugin package.
