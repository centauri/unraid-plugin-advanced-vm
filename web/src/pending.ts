// SPDX-License-Identifier: GPL-2.0-only
import type { Definition, VM, Job } from "./types";
import { el } from "./dom";
import { t } from "./i18n";
import { comparison } from "./operations";
import { portName } from "./storage-add";

function configured(d: Definition, balloon: boolean) {
  const fields = new Map<string, string>();
  function add(label: string, ...values: (string | number | undefined)[]) {
    const value = values.filter((v) => v !== undefined && v !== "").join(" · ");
    if (value) fields.set(label, value);
  }
  add(t("Virtual CPUs"), d.vcpus, d.maxVcpus);
  add(t("CPU model"), d.cpuMode, d.cpuMode === "custom" ? d.cpuModel : "");
  if (d.topology)
    add(
      t("CPU topology"),
      [
        d.topology.sockets,
        d.topology.dies || 1,
        d.topology.clusters || 1,
        d.topology.cores,
        d.topology.threads,
      ].join(" × "),
    );
  add(t("CPU scheduling weight"), d.cpuShares);
  add(t("CPU quota"), d.cpuQuota, d.cpuPeriod);
  add(t("CPU set"), d.cpuSet);
  for (const p of d.vcpuPins || []) add("vCPU " + p.id, p.cpuSet);
  for (const p of d.ioThreadPins || []) add("I/O " + p.id, p.cpuSet);
  add(t("Emulator pinning"), d.emulatorPin);
  add(t("Maximum memory"), d.maxMemoryKiB / 1024 + " MiB");
  if (!balloon) add(t("Configured memory"), d.memoryKiB / 1024 + " MiB");
  add(t("Boot order"), ...(d.bootOrder || []));
  add(t("Machine"), d.machine);
  add(t("TPM"), t(d.tpm ? "Present" : "Absent"));
  add("NVRAM", d.nvram);
  for (const disk of [
    ...d.disks,
    ...(d.optical || []),
    ...(d.otherStorage || []),
  ]) {
    const position =
      disk.controller && disk.position
        ? disk.controller + " " + portName(disk.controller, disk.position)
        : "";
    const limits =
      "ioLimits" in disk
        ? Object.entries(disk.ioLimits || {})
            .filter(([, v]) => v)
            .sort(([a], [b]) => a.localeCompare(b))
            .map(([k, v]) => k + " " + v)
            .join(", ")
        : "";
    add(
      disk.target,
      disk.source || t("Empty drive"),
      disk.bus,
      position,
      "format" in disk ? disk.format : "",
      limits,
    );
  }
  if (d.usbAssignments?.length)
    add(t("USB devices"), ...d.usbAssignments.slice().sort());
  if (d.pciDevices?.length)
    add(
      t("PCI devices"),
      ...d.pciDevices.map((p) => p.source + " " + p.address).sort(),
    );
  for (const c of d.controllers || []) add(c.id, c.model || c.bus, c.pci);
  for (const n of d.nics) {
    const rate = (b: typeof n.inbound) =>
      b
        ? [b.average, b.peak, b.burst, b.floor].map((x) => x || 0).join("/")
        : "";
    add(
      n.mac.toLowerCase(),
      n.type,
      n.model,
      n.network || n.bridge || n.hostDevice,
      n.bridgePort?.vlan ? "VLAN " + n.bridgePort.vlan : "",
      n.link || "up",
      rate(n.inbound),
      rate(n.outbound),
    );
  }
  for (const g of d.hardwareEditors || [])
    for (const f of g.fields)
      add(t(g.title) + " · " + g.key + " · " + t(f.label), f.value);
  return fields;
}
export function pendingChanges(vm: VM, jobs: Job[] = []) {
  const card = el("section", "", "avm-card");
  card.append(el("h3", t("Pending changes")));
  if (!vm.active) {
    card.append(
      el(
        "p",
        t("The VM is stopped. Its next start uses the saved configuration."),
      ),
    );
    return card;
  }
  const started =
    vm.uptimeSeconds === undefined
      ? Infinity
      : Date.now() - (vm.uptimeSeconds + 1) * 1000;
  const memorySaved = jobs.some(
    (j) =>
      j.plan.change.vmId === vm.uuid &&
      j.plan.change.kind === "memory.assign" &&
      j.savedVerified &&
      Date.parse(j.updated || "") >= started &&
      Number(j.plan.change.value) * 1024 === vm.saved.memoryKiB,
  );
  const ignoreBalloon = vm.active.balloon && !memorySaved;
  const live = configured(vm.active, ignoreBalloon),
    saved = configured(vm.saved, ignoreBalloon);
  const rows: [string, string, string][] = [];
  for (const key of new Set([...live.keys(), ...saved.keys()])) {
    if (live.get(key) !== saved.get(key))
      rows.push([
        key,
        live.get(key) || t("Absent"),
        saved.get(key) || t("Absent"),
      ]);
  }
  if (rows.length)
    card.append(
      el("p", t("A full stop and start loads the saved values.")),
      comparison(rows),
    );
  else
    card.append(
      el(
        "p",
        t("The displayed hardware settings match the saved configuration."),
      ),
    );
  return card;
}
