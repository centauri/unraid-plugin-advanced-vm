// SPDX-License-Identifier: GPL-2.0-only
import { api } from "./api";
import { el } from "./dom";
import { boot, t } from "./i18n";
import { memoryReporting } from "./memory-reporting";
import type { VM, Settings } from "./types";
import { readWhileOpen } from "./live-read";
import { formatMeasurement, sampleUsage, type Sample } from "./performance";

export type OverviewFeed = { enabled: boolean; sampleSeconds: number; samples: Sample[] | null };

export type VMUsage = ReturnType<typeof sampleUsage>;

export function overviewTelemetry(interval: number, onRead?: (readings: Map<string, VMUsage>) => void, scope?: {vm: VM; settings: Settings}) {
  const section = el("section", "", "avm-fleet-usage");
  const title = t(scope ? "Current usage" : "VM workload");
  section.setAttribute("aria-label", title);
  const header = el("header");
  const status = el("span", t("Waiting for measurements"));
  header.append(el("h2", title), status);
  const grid = el("div", "", "avm-usage-cards");
  section.append(header, grid);

  function card(title: string) {
    const block = el("div", "", "avm-usage-card");
    const value = el("strong", "—");
    const detail = el("small", " ");
    block.append(el("h3", t(title)), value, detail);
    grid.append(block);
    return { block, value, detail };
  }
  const cpu = card(scope ? "CPU utilization" : "VM CPU utilization");
  const ram = card("Unraid memory usage");
  const network = card(scope ? "Network traffic" : "VM network traffic");
  function directions() {
    const pair = el("div", "", "avm-throughput");
    function direction(title: string) {
      const item = el("div");
      const value = el("strong", "—");
      item.append(el("small", t(title)), " ", value);
      pair.append(item);
      return value;
    }
    const received = direction("Received"), sent = direction("Sent");
    network.value.replaceWith(pair);
    network.detail.remove();
    return (rx: number | null, tx: number | null) => {
      received.textContent = rx === null ? "—" : formatMeasurement(rx, "rate");
      sent.textContent = tx === null ? "—" : formatMeasurement(tx, "rate");
    };
  }
  const traffic = scope && directions();
  function meter(block: HTMLElement) {
    const track = el("div", "", "avm-reading-track"), fill = el("span");
    track.setAttribute("aria-hidden", "true");
    track.append(fill);
    block.append(track);
    return (percent: number | null) => {
      track.hidden = percent === null;
      fill.style.width = Math.max(0, Math.min(100, percent || 0)) + "%";
    };
  }
  const cpuMeter = scope && meter(cpu.block), ramMeter = scope && meter(ram.block);
  cpuMeter?.(null);
  ramMeter?.(null);
  const guest = scope && memoryReporting(scope.vm, scope.settings, true);
  if (guest) ram.block.append(guest.box);
  const clear = () => {
    guest?.update();
    traffic?.(null, null);
    cpuMeter?.(null);
    ramMeter?.(null);
    for (const item of [cpu, ram, network]) {
      item.value.textContent = "—";
      item.detail.textContent = " ";
    }
  };
  let stamp = "";
  const observed = (count: number, total: number) =>
    t("Reporting VMs") + " · " + count + " / " + total;

  async function read() {
    let result: OverviewFeed;
    try {
      result = await api("overview-metrics");
    } catch {
      if (section.isConnected)
        status.textContent = [t("Connection interrupted"), stamp].filter(Boolean).join(" · ");
      return;
    }
    if (!section.isConnected || document.hidden) return;
    const samples = result.samples || [];
    const latest = samples[samples.length - 1];
    if (!result.enabled || !latest) {
      clear();
      onRead?.(new Map());
      stamp = "";
      status.textContent = result.enabled ? t("Waiting for measurements") : t("Monitoring disabled");
      return;
    }
    const at = Date.parse(latest.at);
    const cadence = result.sampleSeconds || interval;
    stamp = new Date(at).toLocaleString(boot.locale);
    const stale = Date.now() - at > 2.5 * cadence * 1000;
    status.textContent = (stale ? t("Last known measurements") : t("Last measured")) + " · " + stamp;
    const prior = samples[samples.length - 2];
    if (scope) {
      const { vm } = scope;
      const counters = latest.data[vm.uuid];
      if (!counters || ![1, 3].includes(counters["state.state"])) {
        clear();
        status.textContent = t("No current measurements for this VM.");
        return;
      }
      const reading = sampleUsage(latest, prior, vm.uuid, cadence);
      cpuMeter?.(reading.cpu);
      ramMeter?.(reading.nativeUsed !== null && reading.assigned && reading.assigned > 0 ? 100 * reading.nativeUsed / reading.assigned : null);
      cpu.value.textContent = reading.cpu === null ? "—" : formatMeasurement(reading.cpu, "cpu");
      cpu.detail.textContent = t("Virtual CPUs") + " · " + (counters["vcpu.current"] ?? (vm.active || vm.saved).vcpus);
      ram.value.textContent = reading.nativeUsed === null ? "—" : formatMeasurement(reading.nativeUsed, "memory");
      ram.detail.textContent = t("Assigned memory") + " · " + (reading.assigned === null ? "—" : formatMeasurement(reading.assigned, "memory"));
      guest!.update(reading);
      traffic?.(reading.rx, reading.tx);
      return;
    }
    let total = 0, cpuVMs = 0, ramVMs = 0, networkVMs = 0;
    let hostUsed = 0, hostVMs = 0;
    let weightedCPU = 0, cores = 0, used = 0, received = 0, sent = 0;
    const readings = new Map<string, VMUsage>();
    for (const [id, counters] of Object.entries(latest.data)) {
      if (counters["state.state"] !== 1 && counters["state.state"] !== 3) continue;
      total++;
      const usage = sampleUsage(latest, prior, id, cadence);
      readings.set(id, usage);
      if (usage.cpu !== null) {
        const n = counters["vcpu.current"];
        cpuVMs++; cores += n; weightedCPU += usage.cpu * n;
      }
      if (usage.nativeUsed !== null) { hostVMs++; hostUsed += usage.nativeUsed; }
      if (usage.guestUsed !== null) { ramVMs++; used += usage.guestUsed; }
      if (usage.rx !== null && usage.tx !== null) {
        networkVMs++; received += usage.rx; sent += usage.tx;
      }
    }
    onRead?.(readings);
    cpu.value.textContent = cores ? formatMeasurement(weightedCPU / cores, "cpu") : "—";
    ram.value.textContent = hostVMs ? formatMeasurement(hostUsed, "memory") : "—";
    network.value.textContent = networkVMs
      ? t("Received") + " " + formatMeasurement(received, "rate") + " · " + t("Sent") + " " + formatMeasurement(sent, "rate")
      : "—";
    cpu.detail.textContent = observed(cpuVMs, total);
    ram.detail.textContent = observed(hostVMs, total) + " · " + t("Guest memory used") + " " +
      (ramVMs ? formatMeasurement(used, "memory") : "—") + " (" + ramVMs + " / " + total + ")";
    network.detail.textContent = observed(networkVMs, total);
  }
  if (scope && (!scope.settings.enabled || !scope.settings.monitoring)) status.textContent = t("Monitoring disabled");
  else if (scope && !scope.vm.active) status.textContent = t("No measurements for this stopped VM.");
  else readWhileOpen(section, read, Math.max(10, interval || 60) * 1000);
  return section;
}
