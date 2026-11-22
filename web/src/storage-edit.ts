// SPDX-License-Identifier: GPL-2.0-only
import { api } from "./api";
import { el, field, select, button } from "./dom";
import { t } from "./i18n";
import { reviewed } from "./provisioning";
import { controllerName, portName } from "./storage-add";
import type { VM, Settings, Change } from "./types";

export function storageEdit(
  vm: VM,
  settings: Settings,
  target: string,
  initial: string,
  done: (job: {id:string}) => Promise<void>,
) {
  const panel = el("section", "", "avm-card");
  const disk = vm.saved.disks.find((d) => d.target === target);
  const optical = vm.saved.optical?.find((d) => d.target === target);
  const isDisk = initial === "disk.disconnect";
  const exists = isDisk
    ? !!disk
    : initial === "media.remove"
      ? !!optical
      : vm.saved.controllers?.some((c) => c.id === target);
  const titles: Record<string, string> = {
    "disk.disconnect": "Disconnect disk",
    "disk.replug": "Move to another controller or port",
    "media.remove": "Remove CD-ROM drive",
    "controller.remove": "Remove empty controller",
  };
  panel.append(el("h3", t(isDisk ? "Disk connection" : titles[initial])));
  if (!exists) {
    panel.append(
      el("p", t("This device is absent from the saved configuration.")),
    );
    return panel;
  }
  const action = select(
    isDisk ? [initial, "disk.replug"] : [initial],
    initial,
    false,
  );
  for (const o of action.options) o.textContent = t(titles[o.value]);
  if (isDisk) panel.append(field("Action", action));
  const dest = select([]);
  const destinations = field("Destination port", dest);
  for (const c of vm.saved.controllers || []) {
    if (c.bus !== "sata" && c.bus !== "scsi") continue;
    for (const port of c.free || []) {
      const option = el(
        "option",
        controllerName(c) + " · " + portName(c.id, port),
      );
      option.value = c.id + "/" + port;
      dest.append(option);
    }
  }
  if (isDisk) panel.append(destinations);
  const hint = el("p"),
    retry = button("Check again", () => check());
  panel.append(hint, retry);
  const change = (): Change => ({
    vmId: vm.uuid,
    kind: action.value,
    mode: "config",
    target,
    value: isDisk
      ? disk!.source
      : initial === "media.remove"
        ? optical!.source
        : "",
    ...(isDisk ? { format: disk!.format } : {}),
    ...(action.value === "disk.replug" ? { extra: dest.value } : {}),
  });
  let generation = 0,
    reason = t("Checking storage configuration…");
  const check = async () => {
    const seq = ++generation,
      moving = action.value === "disk.replug";
    destinations.hidden = !moving;
    retry.hidden = true;
    hint.textContent = [
      t(
        isDisk
          ? "The disk image and its data are retained."
          : initial === "media.remove"
            ? "The ISO file is retained."
            : "Only an empty removable controller can be removed.",
      ),
      t(
        vm.active
          ? "Save for next full stop/start"
          : "Applies to the stopped VM.",
      ),
    ].join(" ");
    reason =
      !settings.enabled || !settings.allowChanges || !settings.stateDirectory
        ? t(
            "Enable experimental VM changes and select an operation state directory in Settings.",
          )
        : moving && vm.active
          ? t(
              "Fully stop the VM before moving a disk to another controller or port.",
            )
          : moving && !dest.value
            ? t(
                "No compatible free port is available. Add a storage controller or free a port.",
              )
            : "";
    const blocked = !!reason;
    if (!blocked) reason = t("Checking storage configuration…");
    panel.dispatchEvent(new Event("change"));
    if (blocked || !panel.isConnected) return;
    const ch = change();
    try {
      const result = await api("disk-device", ch);
      if (seq !== generation || !panel.isConnected) return;
      if (
        typeof result.available !== "boolean" ||
        !result.change ||
        Object.entries(ch).some(([k, v]) => (result.change[k] ?? "") !== v)
      )
        throw Error(t("Refresh VM inventory and check the disk again."));
      reason = result.available
        ? ""
        : t(result.reason || "Disk eligibility could not be verified.");
    } catch (e) {
      if (seq !== generation || !panel.isConnected) return;
      reason = (e as Error).message;
      retry.hidden = false;
    }
    panel.dispatchEvent(new Event("change"));
  };
  action.onchange = dest.onchange = check;
  reviewed(
    panel,
    "Review storage change",
    () => titles[action.value],
    change,
    (p) =>
      [
        vm.name,
        t(titles[p.change.kind]),
        target,
        p.change.value,
        p.before.from,
        p.change.extra,
        hint.textContent,
      ]
        .filter(Boolean)
        .join(" · "),
    () => (reason ? [reason] : []),
    done,
  );
  queueMicrotask(check);
  return panel;
}
