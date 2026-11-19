// SPDX-License-Identifier: GPL-2.0-only
import { el, button, field, input, select } from "./dom";
import { reviewed } from "./provisioning";
import { t } from "./i18n";
import type { VM, Definition, HostHardware } from "./types";

function table(headers: string[], rows: string[][]) {
  const result = el("table", "", "avm-table");
  const head = el("thead"),
    row = el("tr"),
    body = el("tbody");
  for (const title of headers) row.append(el("th", t(title)));
  head.append(row);
  result.append(head, body);
  for (const values of rows) {
    const row = el("tr");
    for (const value of values) row.append(el("td", value));
    body.append(row);
  }
  return result;
}
function section(title: string) {
  const result = el("section", "", "avm-card");
  result.append(el("h3", t(title)));
  return result;
}
function value(
  d: Definition | undefined,
  getter: (d: Definition) => string | number | undefined,
) {
  return d ? String(getter(d) ?? "—") : "—";
}
export function hardwareView(
  vm: VM,
  inventory: VM[],
  host: HostHardware | undefined,
) {
  const cpu = section("CPU configuration");
  const fields: [string, (d: Definition) => string | number | undefined][] = [
    ["CPU mode", (d) => d.cpuMode],
    ["CPU model", (d) => d.cpuModel],
    ["Maximum virtual CPUs", (d) => d.maxVcpus],
    ["CPU quota in microseconds", (d) => d.cpuQuota ?? t("Not explicitly set")],
    [
      "CPU period in microseconds",
      (d) => d.cpuPeriod ?? t("Not explicitly set"),
    ],
    ["Sockets", (d) => d.topology?.sockets],
    ["Dies per socket", (d) => (d.topology ? d.topology.dies || 1 : undefined)],
    [
      "Clusters per die",
      (d) => (d.topology ? d.topology.clusters || 1 : undefined),
    ],
    ["Cores per cluster", (d) => d.topology?.cores],
    ["Threads per core", (d) => d.topology?.threads],
    ["Default CPU set", (d) => d.cpuSet || t("Not explicitly set")],
    ["Emulator CPU set", (d) => d.emulatorPin || t("Not explicitly set")],
  ];
  cpu.append(
    table(
      ["Setting", "Active", "Saved"],
      fields.map(([label, read]) => [
        t(label),
        value(vm.active, read),
        value(vm.saved, read),
      ]),
    ),
  );
  for (const [title, key] of [
    ["Virtual CPU pinning", "vcpuPins"],
    ["I/O thread pinning", "ioThreadPins"],
  ] as const) {
    cpu.append(el("h4", t(title)));
    const ids = [
      ...new Set(
        [...(vm.active?.[key] || []), ...(vm.saved[key] || [])].map(
          (p) => p.id,
        ),
      ),
    ].sort((a, b) => a - b);
    if (!ids.length) cpu.append(el("p", t("No explicit pinning entries.")));
    else
      cpu.append(
        table(
          ["Index", "Active", "Saved"],
          ids.map((id) => [
            String(id),
            value(vm.active, (d) => d[key]?.find((p) => p.id === id)?.cpuSet),
            value(vm.saved, (d) => d[key]?.find((p) => p.id === id)?.cpuSet),
          ]),
        ),
      );
  }

  const local = section("Host hardware");
  if (host) {
    local.append(
      el("p", t("Observed at") + ": " + new Date(host.at).toLocaleString()),
    );
    for (const warning of host.warnings)
      local.append(el("p", t(warning), "avm-error"));
    if (host.cpus.length)
      local.append(
        table(
          ["Host CPU", "Online", "Socket", "Core", "Thread siblings"],
          host.cpus.map((c) => [
            String(c.id),
            c.online === null ? t("unavailable") : t(c.online ? "Yes" : "No"),
            String(c.socket ?? "—"),
            String(c.core ?? "—"),
            c.siblings || "—",
          ]),
        ),
      );
  }

  const pci = section("PCI assignments");
  pci.append(
    el(
      "p",
      t(
        "Active and saved assignments are snapshots. Refresh VM inventory before making changes.",
      ),
    ),
  );
  if (
    inventory.some(
      (v) =>
        v.error ||
        [...(v.active?.pciDevices || []), ...(v.saved?.pciDevices || [])].some(
          (p) => !p.address,
        ),
    )
  )
    pci.append(
      el(
        "p",
        t(
          "Some VM assignments are unavailable. Conflict checks are incomplete.",
        ),
        "avm-error",
      ),
    );
  const addresses = [
    ...new Set(
      [...(vm.active?.pciDevices || []), ...(vm.saved.pciDevices || [])].map(
        (p) => p.address,
      ),
    ),
  ];
  if (!addresses.length)
    pci.append(
      el("p", t("No PCI passthrough devices in the loaded definitions.")),
    );
  for (const address of addresses) {
    const device = host?.pci.find((p) => p.address === address);
    const members =
      device?.group != null
        ? host!.pci.filter((p) => p.group === device.group)
        : [];
    const relevant = new Set([address, ...members.map((p) => p.address)]);
    const node = el("div", "", "avm-pci-device");
    node.append(el("h4", address || t("PCI address unavailable")));
    const active = vm.active?.pciDevices?.some((p) => p.address === address),
      saved = vm.saved.pciDevices?.some((p) => p.address === address);
    node.append(
      table(
        ["Active", "Saved", "Driver", "IOMMU group"],
        [
          [
            vm.active ? t(active ? "Present" : "Absent") : "—",
            t(saved ? "Present" : "Absent"),
            device?.driver || t("unavailable"),
            String(device?.group ?? t("unavailable")),
          ],
        ],
      ),
    );
    if (!address)
      node.append(
        el(
          "p",
          t("Conflict checks are unavailable for this assignment."),
          "avm-error",
        ),
      );
    if (device?.group == null)
      node.append(
        el(
          "p",
          t(
            "IOMMU group checks require available host hardware and group information.",
          ),
        ),
      );
    if (host && !device && address)
      node.append(
        el(
          "p",
          t("Assigned device is absent from the host inventory."),
          "avm-error",
        ),
      );
    if (device)
      node.append(
        el(
          "p",
          `${t("Vendor / device")}: ${device.vendor} / ${device.device} · ${t("PCI class")}: ${device.class}`,
        ),
      );
    if (members.length) {
      node.append(el("h4", t("Group members")));
      node.append(
        table(
          ["PCI address", "Driver"],
          members.map((p) => [p.address, p.driver || t("unavailable")]),
        ),
      );
    }
    const checks: string[][] = [];
    for (const other of inventory) {
      if (other.uuid === vm.uuid || !address) continue;
      for (const [scope, definition] of [
        ["Active assignment in another VM", other.active],
        ["Saved assignment in another VM", other.saved],
      ] as const) {
        const matches = (definition?.pciDevices || []).filter(
          (p) => p.address && relevant.has(p.address),
        );
        if (matches.length)
          checks.push([
            t(scope),
            other.name,
            matches.map((p) => p.address).join(", "),
          ]);
      }
    }
    if (checks.length)
      node.append(
        table(["Potential overlap", "Virtual machine", "PCI address"], checks),
      );
    else if (address)
      node.append(
        el("p", t("No overlap found among the available assignments.")),
      );
    pci.append(node);
  }
  pci.append(
    el(
      "p",
      t(
        "USB, mediated devices and dynamically allocated PCI devices need separate inspection.",
      ),
    ),
  );
  return { cpu, local, pci };
}
// Static backend warnings share the native frontend catalog.
export const hardwareMessages = [
  "CPU inventory is unavailable.",
  "Some CPU topology details are unavailable.",
  "PCI inventory is unavailable.",
  "Some PCI device details are unavailable.",
];

export function gpuGroups(
  vm: VM,
  vms: VM[],
  host: HostHardware,
  allowed: boolean,
  done: () => Promise<void>,
) {
  const card = section("GPU passthrough groups");
  const groups = new Set(
    host.pci
      .filter((p) => p.class.startsWith("0x03") && p.group != null)
      .map((p) => p.group),
  );
  if (!groups.size)
    card.append(el("p", t("No GPU with a known IOMMU group was found.")));
  for (const group of groups) {
    const members = host.pci.filter((p) => p.group === group);
    const ids = members.map((p) => p.address).sort();
    const assigned = ids.filter((id) =>
      vm.saved.pciDevices?.some((p) => p.address === id),
    );
    const mode = assigned.length ? "detach" : "attach";
    const panel = el("fieldset");
    panel.append(
      el("legend", t("IOMMU group") + " " + group),
      el("p", ids.join(", ")),
    );
    const reasons = () => {
      if (!allowed)
        return [t("Enable experimental VM changes in Settings first.")];
      if (vm.state !== "shut off")
        return [t("Fully stop the VM before changing PCI assignments.")];
      if (members.some((p) => p.driver !== "vfio-pci"))
        return [
          t(
            "Bind each group member to vfio-pci in Unraid before assigning it.",
          ),
        ];
      if (members.some((p) => !/^0x(03|0403)/.test(p.class)))
        return [
          t(
            "This group contains a device other than a GPU or its audio function.",
          ),
        ];
      if (assigned.length && assigned.length !== ids.length)
        return [
          t("The group is partially assigned or its assignment changed."),
        ];
      const owner = vms.find(
        (v) =>
          v.uuid !== vm.uuid &&
          [...(v.saved.pciDevices || []), ...(v.active?.pciDevices || [])].some(
            (p) => ids.includes(p.address),
          ),
      );
      if (owner) return [t("Assigned") + " · " + owner.name];
      return [];
    };
    reviewed(
      panel,
      mode === "attach" ? "Review GPU assignment" : "Review GPU removal",
      mode === "attach" ? "Assign GPU group" : "Remove GPU group",
      () => ({
        kind: "pci.group",
        mode: "config",
        vmId: vm.uuid,
        target: ids.join(","),
        value: mode,
      }),
      () =>
        vm.name +
        " · " +
        ids.join(", ") +
        " · " +
        t("Save for next full stop/start"),
      reasons,
      done,
    );
    card.append(panel);
  }
  return card;
}

export function preparePlatform(
  vm: VM,
  allowed: boolean,
  done: () => Promise<void>,
) {
  const card = section("Prepare firmware or TPM");
  const profile = select(["uefi", "tpm-crb", "tpm-tis"], undefined, false);
  const labels: Record<string, string> = {
    uefi: "UEFI without Secure Boot",
    "tpm-crb": "Software TPM 2.0 (CRB)",
    "tpm-tis": "Software TPM 2.0 (TIS)",
  };
  for (const o of profile.options) o.textContent = t(labels[o.value]);
  card.append(
    field("Platform profile", profile),
    el(
      "p",
      t(
        "Before switching from BIOS to UEFI, take a stopped backup and prepare an EFI bootloader in the guest. Keep the BitLocker recovery key available for platform changes.",
      ),
    ),
  );
  reviewed(
    card,
    "Review platform preparation",
    "Save platform profile",
    () => ({
      kind: "platform.prepare",
      vmId: vm.uuid,
      target: "",
      value: profile.value,
      mode: "config",
    }),
    () =>
      vm.name +
      " · " +
      t(labels[profile.value]) +
      " · " +
      t("Save for next full stop/start"),
    () =>
      !allowed
        ? [t("Enable experimental VM changes in Settings first.")]
        : vm.state !== "shut off"
          ? [t("Fully stop the VM before preparing firmware or a TPM.")]
          : vm.saved.tpm
            ? [
                t(
                  "This VM already has a TPM. Its existing identity is protected.",
                ),
              ]
            : profile.value === "uefi" &&
                (vm.saved.firmware === "efi" || vm.saved.nvram)
              ? [t("This VM already uses EFI firmware.")]
              : [],
    done,
  );
  return card;
}

export function numaLayout(
  vm: VM,
  allowed: boolean,
  done: () => Promise<void>,
) {
  const card = section("Guest NUMA topology");
  const draft = structuredClone(vm.saved.numaCells || []),
    rows = el("div");
  const reason = vm.saved.numaReason;
  card.append(
    el(
      "p",
      t(
        "Assign each virtual CPU once and divide the configured memory between the cells. Removing all cells restores a flat guest topology.",
      ),
    ),
    rows,
  );
  function redraw() {
    rows.replaceChildren();
    draft.forEach((cell, i) => {
      const row = el("fieldset"),
        cpus = input(cell.cpus),
        memory = input(String(cell.memoryMiB), "number");
      cpus.oninput = () => (cell.cpus = cpus.value);
      memory.min = "1";
      memory.step = "1";
      memory.oninput = () => (cell.memoryMiB = memory.valueAsNumber);
      row.append(
        el("legend", t("Guest NUMA cell") + " " + i),
        field("Virtual CPU IDs", cpus),
        field("Memory (MiB)", memory),
        button("Remove cell", () => {
          draft.splice(i, 1);
          redraw();
          card.dispatchEvent(new Event("change"));
        }),
      );
      rows.append(row);
    });
  }
  redraw();
  const add = button("Add cell", () => {
    if (draft.length < 16) {
      draft.push({
        cpus: draft.length
          ? ""
          : vm.saved.maxVcpus === 1
            ? "0"
            : "0-" + (vm.saved.maxVcpus - 1),
        memoryMiB: draft.length ? 1 : vm.saved.maxMemoryKiB / 1024,
      });
      redraw();
      card.dispatchEvent(new Event("change"));
    }
  });
  add.disabled = !!reason;
  card.append(add);
  reviewed(
    card,
    "Review guest NUMA topology",
    "Save guest NUMA topology",
    () => ({
      kind: "numa.layout",
      vmId: vm.uuid,
      mode: "config",
      target: "",
      value: JSON.stringify(draft),
    }),
    () =>
      vm.name +
      " · " +
      (draft.length
        ? draft
            .map(
              (c, i) => i + " · vCPU " + c.cpus + " · " + c.memoryMiB + " MiB",
            )
            .join(" / ")
        : t("Flat topology")),
    () =>
      !allowed
        ? [t("Enable experimental VM changes in Settings first.")]
        : vm.state !== "shut off"
          ? [t("Stop the VM before changing this hardware section.")]
          : reason
            ? [t(reason)]
            : JSON.stringify(draft) === JSON.stringify(vm.saved.numaCells || [])
              ? [t("No change to save.")]
              : [],
    done,
  );
  return card;
}
