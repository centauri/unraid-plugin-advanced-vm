import {diskEditors, diskSources} from "./disk-workspace";
import {componentFacts, componentSettings} from "./component-settings";
import {hardwareEditors} from "./hardware-editor";
// SPDX-License-Identifier: GPL-2.0-only
import { el, field } from "./dom";
import { t } from "./i18n";
import { comparison, operationEditor } from "./operations";
import { sectionMenu, type Section } from "./sections";
import { storageAddition, controllerName, portName } from "./storage-add";
import { capacityText } from "./capacity";
import { storageEdit } from "./storage-edit";
import { diskEditor } from "./storage";
import { networkSourceEditor } from "./saved-hardware";
import { networkEditor } from "./network";
import { relocationView } from "./expansion";
import { opticalMedia } from "./media";
import type {
  VM,
  Settings,
  Disk,
  NIC,
  Bandwidth,
  Job,
  Definition,
  OtherStorage,
} from "./types";

type Optical = NonNullable<Definition["optical"]>[number];
type Source = Disk | NIC | Optical | OtherStorage;

function bandwidth(value?: Bandwidth) {
  return value
    ? [value.average, value.peak, value.burst, value.floor].join(" / ")
    : t("Not explicitly set");
}

function detailRows<D extends Source>(
  active: D | undefined,
  saved: D | undefined,
  running: boolean,
  fields: [string, (d: D) => string | undefined][],
) {
  const read = (d: D | undefined, getter: (d: D) => string | undefined) =>
    d ? getter(d) || t("Not explicitly set") : t("Absent");
  return comparison(
    fields.map(([name, getter]) => [
      name,
      running ? read(active, getter) : "—",
      read(saved, getter),
    ]),
  );
}

export function deviceWorkspace(
  vm: VM,
  area: "Storage" | "Network",
  settings: Settings,
  run: (f: () => Promise<void>) => Promise<void>,
  submitted: () => Promise<void>,
  showSnapshots: () => void,
  selected: string,
  remember: (value: string) => void,
  refreshMedia: () => Promise<void>,
  showMediaTask: (id: string) => void,
  currentDevice: (vm: VM, key: string) => boolean,
  diskFromPool: (key: string) => boolean,
  acceptDisk: (vm: VM, key: string, job: Job) => boolean,
  rememberVM: (fresh: VM) => void,
) {
  let updateHeading: (() => void) | undefined;
  function adapterUpdated(fresh: VM) {
    vm = fresh;
    rememberVM(fresh);
    updateHeading?.();
  }
  const enabled = settings.allowChanges;
  let deviceMenu: HTMLElement | null;
  const sections: Section[] = [];
  const operation = (kind: string, id: string) =>
    operationEditor(vm, [kind], enabled, run, submitted, showSnapshots, id);
  function devices<D extends Source>(
    kind: "disk" | "optical" | "nic" | "other",
    active: () => D[],
    saved: () => D[],
    identify: (d: D) => string,
    summary: (d: D) => string,
    description: (d: D) => string,
    fields: [string, (d: D) => string | undefined][],
    actions: (id: string) => HTMLElement[],
  ) {
    const identity = (record: D) => kind === "nic" ? identify(record).toLowerCase() : identify(record);
    const keys = new Set([...active(), ...saved()].map(identity));
    for (const id of keys) {
      function records() {
        return [active().filter(d => identity(d) === id), saved().filter(d => identity(d) === id)];
      }
      const [live, config] = records();
      const a = live[0],
        s = config[0],
        current = a || s;
      const scope = !s
        ? t("Active only")
        : vm.active && !a
          ? t("Saved only")
          : "";
      const title = id || t("Unknown device");
      sections.push({
        key: kind + ":" + id,
        title,
        icon:
          kind === "nic"
            ? "exchange"
            : kind === "optical"
              ? "circle-o"
              : "hdd-o",
        detail: [summary(current), scope].filter(Boolean).join(" · "),
        open: () => {
          const [live, config] = records();
          const a = live[0], s = config[0], current = a || s;
          if (!current || !currentDevice(vm, kind + ":" + id)) return el("p", t("This device is no longer available. Select another device."));
          const panel = el("div", "", "avm-device-panel");
          const header = el("section", "", "avm-card avm-device-heading");
          header.append(el("h3", title));
          const line = kind === "nic" ? "" : description(current);
          if (line || scope)
            header.append(el("p", [line, scope].filter(Boolean).join(" · "), "avm-device-description"));
          function facts(device: D) {
            if (kind === "nic") {
              const nic = device as NIC;
              return componentFacts([["Network backend",nic.bridge || nic.hostDevice || nic.network || nic.type],
                ["Model",nic.model],["Link state",nic.link ? t(nic.link) : undefined],
                ["Access VLAN",nic.bridgePort?.vlan?.toString()]]);
            }
            const disk = device as Disk;
            return componentFacts([["Format",disk.format?.toUpperCase()],["Bus",disk.bus],
              ["Capacity",disk.capacity ? capacityText(disk.capacity) : undefined]]);
          }
          const summaryFacts = facts(current);
          header.append(summaryFacts);
          const details = el("details");
          details.append(
            el("summary", t("Active and saved configuration")),
            detailRows(a, s, !!vm.active, fields),
          );
          if (kind === "nic")
            details.append(
              el(
                "p",
                t(
                  "Bandwidth values: average / peak / burst / floor. Rates are KiB/s. Burst is KiB.",
                ),
              ),
            );
          if (kind === "nic" || kind === "disk") {
            updateHeading = () => {
              if (!header.isConnected) return;
              const [live, saved] = records();
              const observed = live[0] || saved[0];
              if (!observed) return;
              const text = [kind === "nic" ? "" : description(observed), scope].filter(Boolean).join(" · ");
              const line = header.querySelector(".avm-device-description");
              if (line) line.textContent = text;
              summaryFacts.replaceChildren(...Array.from(facts(observed).children));
              const table = details.querySelector("table");
              table?.replaceWith(detailRows(live[0], saved[0], !!vm.active, fields));
              if (kind === "disk") return;
              const key = "nic:" + id;
              const label = [summary(observed), scope].filter(Boolean).join(" · ");
              const item = deviceMenu?.querySelector<HTMLElement>('[data-section-key="' + CSS.escape(key) + '"] small');
              if (item) item.textContent = label;
              const option = deviceMenu?.querySelector<HTMLOptionElement>('option[value="' + CSS.escape(key) + '"]');
              if (option) option.textContent = [title, label].filter(Boolean).join(" · ");
            };
          }
          header.append(details);
          panel.append(header);
          if (!id || live.length > 1 || config.length > 1) {
            header.append(
              el(
                "p",
                t(
                  "The device identity is missing or duplicated. Review the VM definition to identify the device.",
                ),
                "avm-guidance avm-blocked",
              ),
            );
            return panel;
          }
          if (kind === "disk") {
            if (diskFromPool("disk:" + id) && diskSources(vm, id).length > 1) {
              details.open = true;
              panel.append(el("p", t("The active and saved disk paths differ. Review both configurations before editing this disk."), "avm-guidance avm-blocked"));
            } else panel.append(...actions(id));
            return panel;
          }
          const controls = componentSettings(actions(identify(current)));
          panel.append(controls);
          return panel;
        },
      });
    }
  }

  if (area === "Storage") {
    devices(
      "disk",
      () => vm.active?.disks || [],
      () => vm.saved.disks,
      (d) => d.target,
      (d) =>
        [(d.format || "").toUpperCase(), d.bus].filter(Boolean).join(" · "),
      (d) => d.displaySource || d.source,
      [
        ["Disk path", (d) => d.displaySource || d.source],
        ["Format", (d) => d.format],
        ["Bus", (d) => d.bus],
        [
          "Capacity",
          (d) =>
            d.capacity ? capacityText(d.capacity) : t("Capacity not available"),
        ],
        ["Read-only or shared", (d) => t(d.readOnly ? "Yes" : "No")],
        [
          "Disk removal",
          (d) =>
            ["sata","scsi"].includes(d.bus) ? t("See disk connection below.") : d.detachable ? t("Available") : t(d.detachReason || "Unsupported"),
        ],
        [
          "Total bytes per second",
          (d) => d.ioLimits?.total_bytes_sec?.toString(),
        ],
        ["Total IOPS", (d) => d.ioLimits?.total_iops_sec?.toString()],
        ["Throttle group", (d) => d.ioGroup],
      ],
      id => [diskEditors(vm.uuid, [
        done => hardwareEditors(vm, key => key === "disk:" + id, enabled, done),
        done => operationEditor(vm, ["disk.grow"], enabled, run, done, showSnapshots, id),
        done => operationEditor(vm, ["disk.throttle"], enabled, run, done, showSnapshots, id),
        done => relocationView(vm, id, enabled, done),
        done => ["sata", "scsi"].includes((vm.saved.disks.find(d => d.target === id) ||
          vm.active?.disks.find(d => d.target === id))?.bus || "")
          ? storageEdit(vm, settings, id, "disk.disconnect", done) : diskEditor(vm, id, enabled, run, done),
      ], showMediaTask, (fresh, job) => {
        vm = fresh;
        rememberVM(fresh);
        const matches = acceptDisk(fresh, "disk:" + id, job);
        if (matches) updateHeading?.();
        return matches;
      })],
    );
    devices(
      "other",
      () => vm.active?.otherStorage || [],
      () => vm.saved.otherStorage || [],
      (d) => d.target,
      (d) => d.kind + " · " + d.bus,
      (d) => d.source,
      [
        ["Disk path", (d) => d.source],
        ["Bus", (d) => d.bus],
      ],
      () => [el("p", t("Manage this device in the native VM editor."))],
    );
    devices(
      "optical",
      () => vm.active?.optical || [],
      () => vm.saved.optical || [],
      (d) => d.target,
      (d) => [t("Optical drive"), d.bus].join(" · "),
      (d) => d.source || t("Empty drive"),
      [
        ["ISO image path", (d) => d.source || t("Empty drive")],
        ["Bus", (d) => d.bus],
      ],
      (id) => {
        const advanced = el("details", "", "avm-card avm-media-settings");
        advanced.append(el("summary", t("Drive settings")));
        advanced.addEventListener("toggle", () => {
          if (advanced.open && advanced.childElementCount === 1)
            advanced.append(storageEdit(vm,settings,id,"media.remove",submitted));
        });
        return [opticalMedia(vm,id,settings,refreshMedia,showMediaTask), advanced];
      },
    );
  } else {
    devices(
      "nic",
      () => vm.active?.nics || [],
      () => vm.saved.nics || [],
      (n) => n.mac,
      (n) =>
        [n.model, n.bridge || n.hostDevice || n.network || n.type]
          .filter(Boolean)
          .join(" · "),
      (n) =>
        [n.type, n.bridge || n.hostDevice || n.network, n.model]
          .filter(Boolean)
          .join(" · "),
      [
        ["MAC address", (n) => n.mac],
        ["Network backend", (n) => n.type],
        ["Bridge", (n) => n.bridge],
        [
          "Access VLAN",
          (n) =>
            n.bridgePort
              ? n.bridgePort.vlan
                ? String(n.bridgePort.vlan)
                : t("Bridge default")
              : undefined,
        ],
        ["Host interface", (n) => n.hostDevice],
        ["Libvirt network", (n) => n.network],
        ["Model", (n) => n.model],
        ["Guest PCI address", (n) => n.address],
        ["Link state", (n) => t(n.link)],
        ["Inbound bandwidth", (n) => bandwidth(n.inbound)],
        ["Outbound bandwidth", (n) => bandwidth(n.outbound)],
        [
          "Adapter removal",
          (n) =>
            n.detachable ? t("Available") : t(n.detachReason || "Unsupported"),
        ],
      ],
      (id) => [
        networkSourceEditor(vm, id, settings, showMediaTask, adapterUpdated),
        hardwareEditors(vm,k=>k==="nic:"+vm.saved.nics.find(n=>n.mac.toLowerCase()===id.toLowerCase())?.address,enabled,submitted),
        operation("nic.link", id),
        operation("nic.bandwidth", id),
        networkEditor(vm, id, enabled, run, submitted),
      ],
    );
  }
  const firstDevice = sections[0]?.key;
  if (area === "Storage" && (vm.saved.controllers || vm.active?.controllers)) {
    const deviceSections = sections.splice(0);
    const controllers = new Map(
      [...(vm.saved.controllers || []), ...(vm.active?.controllers || [])].map(
        (c) => [c.id, c],
      ),
    );
    const groups = new Map<string, Section[]>();
    for (const section of deviceSections) {
      const [kind, id] = section.key!.split(":");
      const find = (d: Definition | undefined) =>
        (kind === "optical"
          ? d?.optical
          : kind === "other"
            ? d?.otherStorage
            : d?.disks
        )?.find((dev) => dev.target === id);
      const a = find(vm.active),
        s = find(vm.saved),
        d = a || s;
      const key = d?.controller || "unresolved";
      const location = (dev: typeof d) =>
        dev?.controller && dev.position
          ? dev.controller + " · " + portName(dev.controller, dev.position)
          : t("Address unavailable");
      section.detail = [
        section.detail,
        d?.position && portName(key, d.position),
      ]
        .filter(Boolean)
        .join(" · ");
      const open = section.open;
      section.open = () => {
        const panel = open();
        const header = panel.querySelector(".avm-device-heading");
        const where = el(
          "p",
          (controllers.get(key)
            ? controllerName(controllers.get(key)!)
            : t("Controller address unavailable")) +
            " · " +
            location(d),
        );
        header?.querySelector("h3")?.after(where);
        if (vm.active && location(a) !== location(s))
          where.after(
            el(
              "p",
              t("Active") +
                " · " +
                location(a) +
                " / " +
                t("Saved") +
                " · " +
                location(s),
            ),
          );
        return panel;
      };
      section.child = true;
      groups.set(key, [...(groups.get(key) || []), section]);
    }
    for (const ctrl of controllers.values()) {
      if (
        !groups.has(ctrl.id) &&
        !["ide", "sata", "scsi", "fdc"].includes(ctrl.bus)
      )
        continue;
      const children = groups.get(ctrl.id) || [];
      sections.push(
        {
          key: "controller:" + ctrl.id,
          title: controllerName(ctrl),
          icon: "sitemap",
          detail: children.length + " · " + t("Storage devices"),
          open: () => {
            const card = el("section", "", "avm-card");
            card.append(el("h3", controllerName(ctrl)));
            const rows: [string, string, string][] = [];
            for (const [label, key] of [
              ["Model", "model"],
              ["Guest PCI address", "pci"],
            ] as const)
              rows.push([
                label,
                vm.active?.controllers?.find((c) => c.id === ctrl.id)?.[key] ||
                  "—",
                vm.saved.controllers?.find((c) => c.id === ctrl.id)?.[key] ||
                  "—",
              ]);
            card.append(comparison(rows), el("h4", t("Attached devices")));
            if (!children.length)
              card.append(el("p", t("No devices attached.")));
            for (const child of children)
              card.append(el("p", child.title + " · " + child.detail));
            const free =
              vm.saved.controllers?.find((c) => c.id === ctrl.id)?.free || [];
            card.append(
              el("h4", t("Available saved ports")),
              el(
                "p",
                free.length
                  ? free.map((p) => portName(ctrl.id, p)).join(" · ")
                  : t("No supported free port."),
              ),
            );
            if (
              free.length &&
              ["pci", "sata", "scsi", "ide"].includes(ctrl.bus)
            ) {
              const add = el("details");
              add.append(el("summary", t("Add a device to this controller")));
              add.ontoggle = () => {
                if (!add.open || add.children.length !== 1) return;
                const selector = el("select"),
                  body = el("div");
                for (const [kind, title] of [
                  ["disk.create", "Create virtual disk"],
                  ["media.add", "Add CD-ROM drive"],
                  ["disk.connect", "Connect existing disk to a controller"],
                ]) {
                  if (ctrl.bus === "pci" && kind !== "disk.create") continue;
                  const o = el("option", t(title));
                  o.value = kind;
                  selector.append(o);
                }
                const show = () =>
                  body.replaceChildren(
                    storageAddition(
                      vm,
                      settings,
                      selector.value,
                      submitted,
                      ctrl.id,
                    ),
                  );
                selector.onchange = show;
                add.append(field("Device to add", selector), body);
                show();
              };
              card.append(add);
            }
            if (ctrl.bus === "scsi" || ctrl.bus === "sata") card.append(storageEdit(vm,settings,ctrl.id,"controller.remove",submitted));
            return card;
          },
        },
        ...children,
      );
      groups.delete(ctrl.id);
    }
    for (const children of groups.values()) sections.push(...children);
  }
  const empty = sections.length === 0;
  sections.push({
    key: "add",
    title: t(
      area === "Storage" ? "Attach virtual disk" : "Add network adapter",
    ),
    icon: "plus",
    open: () => {
      const editor =
        area === "Storage"
          ? diskEditor(vm, undefined, enabled, run, submitted)
          : networkEditor(vm, undefined, enabled, run, submitted);
      if (empty)
        editor.prepend(
          el(
            "p",
            t(
              area === "Storage"
                ? "No virtual disks or optical drives in this VM."
                : "No network adapters in this VM.",
            ),
          ),
        );
      if (area === "Storage") {
        const alt = el("details");
        alt.append(el("summary", t("Connect existing disk to a controller")));
        alt.ontoggle = () => {
          if (alt.open && alt.children.length === 1)
            alt.append(
              storageAddition(vm, settings, "disk.connect", submitted),
            );
        };
        editor.append(alt);
      }
      return editor;
    },
  });
  if (area === "Storage") {
    for (const [kind, title] of [
      ["disk.create", "Create virtual disk"],
      ["media.add", "Add CD-ROM drive"],
      ["controller.add", "Add storage controller"],
    ]) {
      sections.push({
        key: kind,
        title: t(title),
        icon: "plus",
        open: () => storageAddition(vm, settings, kind, submitted),
      });
    }
  }
  if (selected && !sections.some(section => section.key === selected)) {
    sections.unshift({key:selected, title:selected, icon:"exclamation-triangle",
      open:() => el("p", t("This device is no longer available. Select another device."), "avm-guidance")});
  }
  const workspace = sectionMenu(
    area === "Storage" ? "Storage devices" : "Network adapters",
    sections,
    selected || firstDevice || "",
    remember,
  );
  deviceMenu = workspace.querySelector(".avm-section-menu");
  workspace.classList.add("avm-devices", "avm-component-page");
  return workspace;
}
