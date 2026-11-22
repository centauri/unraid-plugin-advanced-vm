import { readWhileOpen } from "./live-read";
import { browseField } from "./path-picker";
// SPDX-License-Identifier: GPL-2.0-only
import {capacityField} from "./capacity";
import { api } from "./api";
import { el, button, field, input, select } from "./dom";
import { t } from "./i18n";
import { reviewed } from "./provisioning";
import type { VM, Plan } from "./types";

const labels: Record<string, string> = {
  "cpu.hotplug": "Add live vCPUs",
  "memory.hotplug": "Add a live memory module",
  "resource.prepare": "Reserve hotplug capacity",
  live: "Apply live",
  both: "Apply live and save",
  config: "Save for next full stop/start",
};
const capacityReasons = new Set([
  "An x86-64 PC with ACPI is required.",
  "Reserve more maximum vCPUs while the VM is stopped.",
  "The per-vCPU layout has unsupported hotplug groups.",
  "Reserve a memory ceiling, DIMM slots and one NUMA node while the VM is stopped.",
  "This VM uses a different memory device model.",
  "This memory backing requires separate host reservation.",
  "Configure and start the QEMU guest agent for online verification.",
  "Start the prepared VM to add resources.",
]);
function capabilityReason(reason: string) {
  return capacityReasons.has(reason) ? t(reason) : reason;
}
function cpuAdvisory(code?: string) {
  return code === "windows_19044_cpu"
    ? t(
        "In tests, Windows 10 IoT Enterprise LTSC 2021 kept its original online CPU count on this machine type. A full stop and start can apply a saved CPU change.",
      )
    : "";
}
function scope(modes: string[]) {
  const s = select(modes, undefined, false);
  for (const o of s.options) o.textContent = t(labels[o.value]);
  return s;
}
export function expansionView(
  vm: VM,
  allowed: boolean,
  done: () => Promise<void>,
  section: "cpu" | "memory" | "preparation",
  cadence: number,
) {
  const root = el("section", "", "avm-card"),
    current = vm.active || vm.saved;
  root.append(
    el(
      "h3",
      t(
        section === "cpu"
          ? "CPU hotplug"
          : section === "memory"
            ? "Memory hotplug"
            : "Hotplug preparation",
      ),
    ),
  );
  const h = current.hotplug;
  if (!h) {
    root.append(el("p", t("Resource inventory is unavailable.")));
    return root;
  }
  const table = el("table", "", "avm-table"),
    header = el("tr");
  for (const label of ["Capacity", "Active", "Saved"])
    header.append(el("th", t(label)));
  table.append(header);
  const row = (title: string, live: string, saved: string) => {
    const tr = el("tr");
    tr.append(
      el("th", t(title)),
      el("td", vm.active ? live : "—"),
      el("td", saved),
    );
    table.append(tr);
  };
  const cp = (d: typeof current) => d.vcpus + " / " + d.maxVcpus;
  const mem = (d: typeof current) =>
    d.maxMemoryKiB / 1024 +
    " / " +
    (d.hotplug?.limitKiB ? d.hotplug.limitKiB / 1024 : "—");
  const slots = (d: typeof current) =>
    (d.hotplug?.used || 0) + " / " + (d.hotplug?.slots || 0);
  if (section !== "memory")
    row("Assigned / maximum vCPUs", cp(current), cp(vm.saved));
  if (section !== "cpu")
    row("Installed RAM / hotplug ceiling (MiB)", mem(current), mem(vm.saved));
  if (section !== "cpu")
    row("Used / reserved DIMM slots", slots(current), slots(vm.saved));
  root.append(table);
  if (h.agent && vm.state === "running") {
    const msg = el("div");
    msg.setAttribute("aria-live", "polite");
    msg.textContent = t("Reading the guest agent.");
    root.append(msg);
    readWhileOpen(msg, async () => {
      const data = await api("guest-capacity", undefined, {vmId: vm.uuid});
      if (msg.isConnected)
        msg.textContent = [data.cpu, data.memory, cpuAdvisory(data.cpuAdvisory)].filter(Boolean).join(" · ") || t("unavailable");
    }, cadence);
  } else if (!h.agent)
    root.append(
      el(
        "p",
        t(
          "Add the QEMU guest-agent channel in VM Manager and run the agent inside the guest.",
        ),
      ),
    );
  if (section !== "preparation") {
    const kind = section === "cpu" ? "cpu.hotplug" : "memory.hotplug";
    const box = el("section");
    box.append(el("h4", t(labels[kind])));
    const c = vm.capabilities[kind];
    if (!c?.available || !c.modes?.length) {
      box.append(
        el(
          "p",
          c?.reason
            ? capabilityReason(c.reason)
            : t("Resource inventory is unavailable."),
        ),
      );
      root.append(box);
      return root;
    }
    const amount = input(
        kind === "cpu.hotplug" ? String(current.vcpus + 1) : "256",
        "number",
      ),
      m = scope(c.modes);
    amount.min = kind === "cpu.hotplug" ? String(current.vcpus + 1) : "128";
    amount.max =
      kind === "cpu.hotplug"
        ? String(current.maxVcpus)
        : String(Math.min((h.limitKiB - current.maxMemoryKiB) / 1024, vm.hostAvailableMiB === undefined ? Infinity : Math.max(0, vm.hostAvailableMiB-256)));
    amount.step = kind === "cpu.hotplug" ? "1" : "128";
    amount.required = true;
    box.append(
      kind === "cpu.hotplug" ? field("Requested total vCPUs",amount) : capacityField("Additional memory",amount,"MiB"),
      field("Application mode", m),
    );
    reviewed(
      box,
      "Review hotplug",
      "Apply reviewed hotplug",
      () => {
        if (!amount.reportValidity())
          throw Error(t("Enter a value within the reserved capacity."));
        return {
          kind,
          vmId: vm.uuid,
          target: "",
          mode: m.value,
          value: amount.value,
        };
      },
      (p: Plan) =>
        [
          vm.name,
          p.before.change,
          t(labels[m.value]),
          t("Guest online state will be verified."),
          cpuAdvisory(p.before.cpuAdvisory),
        ]
          .filter(Boolean)
          .join(" · "),
      allowed,
      done,
    );
    root.append(box);
  }
  if (section !== "preparation") return root;
  const pci = el("section");
  pci.append(
    el("h4", t("Reserve free PCIe ports")),
    el(
      "p",
      t(
        "New network adapters and VirtIO disks need a free prepared port. Existing devices keep their addresses.",
      ),
    ),
  );
  const free = el(
    "p",
    t("Free ports") +
      ": " +
      (vm.active?.nicSlots?.length ?? "—") +
      " / " +
      (vm.saved.nicSlots?.length || 0),
  );
  pci.append(free);
  if (vm.capabilities["pcie.prepare"]?.available) {
    const count = input(
      String(Math.min(16, Math.max(4, (vm.saved.nicSlots?.length || 0) + 1))),
      "number",
    );
    count.min = "1";
    count.max = "16";
    count.required = true;
    pci.append(field("Desired free PCIe ports", count));
    reviewed(
      pci,
      "Review PCIe reservation",
      "Reserve PCIe ports",
      () => {
        if (!count.reportValidity())
          throw Error(t("Choose between 1 and 16 free PCIe ports."));
        return {
          kind: "pcie.prepare",
          vmId: vm.uuid,
          mode: "config",
          target: "",
          value: count.value,
        };
      },
      (p) => p.before.change,
      allowed,
      done,
    );
  } else pci.append(el("p", t("Stop a Q35 VM to reserve free PCIe ports.")));
  root.append(pci);
  const c = vm.capabilities["resource.prepare"];
  if (c?.available) {
    const prep = el("section"),
      cpu = input(String(vm.saved.maxVcpus), "number"),
      ram = input(String((vm.saved.hotplug?.limitKiB || 0) / 1024), "number");
    cpu.min = String(vm.saved.maxVcpus);
    cpu.max = "256";
    ram.min = "0";
    ram.step = "128";
    ram.max = String(Math.min(1048576, Math.max(vm.saved.maxMemoryKiB/1024,vm.hostMemoryMiB || 1048576)));
    prep.append(
      el("h4", t("Reserve hotplug capacity")),
      field("Maximum vCPUs at next start", cpu),
      capacityField("Memory ceiling",ram,"MiB"),
      el(
        "p",
        t(
          "Memory preparation reserves DIMM slots and one NUMA node. The VM stays stopped.",
        ),
      ),
    );
    reviewed(
      prep,
      "Review preparation",
      "Save preparation",
      () => {
        if (
          !cpu.reportValidity() ||
          !ram.reportValidity() ||
          !cpu.value ||
          !ram.value
        )
          throw Error(t("Enter valid CPU and memory values."));
        return {
          kind: "resource.prepare",
          vmId: vm.uuid,
          target: "",
          mode: "config",
          value: cpu.value,
          extra: ram.value,
        };
      },
      (p) => vm.name + " · " + p.before.change,
      allowed,
      done,
    );
    root.append(prep);
  } else if (vm.active && (!h.limitKiB || h.cpuReason || h.memoryReason))
    root.append(
      el("p", t("Shut down the VM to review additional capacity here.")),
    );
  if (!c?.available && !vm.active)
    root.append(el("p", t(c?.reason || "Resource inventory is unavailable.")));
  return root;
}
export function relocationView(
  vm: VM,
  target: string,
  allowed: boolean,
  done: (job: {id:string}) => Promise<void>,
) {
  const box = el("section", "", "avm-card");
  box.append(el("h3", t("Live disk relocation")));
  const disk = vm.active?.disks.find((d) => d.target === target);
  const saved = vm.saved.disks.find((d) => d.target === target);
  const reason =
    vm.state !== "running"
      ? "Start the VM to relocate this disk live."
      : !disk ||
          !saved ||
          saved.source !== disk.source ||
          saved.format !== disk.format
        ? "Relocation requires the same disk file in the active and saved configurations."
        : disk.readOnly ||
            disk.backing ||
            !disk.chainKnown ||
            !["raw", "qcow2"].includes(disk.format)
          ? "Relocation requires an independent writable RAW or QCOW2 disk with a verified chain."
          : "";
  if (!disk || reason) {
    box.append(el("p", t(reason), "avm-guidance avm-blocked"));
    return box;
  }
  const dir = input();
  dir.placeholder = "/mnt/pool/relocated";
  dir.required = true;
  box.append(
    browseField("Destination directory on a pool", dir),
    el(
      "p",
      t(
        "Choose an existing private directory. The VM keeps running during the copy. The original disk is retained after the switch.",
      ),
    ),
  );
  if (!allowed) box.append(el("p", t("VM changes are disabled in Settings")));
  reviewed(
    box,
    "Review live relocation",
    "Move reviewed disk",
    () => ({
      kind: "disk.relocate",
      vmId: vm.uuid,
      mode: "both",
      target,
      value: dir.value,
    }),
    (p) => {
      if (p.before.source !== disk.source || !p.before.destination)
        throw Error(t("Review does not match this operation."));
      return [
        vm.name,
        p.before.source + " → " + p.before.destination,
        "RAW",
        t("Required free bytes") + " · " + p.before.bytes,
      ].join(" · ");
    },
    allowed,
    done,
  );
  return box;
}
