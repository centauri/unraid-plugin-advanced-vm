import {pendingChanges} from "./pending";
// SPDX-License-Identifier: GPL-2.0-only
import { readWhileOpen } from "./live-read";
import { api } from "./api";
import { button, el } from "./dom";
import { boot, t } from "./i18n";
import type { VM,Job } from "./types";

export function vmSummary(vm: VM, organization: HTMLElement, cadence: number, identity:HTMLElement, edit:(area:string,part?:string)=>void,jobs:Job[]=[]) {
  const layout = el("div", "", "avm-vm-summary");
  const d = vm.active || vm.saved;
  function section(title: string) {
    const card = el("section", "", "avm-card");
    const list = el("dl", "", "avm-facts");
    card.append(el("h3", t(title)), list);
    layout.append(card);
    return list;
  }
  function fact(parent: HTMLElement, label: string, value: string) {
    parent.append(el("dt", t(label)), el("dd", value));
  }
  const system = section("VM information");
  fact(system, "Host", boot.host || t("Local host"));
  fact(system, "Power state", t(vm.state));
  if (vm.uptimeSeconds !== undefined) {
    const seconds = vm.uptimeSeconds;
    fact(
      system,
      "VM uptime",
      Math.floor(seconds / 86400) +
        " " +
        "d" +
        " · " +
        [Math.floor(seconds / 3600) % 24, Math.floor(seconds / 60) % 60]
          .map((n) => String(n).padStart(2, "0"))
          .join(":"),
    );
  }
  fact(
    system,
    "Native autostart",
    vm.nativeAutostart === undefined
      ? t("Unknown")
      : t(vm.nativeAutostart ? "Enabled" : "Disabled"),
  );
  fact(system, "VM identity", vm.uuid);
  if(vm.title) fact(system,"Display title",vm.title);
  system.parentElement!.append(identity);
  if (vm.description) fact(system, "Description", vm.description);
  const hardware = section("Configured resources");
  fact(hardware, "Virtual CPUs", String(d.vcpus));
  fact(
    hardware,
    "Configured memory",
    (vm.saved.memoryKiB / 1024).toLocaleString() + " MiB",
  );
  if (vm.active)
    fact(hardware, "Assigned memory", (d.memoryKiB / 1024).toLocaleString() + " MiB");
  fact(hardware, "Machine", d.machine || "—");
  fact(hardware, "TPM", t(d.tpm ? "Present" : "Absent"));
  if (d.hotplug)
    fact(
      hardware,
      "Guest agent channel",
      t(d.hotplug.agent ? "Configured" : "Not configured"),
    );
  const devices = section("Disks and network");
  const deviceCard=devices.parentElement!;
  for (const disk of d.disks)
    fact(
      devices,
      disk.target,
      [
        disk.format?.toUpperCase(),
        disk.bus,
        disk.capacity
          ? (disk.capacity / 2 ** 30).toLocaleString(undefined, {
              maximumFractionDigits: 1,
            }) + " GiB"
          : "",
      ]
        .filter(Boolean)
        .join(" · "),
    );
  for (const nic of d.nics)
    fact(
      devices,
      nic.mac,
      [
        nic.bridge || nic.hostDevice || nic.network || nic.type,
        nic.bridgePort?.vlan ? "VLAN " + nic.bridgePort.vlan : "",
      ]
        .filter(Boolean)
        .join(" · "),
    );
  if (!d.disks.length && !d.nics.length)
    devices.replaceWith(el("p", t("No disks or network adapters.")));
  const pending = pendingChanges(vm,jobs);
  const hwActions=el("div","","avm-toolbar"),deviceActions=el("div","","avm-toolbar");
  hwActions.append(button("Edit processors",()=>edit("Hardware","Processor")),button("Edit memory",()=>edit("Hardware","Memory")));
  deviceActions.append(button("Manage disks",()=>edit("Storage")),button("Manage adapters",()=>edit("Network")));
  hardware.parentElement!.append(hwActions);deviceCard.append(deviceActions);
  const guest = section("Guest information");
  const info = guest.parentElement!;
  if (vm.state !== "running" || !d.hotplug?.agent) {
    guest.replaceWith(el("p", t(vm.state !== "running" ? "Start the VM to read guest details." : "Configure a QEMU guest agent channel to read guest details.")));
  } else {
    const status = el("p");
    status.setAttribute("role", "status");
    const output = el("div");
    output.append(status, guest);
    status.textContent = t("Reading the guest agent.");
    info.append(output);
    readWhileOpen(output, async () => {
      try {
        const result = await api("guest-details", undefined, {vmId: vm.uuid});
        if (!output.isConnected) return;
        guest.replaceChildren();
        if (!result.reported?.length) {
          status.textContent = t("The guest agent did not respond. Check that its service is running in the VM.");
          return;
        }
        status.textContent = "";
        fact(guest, "Guest hostname", result.hostname || t("unavailable"));
        fact(guest, "Operating system", result.os || t("unavailable"));
        fact(guest, "Kernel release", result.kernel || t("unavailable"));
        if (result.interfaces?.length) {
          for (const iface of result.interfaces)
            fact(guest, iface.name, iface.addresses.join(", "));
        } else fact(guest, "IP addresses", t(result.reported.includes("interface") ? "No addresses reported." : "unavailable"));
      } catch {
        guest.replaceChildren();
        status.textContent = t("Guest details could not be read.");
      }
    }, cadence);
  }
  pending.classList.add('avm-summary-pending');
  layout.append(pending, organization);
  return layout;
}
