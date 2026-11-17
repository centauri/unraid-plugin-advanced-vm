package storage

import (
	"testing"
)

func TestMountParsingAndLongestMatch(t *testing.T) {
	m, e := ParseMounts("1 0 0:1 / / rw - rootfs rootfs rw\n2 1 8:1 / /boot rw - vfat /dev/sda1 rw\n3 1 8:2 / /mnt/cache rw - xfs /dev/sdb1 rw\n4 3 8:1 / /mnt/cache/alias rw - vfat /dev/sda1 rw\n")
	if e != nil {
		t.Fatal(e)
	}
	v, e := Match("/mnt/cache/alias/file", m)
	if e != nil || v.Device != "8:1" {
		t.Fatal("nested boot bind not detected")
	}
	v, _ = Match("/mnt/cacheevil/file", m)
	if v.Path != "/" {
		t.Fatal("prefix is not a mount boundary")
	}
	if Within("/mnt/cache/../user", "/mnt/cache") {
		t.Fatal("traversal accepted")
	}
}
func TestMalformedMountsFailClosed(t *testing.T) {
	if _, e := ParseMounts("not a mount"); e == nil {
		t.Fatal("accepted malformed mountinfo")
	}
}

func TestStackedMountsFailClosedAndSuperblockReadOnlyIsRetained(t *testing.T) {
	mounts, err := ParseMounts("1 0 0:1 / / rw - rootfs rootfs rw\n2 1 8:2 / /mnt/cache rw - xfs /dev/sdb1 rw\n3 2 8:3 / /mnt/cache rw - xfs /dev/sdc1 ro\n4 3 8:4 / /mnt/cache/nested rw - xfs /dev/sdd1 rw\n")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Match("/mnt/cache/state", mounts); err == nil {
		t.Fatal("guessed the effective stacked mount")
	}
	nested, err := Match("/mnt/cache/nested/state", mounts)
	if err != nil || nested.Device != "8:4" {
		t.Fatal("unambiguous deeper mount rejected", err)
	}
	if mounts[2].Options != "rw,ro" {
		t.Fatal("read-only superblock option discarded")
	}
}
