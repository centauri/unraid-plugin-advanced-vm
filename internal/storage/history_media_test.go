package storage

import (
	"encoding/json"
	"testing"
)

func TestHistoryAdviceUsesAllPhysicalAncestors(t *testing.T) {
	boolean := func(b bool) *bool { return &b }
	leaf := func(name, transport string, rot bool) blockInfo {
		return blockInfo{Name: name, Type: "disk", Transport: transport, Rotational: boolean(rot), Removable: boolean(false)}
	}
	ssd := leaf("/dev/nvme0n1", "nvme", false)
	hdd := leaf("/dev/sdb", "sata", true)
	usb := leaf("/dev/sdc", "usb", false)
	test := func(b []blockInfo, want HistoryAdvice) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"blockdevices": []blockInfo{{Name: "/dev/dm-0", Type: "crypt", Parents: b}}})
		if got := classifyMembers(raw, []string{"/dev/dm-0"}); got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}
	test([]blockInfo{ssd, ssd}, HistoryAdvice{"ssd", 15})
	test([]blockInfo{ssd, hdd}, HistoryAdvice{"mixed", 60})
	test([]blockInfo{hdd}, HistoryAdvice{"hdd", 60})
	test([]blockInfo{usb}, HistoryAdvice{"removable", 360})
	test([]blockInfo{ssd, usb}, HistoryAdvice{"removable", 360})
	test([]blockInfo{ssd, {Type: "loop"}}, HistoryAdvice{"unknown", 720})
	if got := classifyMembers([]byte(`{"blockdevices":[]}`), []string{"/dev/absent"}); got.Medium != "unknown" {
		t.Fatal(got)
	}
}

func TestPoolMembershipMustBeComplete(t *testing.T) {
	raw := []byte(`{"pools":{"fast":{"state":"ONLINE","vdevs":{"mirror":{"state":"ONLINE","vdevs":{"a":{"vdev_type":"disk","state":"ONLINE","path":"/dev/a"},"b":{"vdev_type":"disk","state":"ONLINE","path":"/dev/b"}}}}}}}`)
	if got := zfsMembers(raw, "fast"); len(got) != 2 {
		t.Fatal(got)
	}
	if got := zfsMembers(raw, "other"); len(got) != 0 {
		t.Fatal("accepted unrelated pool")
	}
	partial := "Total devices 2 FS bytes used 123\n devid 1 size 8 used 4 path /dev/a\n"
	if got := btrfsMembers([]byte(partial)); len(got) != 0 {
		t.Fatal("accepted incomplete Btrfs pool")
	}
	if got := btrfsMembers([]byte(partial + "devid 2 size 8 used 4 path /dev/b\n")); len(got) != 2 {
		t.Fatal(got)
	}
}
