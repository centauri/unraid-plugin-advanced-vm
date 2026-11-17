// SPDX-License-Identifier: GPL-2.0-only
import { el, field, input, select } from "./dom";
import { t } from "./i18n";
import { api } from "./api";
import { readWhileOpen } from "./live-read";
import { reviewed } from "./provisioning";
import { capacityField } from "./capacity";
import { browseField } from "./path-picker";
import type { Settings, VM, Networks } from "./types";
export function installationWizard(
  s: Settings,
  vms: VM[],
  done: () => Promise<void>,
) {
  const card = el("section", "", "avm-card"),
    guest = select(["linux", "windows10", "windows11"], "linux", false),
    name = input(),
    iso = input(),
    cpu = input("2", "number"),
    ram = input("2048", "number"),
    size = input("32768", "number"),
    bridge = select([""], "", false),
    firmware = select(["bios", "uefi", "uefi-tpm"], "bios", false),
    format = select(["qcow2", "raw"], "qcow2", false),
    boot = select(["iso", "disk"], "iso", false);
  cpu.min = "1";
  cpu.max = "256";
  ram.min = "128";
  if (vms[0]?.hostMemoryMiB) ram.max = String(vms[0].hostMemoryMiB);
  size.min = "32";
  size.max = String(16 * 1024 * 1024);
  name.maxLength = 80;
  ["Linux", "Windows 10", "Windows 11"].forEach((label, index) => guest.options[index].text = label);
  const memoryField = el("div"), diskField = el("div");
  function showCapacities() {
    memoryField.replaceChildren(capacityField("Startup memory", ram, "MiB"));
    diskField.replaceChildren(capacityField("System disk size", size, "MiB"));
  }
  showCapacities();
  guest.onchange = () => {
    ram.value = guest.value === "windows11" ? "4096" : "2048";
    size.value = guest.value === "windows11" ? "65536" : "32768";
    showCapacities();
    firmware.value = guest.value === "windows11" ? "uefi-tpm" : guest.value === "windows10" ? "uefi" : "bios";
  };
  bridge.options[0].text = t("Disconnected");
  ["BIOS", "UEFI", "UEFI with software TPM"].forEach(
    (v, i) => (firmware.options[i].text = t(v)),
  );
  boot.options[0].text = t("Installation media");
  boot.options[1].text = t("System disk");
  const media = el("fieldset"),
    hardware = el("fieldset");
  media.append(
    el("legend", t("Installation media")),
    field("New VM name", name),
    field("Guest type", guest),
    browseField("Installer ISO", iso, "iso"),
    field("Firmware", firmware),
    field("Boot first from", boot),
  );
  hardware.append(
    el("legend", t("VM hardware")),
    field("Virtual CPUs", cpu),
    memoryField, diskField,
    field("Disk format", format),
    field("Network bridge", bridge),
  );
  const native = el("a", t("Open the Unraid VM wizard"));
  native.href = "/VMs/AddVM";
  card.append(
    el("h3", t("Create VM from installation media")),
    media,
    hardware,
    el(
      "p",
      t(
        "The VM is created stopped. Review the destination, then start the VM to boot the installer.",
      ),
    ),
    native,
  );
  const networkStatus = el("div");
  hardware.append(networkStatus);
  readWhileOpen(networkStatus, async () => {
    networkStatus.replaceChildren();
    const networks: Networks = await api("networks");
    if (!bridge.isConnected) return;
    for (const n of networks.interfaces.filter((n) => n.bridge)) {
      const o = el("option", n.name);
      o.value = n.name;
      bridge.append(o);
    }
  });
  reviewed(
    card,
    "Review new VM",
    "Create VM",
    () => ({
      kind: "vm.create",
      vmId: "",
      mode: "install",
      target: iso.value,
      value: name.value,
      format: format.value,
      capacityMiB: Number(size.value),
      extra: JSON.stringify({
        guest: guest.value,
        cpus: Number(cpu.value),
        memoryMiB: Number(ram.value),
        firmware: firmware.value,
        bridge: bridge.value,
        boot: boot.value,
      }),
    }),
    (p) =>
      [
        p.change.value,
        p.before.newVM,
        p.before.systemDisk,
        p.change.target,
        guest.selectedOptions[0].text,
        firmware.selectedOptions[0].text,
        ram.value + " MiB",
        cpu.value + " vCPU",
        bridge.selectedOptions[0].text,
      ].join(" · "),
    () => {
      if (
        !s.enabled ||
        !s.allowChanges ||
        !s.stateDirectory ||
        !s.instanceDirectory
      )
        return [
          t(
            "Enable VM changes and select operation state and provisioned VM directories in Settings.",
          ),
        ];
      if (
        !/^[a-zA-Z0-9][a-zA-Z0-9 ._-]{0,79}$/.test(name.value) ||
        name.value.trim() !== name.value ||
        vms.some((v) => v.name === name.value)
      )
        return [t("Choose a new VM name.")];
      if (!iso.value.toLowerCase().endsWith(".iso"))
        return [t("Choose an installer ISO on a mounted pool.")];
      if ([size, ram, cpu].some((n) => !n.value || !n.checkValidity()))
        return [t("Select valid CPU, memory and disk sizes.")];
      return [];
    },
    done,
  );
  return card;
}
