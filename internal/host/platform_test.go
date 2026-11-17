// SPDX-License-Identifier: GPL-2.0-only
package host

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHostPlatform(t *testing.T) {
	cases := []struct {
		name, marker, distro, vendor, wantBase, wantVersion string
		supported                                           bool
	}{
		{"native", "7.3.4", "ID=unraid-os\nID_LIKE=slackware", "", "slackware", "7.3.4", true},
		{"legacy marker", "7.2.0", "", "", "unknown", "7.2.0", true},
		{"release candidate", "7.4.0-rc.1", "ID=slackware", "", "slackware", "7.4.0-rc.1", true},
		{"old Unraid", "7.1.4", "", "", "unknown", "7.1.4", false},
		{"Fedora", "", "ID=fedora\nVERSION_ID=44", "", "fedora", "", false},
		{"vendor uCore", "", "", "ID=ucore\nID_LIKE=\"fedora\"", "fedora", "", false},
		{"derivative", "7.3.4", "ID=unraid-os\nID_LIKE='custom fedora'", "", "fedora", "7.3.4", false},
		{"upgraded OS with stale marker", "7.3.4", "ID=unraid-os\nVERSION_ID=8.0.0", "", "other", "7.3.4", false},
		{"new Unraid without marker", "", "ID=unraid-os\nVERSION_ID=8.0.0-beta.1\nID_LIKE=fedora", "", "fedora", "8.0.0-beta.1", false},
		{"new Unraid without base", "8.0.0", "", "", "unknown", "8.0.0", false},
		{"etc takes precedence", "7.3.4", "ID=unraid-os\nID_LIKE=slackware", "ID=fedora", "slackware", "7.3.4", true},
		{"foreign distro", "7.3.4", "ID=debian", "", "other", "7.3.4", false},
		{"invalid marker", "7.3garbage", "ID=unraid-os", "", "other", "", false},
		{"unknown", "", "", "", "unknown", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			files := map[string]string{"etc/os-release": tc.distro, "usr/lib/os-release": tc.vendor}
			if tc.marker != "" {
				files["etc/unraid-version"] = "version=\"" + tc.marker + "\""
			}
			for name, value := range files {
				if value == "" {
					continue
				}
				path := filepath.Join(root, name)
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(value+"\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			p := detectPlatform(root)
			if p.Base != tc.wantBase || p.Unraid != tc.wantVersion || p.ServiceSupported != tc.supported || (p.Reason == "") != tc.supported {
				t.Fatalf("unexpected platform: %+v", p)
			}
		})
	}
}
