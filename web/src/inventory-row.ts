// SPDX-License-Identifier: GPL-2.0-only
import { button, el } from "./dom";
import { t } from "./i18n";
import type { VMUsage } from "./overview-telemetry";
import { formatMeasurement } from "./performance";
import { memoryReporting } from "./memory-reporting";
import type { Settings, VM } from "./types";

export function inventoryRow(vm: VM, group: string | undefined, settings: Settings,
  starred: boolean, open: () => void, toggleFavorite: () => void) {
  const monitoring = settings.enabled && settings.monitoring;
  const element = el("tr");
  const identity = element.insertCell();
  const identityContent = el("div", "", "avm-inventory-identity");
  const favorite = button(starred ? "★" : "☆", toggleFavorite, "avm-inventory-star");
  favorite.setAttribute("aria-label", t("Toggle favorite") + " · " + vm.name);
  favorite.setAttribute("aria-pressed", String(starred));
  const name = button(vm.name, open, "avm-link", false);
  name.dataset.navFocus = "vm-" + vm.uuid;
  const description = el("div");
  description.append(name);
  if (group) description.append(el("small", group));
  identityContent.append(favorite, description);
  identity.append(identityContent);

  const state = el("span", t(vm.state), "avm-inventory-state");
  state.dataset.state = vm.state;
  element.insertCell().append(state);

  function metric(title: string, value: string, detail?: string) {
    const cell = element.insertCell();
    const mobileLabel = el("span", t(title), "avm-inventory-mobile-label");
    mobileLabel.setAttribute("aria-hidden", "true");
    const reading = el("span", value, "avm-inventory-reading");
    cell.append(mobileLabel, reading);
    if (detail) cell.append(el("small", detail));
    return reading;
  }
  const config = vm.active || vm.saved;
  const cores = config?.vcpus > 0 ? String(config.vcpus) : "—";
  const capacity = config?.memoryKiB > 0 ? formatMeasurement(config.memoryKiB, "memory") : "—";
  const cpu = metric(monitoring ? "CPU" : "Virtual CPUs", monitoring ? "—" : cores,
    monitoring ? cores + " vCPU" : undefined);
  const memory = metric(monitoring ? "Unraid memory usage" : "Assigned memory", monitoring ? "—" : capacity,
    monitoring ? t("Assigned") + " " + capacity : undefined);
  if (monitoring) memory.title = t("QEMU resident memory capped at the assigned memory.");
  const reporting = monitoring ? memoryReporting(vm, settings, true) : undefined;
  if (reporting) memory.parentElement?.append(reporting.box);
  const network = monitoring ? metric("Network traffic", "") : undefined;

  function direction(title: string, symbol: string) {
    const line = el("span", "", "avm-inventory-direction");
    const arrow = el("span", symbol);
    arrow.setAttribute("aria-hidden", "true");
    const value = el("span", "—");
    line.title = t(title);
    line.append(arrow, el("span", t(title) + " ", "avm-inventory-sr"), value);
    network?.append(line);
    return value;
  }
  const rx = network && direction("Received", "↓");
  const tx = network && direction("Sent", "↑");
  function update(reading?: VMUsage) {
    if (!monitoring) return;
    const usage = vm.state === "running" || vm.state === "paused" ? reading : undefined;
    cpu.textContent = usage?.cpu == null ? "—" : formatMeasurement(usage.cpu, "cpu");
    memory.textContent = usage?.nativeUsed == null ? "—" : formatMeasurement(usage.nativeUsed, "memory");
    reporting?.update(usage);
    if (rx && tx) {
      rx.textContent = usage?.rx == null ? "—" : formatMeasurement(usage.rx, "rate");
      tx.textContent = usage?.tx == null ? "—" : formatMeasurement(usage.tx, "rate");
    }
  }
  return { element, favorite, update };
}
