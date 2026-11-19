// SPDX-License-Identifier: GPL-2.0-only
import { el, field, input } from "./dom";
import { t } from "./i18n";
import { reviewed } from "./provisioning";
import type { VM, Settings } from "./types";

export function cloneEditor(
  vm: VM,
  settings: Settings,
  done: (j: { id: string }) => Promise<void>,
) {
  const box = el("details", "", "avm-card"),
    name = input();
  box.append(
    el("summary", t("Clone this VM")),
    el(
      "p",
      t(
        "Create an independent full copy of this stopped VM. The clone receives a new UUID and new MAC addresses. Its network links start disconnected.",
      ),
    ),
    field("New VM name", name),
  );
  reviewed(
    box,
    "Review clone",
    "Create full clone",
    () => ({
      kind: "vm.clone",
      vmId: vm.uuid,
      mode: "offline-full",
      value: name.value,
      target: "",
    }),
    (p) =>
      [vm.name, name.value, p.before.newVM, p.before.directory].join(" · "),
    () => {
      if (
        !settings.enabled ||
        !settings.allowChanges ||
        !settings.stateDirectory
      )
        return [
          t(
            "Enable experimental VM changes and select an operation state directory in Settings.",
          ),
        ];
      if (vm.state !== "shut off")
        return [t("Fully stop the source VM before cloning.")];
      if (vm.saved.tpm || vm.saved.nvram)
        return [
          t(
            "Cloning requires a BIOS guest without firmware variables or TPM state.",
          ),
        ];
      if (!settings.instanceDirectory)
        return [t("Choose a provisioned VM directory in Settings.")];
      if (
        name.value === vm.name ||
        !/^[a-zA-Z0-9][a-zA-Z0-9 ._-]{0,79}$/.test(name.value) ||
        name.value.trim() !== name.value
      )
        return [t("Choose a new VM name.")];
      return [];
    },
    done,
  );
  return box;
}
