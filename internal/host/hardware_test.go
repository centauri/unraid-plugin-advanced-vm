// SPDX-License-Identifier: GPL-2.0-only
package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func attr(t *testing.T, root, path, value string) {
	t.Helper()
	full := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(value), 0400); err != nil {
		t.Fatal(err)
	}
}
func link(t *testing.T, root, path, target string) {
	t.Helper()
	if err := os.Symlink(target, filepath.Join(root, path)); err != nil {
		t.Fatal(err)
	}
}
func TestHardwareReadOnlySysfsAndPartialData(t *testing.T) {
	root := t.TempDir()
	cpu := "devices/system/cpu/"
	attr(t, root, cpu+"present", "0-3\n")
	attr(t, root, cpu+"online", "0,2-3\n")
	for id := 0; id < 4; id++ {
		path := fmt.Sprintf("%scpu%d/topology/", cpu, id)
		socket := "0\n"
		if id == 3 {
			socket = "-1"
		}
		attr(t, root, path+"physical_package_id", socket)
		attr(t, root, path+"core_id", fmt.Sprint(id/2))
		attr(t, root, path+"thread_siblings_list", fmt.Sprintf("%d-%d", id/2*2, id/2*2+1))
	}
	pci := "bus/pci/devices/"
	for _, addr := range []string{"0000:03:00.0", "0000:03:00.1"} {
		attr(t, root, pci+addr+"/vendor", "0x1234\n")
		attr(t, root, pci+addr+"/device", "0xabcd\n")
		attr(t, root, pci+addr+"/class", "0x030000\n")
		// Relative links as exposed by Linux, without opening their target.
		link(t, root, pci+addr+"/iommu_group", "../../../../kernel/iommu_groups/0")
	}
	link(t, root, pci+"0000:03:00.0/driver", "../../../../bus/pci/drivers/vfio-pci")
	attr(t, root, pci+"0000:04:00.0/vendor", "bad")
	attr(t, root, pci+"not-a-pci-address/config", "ignored")
	// A complete file fingerprint detects writes or created files during inspection.
	fingerprint := func() map[string]string {
		out := map[string]string{}
		err := filepath.WalkDir(root, func(path string, e os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e.Type().IsRegular() {
				b, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				i, err := e.Info()
				if err != nil {
					return err
				}
				out[path] = fmt.Sprintf("%s:%d:%v", b, i.ModTime().UnixNano(), i.Mode())
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := fingerprint()
	h, err := hardwareAt(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.CPUs) != 4 || len(h.PCI) != 3 || h.At.IsZero() {
		t.Fatalf("inventory: %+v", h)
	}
	if *h.CPUs[0].Online != true || *h.CPUs[1].Online != false || h.CPUs[3].Socket != nil {
		t.Fatal("offline or unknown topology lost")
	}
	if h.PCI[0].Group == nil || *h.PCI[0].Group != 0 || h.PCI[0].Driver != "vfio-pci" || h.PCI[1].Driver != "" {
		t.Fatal("driver/group interpretation", h.PCI)
	}
	if h.PCI[2].Group != nil || h.PCI[2].Vendor != "" || len(h.Warnings) != 2 {
		t.Fatal("missing data did not remain unknown", h)
	}
	if !reflect.DeepEqual(before, fingerprint()) {
		t.Fatal("hardware inspection wrote files")
	}
}
func TestHardwareMissingAndCancelled(t *testing.T) {
	root := t.TempDir()
	h, err := hardwareAt(context.Background(), root)
	if err != nil || len(h.Warnings) != 2 || h.CPUs == nil || h.PCI == nil {
		t.Fatal(h, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = hardwareAt(ctx, root); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation", err)
	}
	attr(t, root, "devices/system/cpu/present", "0")
	attr(t, root, "devices/system/cpu/online", "invalid")
	h, err = hardwareAt(context.Background(), root)
	if err != nil || len(h.CPUs) != 1 || h.CPUs[0].Online != nil {
		t.Fatal("invented online state", h, err)
	}
}
func TestHardwareInputBounds(t *testing.T) {
	for _, raw := range []string{"0-4096", "0,0", "0-3,2", "-1", "3-2", "65536", "1-2-3", "0,", "" + strings.Repeat("1", 100)} {
		if _, err := cpuList(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	ids, err := cpuList("3,0-2,65535")
	if err != nil || !reflect.DeepEqual(ids, []int{0, 1, 2, 3, 65535}) {
		t.Fatal(ids, err)
	}
	root := t.TempDir()
	attr(t, root, "oversize", strings.Repeat("0", 4097))
	if _, err := readAttribute(filepath.Join(root, "oversize")); err == nil {
		t.Fatal("unbounded attribute")
	}
}
