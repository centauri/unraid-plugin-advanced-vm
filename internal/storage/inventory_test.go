package storage

import "testing"

func TestReadOnlyResourcePoolsAndDatasetBoundaries(t *testing.T) {
	mounts, err := ParseMounts("1 0 0:1 / / rw - rootfs rootfs rw\n2 1 8:1 / /boot rw - xfs /dev/sda rw\n3 1 8:1 / /mnt/flash-alias rw - xfs /dev/sda rw\n4 1 0:4 / /mnt/fast ro - zfs fast ro\n5 4 0:5 / /mnt/fast/domains rw - zfs fast/domains rw\n6 4 0:6 / /mnt/fast/foreign rw - zfs other/data rw\n7 1 8:7 / /mnt/disk1 rw - xfs /dev/sdc rw\n8 1 0:8 / /mnt/user rw - fuse.shfs shfs rw\n9 4 0:9 / /mnt/fast/bind rw - tmpfs tmpfs rw\n")
	if err != nil {
		t.Fatal(err)
	}
	p := poolInventory(mounts)
	if len(p.Roots) != 1 {
		t.Fatal(p.Roots)
	}
	p.datasets = map[string]string{"4": "fast", "5": "fast/domains", "6": "other/data"}
	for path, want := range map[string]string{"/mnt/fast/a": "/mnt/fast", "/mnt/fast/domains/a": "/mnt/fast", "/mnt/fast/foreign/a": "", "/mnt/fast/bind/a": "", "/mnt/fast2/a": "", "/mnt/user/domains/a": "", "/mnt/disk1/a": "", "/mnt/flash-alias/a": ""} {
		if got := p.direct(path); got != want {
			t.Errorf("%s: got %q want %q", path, got, want)
		}
	}
}
