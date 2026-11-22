// SPDX-License-Identifier: GPL-2.0-only
import { api } from "./api";
import { button, el } from "./dom";
import { t } from "./i18n";
import { readWhileOpen } from "./live-read";
import type { OverviewFeed, VMUsage } from "./overview-telemetry";
import { formatMeasurement, sampleUsage } from "./performance";
import type { Job, Plan, Settings, VM } from "./types";

function reason(vm: VM, usage?: VMUsage) {
  if (vm.state === "paused") return "VM paused.";
  if (vm.state !== "running") return "VM stopped";
  if (!vm.active) return "Active configuration unavailable";
  if (!vm.capabilities["memory.reporting"]?.available) return "No supported virtio balloon";
  if (!vm.active.memoryStatsPeriod) return "Reporting off";
  if (usage?.guestReport === "stale") return "Guest report expired";
  if (usage?.guestReport === "incomplete") return "Guest counters incomplete";
  return "Waiting for the guest balloon driver";
}

export function memoryReporting(vm: VM, settings: Settings, compact = false) {
  const box = el("details", "", "avm-memory-reporting");
  box.open = !compact;
  const summary = el("summary");
  const note = el("small");
  const detail = el("p");
  detail.hidden = compact;
  const response = el("span");
  response.setAttribute("role", "status");
  const control = button("Enable live reporting", change);
  box.append(summary, detail, note, control, response);
  const cap = vm.capabilities["memory.reporting"]?.available === true;
  const monitoring = settings.enabled && settings.monitoring;
  const allowed = cap && settings.enabled && settings.allowChanges && !!settings.stateDirectory;
  let last: VMUsage | undefined, busy = false, locked = false;
  function render() {
    const on = !!vm.active?.memoryStatsPeriod;
    const measured = monitoring && last?.guestUsed != null;
    const report = measured ? formatMeasurement(last!.guestUsed!, "memory") :
      "— · " + t(monitoring ? reason(vm, last) : "Monitoring disabled");
    if (!compact) detail.textContent = t("Guest memory used") + " " + report;
    summary.textContent = compact ? t("Guest memory used") + " " + report : t("Guest memory reporting");
    note.textContent = !cap ? t("Live reporting requires a running VM with a virtio memory balloon.") :
      !settings.allowChanges ? t("VM changes are disabled in Settings") :
      !settings.stateDirectory ? t("Select a state directory in Settings.") :
      [t(on ? "Reporting enabled" : "Reporting off"),
       t("This setting applies until the VM stops. Readings require the guest balloon driver."),
       ...(!monitoring ? [t("Monitoring disabled")] : [])].join(" · ");
    control.hidden = !cap;
    control.disabled = busy || locked || !allowed;
    control.textContent = t(on ? "Disable live reporting" : "Enable live reporting");
  }

  async function change() {
    if (!allowed || busy || locked || !vm.active) return;
    const previous = vm.active.memoryStatsPeriod || 0;
    const value = previous ? "0" : "10";
    const request = { vmId: vm.uuid, kind: "memory.reporting", mode: "live", value, target: "" };
    busy = true;
    render();
    response.textContent = t("Checking active memory reporting…");
    try {
      const plan: Plan = await api("", { action: "plan", change: request });
      if (!box.isConnected) return;
      if (plan.change.vmId !== vm.uuid || plan.change.kind !== request.kind ||
          plan.change.mode !== "live" || plan.change.value !== value ||
          plan.beforeScopes.live?.value !== String(previous) || !(Date.parse(plan.expires) > Date.now())) {
        throw Error(t("Memory reporting changed. Refresh the VM inventory."));
      }
      locked = true;
      const job: Job = await api("", {action: "submit", planId: plan.id, key: plan.id});
      for (let attempt = 0; attempt < 45; attempt++) {
        const page: { jobs: Job[] } = await api("task-history", undefined, {vmId: vm.uuid, taskId: job.id});
        const record = page.jobs?.find(item => item.id === job.id);
        if (record && !["queued", "running", "verifying"].includes(record.state)) {
          if (record.state !== "succeeded" || !record.liveVerified)
            throw Error(t(record.message || "Check the task before trying again."));
          vm.active.memoryStatsPeriod = Number(value);
          response.textContent = t(previous ? "Live reporting disabled." : "Live reporting enabled.");
          locked = false;
          return;
        }
        if (!box.isConnected) return;
        await new Promise(resolve => setTimeout(resolve, 1000));
      }
      response.textContent = t("Open Tasks to check the reporting change.");
    } catch (err) {
      response.textContent = (err instanceof Error ? t(err.message) : t("Request failed")) +
        (locked ? " " + t("Open Tasks to check the reporting change.") : "");
    } finally {
      busy = false;
      render();
    }
  }
  render();
  if (!compact && monitoring && vm.state === "running") {
    readWhileOpen(box, async () => {
      try {
        const feed: OverviewFeed = await api("overview-metrics");
        const sample = feed.samples?.[feed.samples.length - 1];
        last = feed.enabled && sample?.data[vm.uuid] ? sampleUsage(sample, undefined, vm.uuid, feed.sampleSeconds) : undefined;
        render();
      } catch { detail.textContent = t("Connection interrupted"); }
    }, Math.max(10, settings.sampleSeconds || 60) * 1000);
  }
  return { box, update(usage?: VMUsage) { last = usage; render(); } };
}
