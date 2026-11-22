// SPDX-License-Identifier: GPL-2.0-only
import { api } from "./api";
import { button, el } from "./dom";
import { boot, t } from "./i18n";
import { readWhileOpen } from "./live-read";
import { pendingChanges } from "./pending";
import type { Job, VM } from "./types";

type GuestInterface = { name: string; addresses: string[] };
type GuestReport = { reported: string[]; hostname?: string; os?: string; kernel?: string; interfaces?: GuestInterface[] };
type OpenSection = (area: string, item?: string) => void;

function fact(list: HTMLDListElement, label: string, value: string | HTMLElement, translate = true) {
  const cell = el("dd");
  cell.append(value);
  list.append(el("dt", translate ? t(label) : label), cell);
  return cell;
}

function capacity(bytes: number) {
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let n = bytes, i = 0;
  while (n >= 1024 && i < units.length - 1) { n /= 1024; i++; }
  return n.toLocaleString(boot.locale, {maximumFractionDigits:2}) + " " + units[i];
}

// Choose a useful address to display. The guest agent does not report a default route.
function guestAddress(interfaces: GuestInterface[]) {
  const candidates = interfaces.flatMap(iface => iface.addresses.map(address => {
    const virtual = /^(docker\d+$|br-[0-9a-f]+$|veth|cni\d+$|virbr\d+$|flannel\.)/i.test(iface.name);
    const linkLocal = /^(fe[89ab][0-9a-f]:|169\.254\.)/i.test(address);
    return {name:iface.name, address, rank:Number(linkLocal) * 4 + Number(virtual) * 2 + Number(address.includes(":"))};
  }));
  return candidates.sort((a,b) => a.rank - b.rank)[0];
}

function guestFacts(vm: VM, cadence: number, kernel: HTMLElement) {
  const area = el("div", "", "avm-guest-report");
  const note = el("p", "", "avm-guest-note");
  area.append(note);
  if (vm.state !== "running" || !vm.active?.hotplug?.agent) {
    note.textContent = t(vm.state !== "running" ? "Start the VM to read guest details." : "Configure a QEMU guest agent channel to read guest details.");
    return area;
  }
  note.setAttribute("role", "status");
  const list = el("dl", "", "avm-summary-facts");
  const hostname = fact(list, "Guest hostname", "—");
  const os = fact(list, "Operating system", "—");
  const ip = el("span", "", "avm-summary-address");
  const address = el("bdi", "—"), adapter = el("small");
  ip.append(address, adapter);
  fact(list, "Guest address", ip);
  const all = el("details", "", "avm-summary-disclosure avm-addresses");
  const label = el("summary");
  const count = el("span", "", "avm-count");
  label.append(t("All guest addresses"), count);
  const interfacesList = el("dl", "", "avm-address-list");
  all.append(label, interfacesList);
  all.hidden = true;
  area.append(list, all);
  let lastAddresses = "";
  function display(report?: GuestReport, message = "") {
    const interfaces = report?.interfaces || [];
    const best = guestAddress(interfaces);
    hostname.textContent = report?.hostname || "—";
    os.textContent = report?.os || "—";
    kernel.textContent = report?.kernel || "—";
    address.textContent = best?.address || (report?.reported?.includes("interface") ? t("No addresses reported.") : "—");
    adapter.textContent = best?.name || "";
    note.textContent = message;
    // Keep the disclosure, its focus and its expanded state across live updates.
    const revision = JSON.stringify(interfaces);
    if (revision === lastAddresses) return;
    lastAddresses = revision;
    count.textContent = String(interfaces.reduce((total, iface) => total + iface.addresses.length, 0));
    all.hidden = interfaces.length === 0;
    interfacesList.replaceChildren();
    for (const iface of interfaces) {
      const addresses = el("div");
      addresses.append(...iface.addresses.map(value => el("bdi", value)));
      fact(interfacesList, iface.name, addresses, false);
    }
  }
  note.textContent = t("Reading the guest agent.");
  readWhileOpen(area, async () => {
    try {
      const result: GuestReport = await api("guest-details", undefined, {vmId:vm.uuid});
      if (!area.isConnected) return;
      if (result.reported?.length) display(result);
      else display(undefined, t("The guest agent did not respond. Check that its service is running in the VM."));
    } catch {
      if (area.isConnected) display(undefined, t("Guest details could not be read."));
    }
  }, cadence);
  return area;
}

function deviceGroup(title: string, action: string, area: string, rows: {name:string; description:string; value:string; key:string}[], edit: OpenSection) {
  const group = el("div", "", "avm-summary-devices");
  const header = el("div", "", "avm-summary-device-heading");
  const heading = el("h4", t(title));
  heading.append(el("span", String(rows.length), "avm-count"));
  header.append(heading, button(action, () => edit(area), "avm-summary-action"));
  group.append(header);
  const more = el("details", "", "avm-summary-disclosure");
  more.append(el("summary", t("More devices") + " (" + (rows.length - 3) + ")"));
  for (const [index, row] of rows.entries()) {
    const control = button("", () => edit(area, row.key), "avm-device-line");
    const label = el("span", "", "avm-device-label");
    label.append(el("bdi", row.name));
    if (row.description) label.append(el("small", row.description));
    control.append(label, el("span", row.value, "avm-device-value"));
    control.dataset.navFocus = area + "/" + row.key;
    (index < 3 ? group : more).append(control);
  }
  if (!rows.length) group.append(el("p", t(area === "Storage" ? "No virtual disks." : "No network adapters."), "avm-guest-note"));
  if (rows.length > 3) group.append(more);
  return group;
}

export function vmSummary(vm: VM, organization: HTMLElement, cadence: number, identity: HTMLElement, edit: OpenSection, jobs: Job[] = []) {
  const layout = el("div", "", "avm-vm-summary");
  const d = vm.active || vm.saved;
  const info = el("section", "", "avm-summary-section");
  info.append(el("h3", t("VM information")));
  const kernel = el("bdi", "—");
  info.append(guestFacts(vm, cadence, kernel));
  const config = el("dl", "", "avm-summary-facts avm-summary-config");
  function editable(label: string, value: string, action: string, section: string) {
    const control = button("", () => edit("Hardware", section), "avm-value-action");
    control.append(el("span", value));
    control.setAttribute("aria-label", t(action));
    control.title = t(action);
    fact(config, label, control);
  }
  editable("Virtual CPUs", String(d.vcpus), "Edit processors", "Processor");
  editable("Configured memory", capacity(vm.saved.memoryKiB * 1024), "Edit memory", "Memory");
  if (vm.active && d.memoryKiB !== vm.saved.memoryKiB) fact(config, "Assigned memory", capacity(d.memoryKiB * 1024));
  const platform = el("details", "", "avm-summary-disclosure");
  platform.append(el("summary", t("Platform and identity")));
  const facts = el("dl", "", "avm-summary-facts");
  fact(facts, "VM identity", el("bdi", vm.uuid));
  if (vm.title) fact(facts, "Display title", vm.title);
  if (vm.description) fact(facts, "Description", vm.description);
  fact(facts, "Native autostart", t(vm.nativeAutostart === undefined ? "Unknown" : vm.nativeAutostart ? "Enabled" : "Disabled"));
  fact(facts, "Machine", d.machine || "—");
  fact(facts, "TPM", t(d.tpm ? "Present" : "Absent"));
  if (d.hotplug) fact(facts, "Guest agent channel", t(d.hotplug.agent ? "Configured" : "Not configured"));
  fact(facts, "Kernel release", kernel);
  platform.append(facts);
  identity.classList.add("avm-summary-disclosure");
  info.append(config, platform, identity);

  const devices = el("section", "", "avm-summary-section");
  devices.append(el("h3", t("Disks and network")),
    deviceGroup("Disks", "Manage disks", "Storage", d.disks.map(disk => ({
      name:disk.target, description:[disk.format?.toUpperCase(),disk.bus].filter(Boolean).join(" · "),
      value:disk.capacity ? capacity(disk.capacity) : "—", key:"disk:" + disk.target,
    })), edit),
    deviceGroup("Network adapters", "Manage adapters", "Network", d.nics.map(nic => ({
      name:nic.bridge || nic.hostDevice || nic.network || nic.type || t("Network adapter"),
      description:[nic.model, nic.mac].filter(Boolean).join(" · "),
      value:nic.bridgePort?.vlan ? "VLAN " + nic.bridgePort.vlan : "", key:"nic:" + nic.mac.toLowerCase(),
    })), edit));
  const pending = pendingChanges(vm, jobs);
  pending.classList.add("avm-summary-pending");
  layout.append(info, devices, pending, organization);
  return layout;
}
