// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"slices"
	"strings"
	"testing"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/startup"
)

func TestMaintenanceChecksRunningPrerequisitesWithoutAuthorizingTheirRestart(t *testing.T) {
	const (
		web      = "00000000-0000-4000-a000-000000000001"
		database = "00000000-0000-4000-a000-000000000002"
		dns      = "00000000-0000-4000-a000-000000000003"
		other    = "00000000-0000-4000-a000-000000000004"
	)
	rules := startup.Rules{dns: {Ready: "running", Timeout: 10}, database: {After: []string{dns}, Ready: "agent", Timeout: 20},
		web: {After: []string{database}, Ready: "running", Timeout: 30}, other: {After: []string{database}, Ready: "running", Timeout: 10}}
	ch := model.Change{Kind: maintenanceKind, Mode: "graceful", VMID: database, Value: strings.Join([]string{database, web}, ","), Target: "revision-db,revision-web"}
	scope, err := maintenanceScope(ch, rules)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(scope.starts, []string{database, web}) || !slices.Equal(scope.required, []string{dns, database, web}) || !slices.Equal(scope.observers, []string{other}) {
		t.Fatalf("unexpected execution or observation scope: %+v", scope)
	}
	for _, order := range [][]string{{web, database}, {database, database}, {database, ""}} {
		changed := ch
		changed.Value = strings.Join(order, ",")
		changed.VMID = order[0]
		if _, err = maintenanceScope(changed, rules); err == nil {
			t.Fatalf("unsafe order accepted: %v", order)
		}
	}
}

func TestLegacyMaintenanceTimeoutOnlyAcceptsExactRecordedSuffix(t *testing.T) {
	order := []string{"a", "b", "c"}
	j := model.Job{Stage: "waiting_a", Plan: model.Plan{Change: model.Change{Mode: "graceful"}, Before: map[string]string{"name-a": "DB", "name-b": "Proxy, east", "name-c": "Web"}}}
	rules := startup.Rules{"a": {Ready: "agent", Timeout: 8}}
	j.Message = "DB did not pass the agent readiness check within 8 seconds. No further VMs were started. Not started: Proxy, east, Web."
	got, err := unstartedAfterTimeout(j, order, rules)
	if err != nil || !slices.Equal(got, order[1:]) {
		t.Fatalf("legacy suffix: %v %v", got, err)
	}
	j.Message = strings.Replace(j.Message, "Proxy, east, Web", "Web, Proxy", 1)
	if _, err = unstartedAfterTimeout(j, order, rules); err == nil {
		t.Fatal("unverifiable remaining list accepted")
	}
}
