// SPDX-License-Identifier: GPL-2.0-only
import type { Job, VM } from "./types";

export type TaskDevice = {
  area: "Network" | "Storage";
  target: string;
  source?: string;
  pci?: string;
  detachedFrom?: string;
};

export function taskDevice(job: Job): TaskDevice | undefined {
  const {kind, target = "", value} = job.plan.change;
  const before = job.plan.before || {};
  switch (kind) {
    case "disk.grow":
    case "disk.throttle":
      return {area:"Storage", target, source:before.source};
    case "disk.attach":
    case "disk.create":
    case "disk.connect":
    case "disk.replug":
      return {area:"Storage", target, source:value};
    case "disk.detach":
    case "disk.disconnect":
      return {area:"Storage", target, source:value, detachedFrom:job.state === "succeeded" ? job.plan.change.mode || "both" : undefined};
    case "disk.relocate":
      return {area:"Storage", target, source:job.state === "succeeded" ? before.destination : before.source};
    case "nic.attach":
    case "nic.link":
    case "nic.bandwidth":
    case "nic.bridge":
    case "nic.source":
    case "nic.reconnect":
      return {area:"Network", target};
    case "nic.detach":
      return {area:"Network", target, detachedFrom:job.state === "succeeded" ? job.plan.change.mode || "both" : undefined};
    case "hardware.edit":
      if (target.startsWith("disk:")) return {area:"Storage", target:target.slice(5), source:before.source};
      if (target.startsWith("nic:")) return {area:"Network", pci:target.slice(4), target:(job.state === "succeeded" ? before.resultMAC : before.originalMAC) || ""};
  }
}

// A target such as vdb or a PCI slot alone can refer to a replacement device.
export function currentDeviceKey(vm: VM | undefined, device: TaskDevice): string | undefined {
  if (!vm || vm.error || !device.target) return;
  let key: string | undefined;
  for (const [scope, definition] of [["live", vm.active], ["config", vm.saved]] as const) {
    if (!definition) continue;
    const detached = device.detachedFrom === "both" || device.detachedFrom === scope;
    if (device.area === "Storage") {
      if (!device.source) return;
      const disks = (definition.disks || []).filter(d => d.target === device.target);
      if (disks.length > 1) return;
      if (disks.length) {
        if (detached || (disks[0].source || disks[0].displaySource) !== device.source) return;
        key = "disk:" + device.target;
      }
    } else {
      const mac = device.target.toLowerCase();
      const nics = (definition.nics || []).filter(n => n.mac.toLowerCase() === mac);
      if (nics.length > 1) return;
      if (nics.length) {
        if (detached || (device.pci && nics[0].address !== device.pci)) return;
        key = "nic:" + mac;
      }
    }
  }
  return key;
}
