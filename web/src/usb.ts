// SPDX-License-Identifier: GPL-2.0-only
import { el, field, select } from "./dom";
import { t } from "./i18n";
import { api } from "./api";
import { reviewed } from "./provisioning";
import { readWhileOpen } from "./live-read";
import type { VM, Settings } from "./types";
type Device = {
  port: string;
  id: string;
  name: string;
  blocked?: string;
  live?: string[];
  saved?: string[];
};
export function usbEditor(
  vm: VM,
  s: Settings,
  vms: VM[],
  done: () => Promise<void>,
) {
  const panel = el("section", "", "avm-card"),
    device = select([]),
    mode = select(
      vm.active ? ["live", "config"] : ["config"],
      undefined,
      false,
    ),
    state = el("p"),
    hint = el("p");
  for (const o of mode.options)
    o.textContent = t(
      o.value === "live" ? "Apply live" : "Save for next full stop/start",
    );
  let list: Device[] = [],
    error = t("Reading USB devices…");
  const current = () => list.find((d) => d.port === device.value);
  const owners = (d: Device) =>
    mode.value === "config" ? d.saved || [] : d.live || [];
  const kind = () =>
    current() && owners(current()!).includes(vm.uuid)
      ? "usb.detach"
      : "usb.attach";
  const refresh = () => {
    const d = current();
    state.textContent = d
      ? [
          t("Active") + " · " + names(d.live),
          t("Saved") + " · " + names(d.saved),
        ].join(" | ")
      : "";
    hint.textContent = d
      ? t(kind() === "usb.attach" ? "Attach USB device" : "Detach USB device")
      : "";
  };
  function names(ids?: string[]) {
    return (
      ids?.map((id) => vms.find((v) => v.uuid === id)?.name || id).join(", ") ||
      t("Unassigned")
    );
  }
  panel.append(
    el("h3", t("USB devices")),
    field("Host USB device", device),
    field("Application mode", mode),
    state,
    hint,
  );
  reviewed(
    panel,
    "Review USB assignment",
    "Apply USB assignment",
    () => ({
      vmId: vm.uuid,
      kind: kind(),
      mode: mode.value,
      value: current()!.id,
      target: device.value,
    }),
    (p) =>
      [
        vm.name,
        p.before.device,
        p.change.value,
        t(
          p.change.kind === "usb.detach"
            ? "Detach USB device"
            : "Attach USB device",
        ),
        mode.selectedOptions[0].text,
      ].join(" · "),
    () => {
      if (error) return [error];
      const d = current();
      if (!d) return [t("No host USB devices are available.")];
      if (!s.enabled || !s.allowChanges || !s.stateDirectory)
        return [
          t(
            "Enable experimental VM changes and select an operation state directory in Settings.",
          ),
        ];
      if (d.blocked) return [t(d.blocked)];
      const other = [...(d.live || []), ...(d.saved || [])].find(
        (id) => id !== vm.uuid,
      );
      return other
        ? [t("Another VM uses this USB device.") + " " + names([other])]
        : [];
    },
    done,
  );
  device.onchange = mode.onchange = refresh;
  let previous = "";
  readWhileOpen(
    panel,
    async () => {
      try {
        const result: Device[] = await api("usb");
        if (!panel.isConnected) return;
        if (JSON.stringify(result) === previous && !error) return;
        previous = JSON.stringify(result);
        list = result;
        error = "";
        const keep = device.value;
        device.replaceChildren(
          ...list.map((d) => {
            const o = el("option", d.name + " · " + d.id + " · " + d.port);
            o.value = d.port;
            return o;
          }),
        );
        if (list.some((d) => d.port === keep)) device.value = keep;
      } catch (e) {
        error = (e as Error).message;
        list = [];
        device.replaceChildren();
      }
      refresh();
      panel.dispatchEvent(new Event("change"));
    },
    s.monitoring ? 60000 : 0,
  );
  return panel;
}
