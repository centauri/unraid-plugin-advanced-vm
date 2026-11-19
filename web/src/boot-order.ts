// SPDX-License-Identifier: GPL-2.0-only
import { el, field, select } from "./dom";
import { t } from "./i18n";
import { reviewed } from "./provisioning";
import type { VM, Settings } from "./types";
export function bootEditor(vm: VM, s: Settings, done: () => Promise<void>) {
  const panel = el("section"),
    choice = select(vm.saved.bootChoices || [], vm.saved.bootOrder?.[0], false);
  const label = (v: string) =>
    ({
      hd: t("Hard disk"),
      cdrom: t("Optical drive"),
      fd: t("Floppy drive"),
      network: t("Network boot"),
    })[v] || v;
  for (const o of choice.options) o.textContent = label(o.value);
  panel.append(
    el("h4", t("Boot order")),
    el("p", (vm.saved.bootOrder || []).map(label).join(" → ")),
    field("Boot first from", choice),
    el(
      "p",
      t(
        "Other boot entries keep their relative order. The change takes effect at the next full start.",
      ),
    ),
  );
  reviewed(
    panel,
    "Review boot order",
    "Save boot order",
    () => ({
      kind: "boot.first",
      vmId: vm.uuid,
      mode: "config",
      target: "",
      value: choice.value,
    }),
    (p) => vm.name + " · " + p.before.change,
    () =>
      !s.enabled || !s.allowChanges || !s.stateDirectory
        ? [
            t(
              "Enable experimental VM changes and select an operation state directory in Settings.",
            ),
          ]
        : vm.saved.bootReason
          ? [t(vm.saved.bootReason)]
          : !choice.value || choice.value === vm.saved.bootOrder?.[0]
            ? [t("Choose a different available boot device.")]
            : [],
    done,
  );
  return panel;
}
