// SPDX-License-Identifier: GPL-2.0-only
import { api } from "./api";
import { capacityField, capacityText } from "./capacity";
import { el, field, input, select } from "./dom";
import { t } from "./i18n";
import { browseField } from "./path-picker";
import { reviewed } from "./provisioning";
import type { VM, Settings, StorageController, Change } from "./types";

const titles: Record<string, string> = {
  "disk.create": "Create virtual disk",
  "disk.connect": "Connect existing disk to a controller",
  "media.add": "Add CD-ROM drive",
  "controller.add": "Add storage controller",
};
export function controllerName(c: StorageController) {
  const [bus, index] = c.id.split(":");
  return (
    bus.toUpperCase() +
    " " +
    t("Controller") +
    " " +
    index +
    (c.model ? " · " + c.model : "")
  );
}
export function portName(controller: string, pos: string) {
  if (!pos) return t("Address unavailable");
  if (controller.startsWith("pci:")) return "PCI" + " " + pos;
  const [bus, target, unit] = pos.split(":");
  if (controller.startsWith("usb:")) return t("Port") + " " + pos;
  if (controller.startsWith("sata:")) return t("Port") + " " + unit;
  if (controller.startsWith("ide:"))
    return (
      t("Channel") +
      " " +
      bus +
      " · " +
      (unit === "0" ? t("Master") : t("Slave"))
    );
  return (
    t("Bus") +
    " " +
    bus +
    " · " +
    t("Target") +
    " " +
    target +
    " · " +
    t("LUN") +
    " " +
    unit
  );
}
function populate(box: HTMLSelectElement, choices: [string, string][]) {
  const prev = box.value;
  box.replaceChildren(
    ...choices.map(([v, label]) => {
      const o = el("option", label);
      o.value = v;
      return o;
    }),
  );
  if (choices.some(([v]) => v === prev)) box.value = prev;
}
export function storageAddition(
  vm: VM,
  settings: Settings,
  kind: string,
  done: () => Promise<void>,
  preferredController?: string,
) {
  const panel = el("section", "", "avm-card"),
    optical = kind === "media.add",
    create = kind === "disk.create",
    addController = kind === "controller.add";
  const ctrl = select([]),
    port = select([]),
    target = select([]),
    mode = select([]),
    fmt = select(["qcow2", "raw"], undefined, false);
  const dir = input(),
    file = input(),
    size = input("32768", "number"),
    path = input(),
    capacity = el("p"),
    hint = el("p", "", "avm-guidance");
  const inventory = vm.saved.controllers || [];
  const choices = inventory.filter(
    (c) =>
      c.free?.length &&
      (c.bus === "pci"
        ? !optical && kind !== "disk.connect"
        : ["sata", "scsi", "ide"].includes(c.bus)),
  );
  panel.append(el("h3", t(titles[kind])));
  if (addController)
    populate(ctrl, [
      ["sata", "SATA (AHCI)"],
      ["scsi", "VirtIO SCSI"],
    ]);
  else
    populate(
      ctrl,
      choices.map((c) => [
        c.id,
        controllerName(c) + (c.bus === "pci" ? " · VirtIO block" : ""),
      ]),
    );
  if (create && vm.active) {
    const live = choices.find(
      (c) =>
        c.bus === "pci" &&
        c.free?.some((p) => vm.active?.diskHotplugSlots?.includes(p)),
    );
    if (live) ctrl.value = live.id;
  }
  if (preferredController && choices.some((c) => c.id === preferredController))
    ctrl.value = preferredController;
  function slot() {
    const c = choices.find((x) => x.id === ctrl.value);
    if (addController) {
      const used = new Set(inventory.map((c) => c.id));
      const next = Array.from({ length: 32 }, (_, i) => String(i)).find(
        (i) => !used.has(ctrl.value + ":" + i),
      );
      populate(target, next === undefined ? [] : [[next, next]]);
      populate(
        port,
        (vm.saved.diskSlots || []).map((x) => [x, x]),
      );
    } else {
      populate(
        port,
        (c?.free || []).map((x) => [x, portName(ctrl.value, x)]),
      );
      const prefix = c?.bus === "pci" ? "vd" : c?.bus === "ide" ? "hd" : "sd";
      const targets = vm.saved.storageTargets?.[prefix] || [];
      populate(
        target,
        targets.map((x) => [x, x]),
      );
      if (create && prefix === "vd" && vm.active && target.value === "vda") {
        const hot = targets.find((v) => vm.active?.diskTargets?.includes(v));
        if (hot) target.value = hot;
      }
    }
    modes();
  }
  function modes() {
    const live =
      create &&
      ctrl.value.startsWith("pci:") &&
      vm.state === "running" &&
      /^vd[b-z]$/.test(target.value) &&
      vm.active?.diskTargets?.includes(target.value) &&
      vm.active.diskHotplugSlots?.includes(port.value) &&
      vm.saved.diskHotplugSlots?.includes(port.value);
    const opts: [string, string][] = [
      ["config", t("Save for next full stop/start")],
    ];
    if (live) opts.unshift(["both", t("Apply live and save")]);
    populate(mode, opts);
    hint.textContent = live
      ? t("This PCI slot supports live VirtIO disk attachment.")
      : vm.active
        ? t("This device will appear after the next full stop/start.")
        : t("This device will be available at the next start.");
  }
  ctrl.onchange = slot;
  port.onchange = target.onchange = modes;
  slot();
  panel.append(
    field(addController ? "Controller type" : "Storage controller", ctrl),
    field(addController ? "Controller PCI address" : "Controller port", port),
    field(addController ? "Controller index" : "Disk target", target),
  );
  if (!optical && !addController) panel.append(field("Image format", fmt));
  let pools: Record<string, number> = {};
  function destination() {
    const pool = Object.keys(pools).find((p) => dir.value.startsWith(p + "/"));
    size.max = String(
      pool
        ? Math.max(0, Math.min(64 * 2 ** 20, pools[pool] - 16))
        : 64 * 2 ** 20,
    );
    capacity.textContent = pool
      ? t("Available on pool") + " · " + capacityText(pools[pool] * 2 ** 20)
      : t("Pool capacity is checked at review.");
  }
  if (create) {
    size.min = "1";
    size.step = "1";
    file.placeholder = "data.qcow2";
    fmt.onchange = () => {
      file.placeholder = fmt.value === "raw" ? "data.raw" : "data.qcow2";
    };
    panel.append(
      browseField("Image directory", dir),
      field("New filename", file),
      capacityField("Virtual disk capacity", size, "MiB"),
      capacity,
    );
    dir.addEventListener("input", destination);
    destination();
    void api("disk-pools")
      .then((p) => {
        pools = p || {};
        destination();
        panel.dispatchEvent(new Event("change"));
      })
      .catch(() => {});
  } else if (!addController) {
    panel.append(
      browseField(
        optical ? "ISO image (optional)" : "Image path",
        path,
        optical ? "iso" : "disk",
      ),
    );
    if (optical)
      panel.append(
        el("p", t("Leave the ISO field empty to add an empty drive.")),
      );
  }
  panel.append(field("Application mode", mode), hint);
  const build = (): Change => ({
    kind,
    vmId: vm.uuid,
    mode: mode.value,
    target: target.value,
    extra: addController ? port.value : ctrl.value + "/" + port.value,
    value: addController
      ? ctrl.value
      : create
        ? dir.value.replace(/\/$/, "") + "/" + file.value
        : path.value,
    ...(optical || addController ? {} : { format: fmt.value }),
    ...(create ? { capacityMiB: Number(size.value) } : {}),
  });
  reviewed(
    panel,
    "Review storage change",
    "Apply storage change",
    build,
    (p) =>
      [
        vm.name,
        t(titles[kind]),
        p.change.value || t("Empty drive"),
        p.change.capacityMiB
          ? capacityText(p.change.capacityMiB * 2 ** 20)
          : "",
        p.change.extra,
        p.change.target,
        t(
          p.change.mode === "both"
            ? "Apply live and save"
            : "Save for next full stop/start",
        ),
      ]
        .filter(Boolean)
        .join(" · "),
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
      if (!["shut off", "running"].includes(vm.state))
        return [t("The VM must be running or fully stopped.")];
      if (!ctrl.value || !port.value || !target.value)
        return [
          t(
            addController
              ? "No free guest PCI address is available."
              : "No compatible free port is available. Add a storage controller or free a port.",
          ),
        ];
      if (
        create &&
        (!dir.value.startsWith("/mnt/") ||
          !file.value ||
          file.value.includes("/") ||
          !file.value.match(
            fmt.value === "raw" ? /\.(raw|img)$/i : /\.qcow2$/i,
          ))
      )
        return [
          t(
            "Choose a pool directory and enter a new filename matching the image format.",
          ),
        ];
      if (create && (!size.value || !size.checkValidity()))
        return [t("Choose a capacity within the available pool space.")];
      if (kind === "disk.connect" && !path.value)
        return [t("Select an existing disk image.")];
      return [];
    },
    done,
  );
  return panel;
}
