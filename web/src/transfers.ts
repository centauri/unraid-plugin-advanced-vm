// SPDX-License-Identifier: GPL-2.0-only
import {capacityField} from "./capacity";
import { api } from "./api";
import { el, field, input } from "./dom";
import { t } from "./i18n";
import { reviewed } from "./provisioning";
import { recoveryMenu, type RecoverySelection } from "./recovery-menu";
import {
  libraryContext,
  recordPanel,
  dateText,
  formatBytes,
  nameProblem,
  emptyEntry,
  preserveMissing,
  type LibraryContext,
} from "./library";
import type { Section } from "./sections";
import type { VM } from "./types";
import type { BackupSet } from "./backups";

type Entry = {
  name: string;
  format: string;
  label: string;
  fileBytes?: number;
  modified?: string;
  set?: BackupSet;
  blocked?: string;
};
type Inventory = { directory: string; entries: Entry[]; unavailable?: Entry[] };
function importRecord(
  file: Entry,
  ctx: LibraryContext,
  done: () => Promise<void>,
  hostMemoryMiB?:number,
) {
  const s = ctx.s,
    portable = file.format === "avm",
    ovf = file.format === "ovf",
    image = !portable && !ovf;
  const box = el("section", "", "avm-card"),
    name = input(),
    bridge = input(),
    cpus = input("2", "number"),
    memory = input("2048", "number");
  const reasons = ctx.conditions(
    "stateDirectory",
    "transferDirectory",
    "instanceDirectory",
  );
  if (file.blocked) reasons.unshift(t(file.blocked));
  const firmware = file.set?.recoveryRoles?.includes("nvram");
  box.append(el("h3", t("Import a VM")));
  name.maxLength = 80;
  cpus.min = "1";
  cpus.max = "256";
  memory.min = "32";
  memory.max = String(Math.min(1048576,hostMemoryMiB||1048576));
  cpus.required = memory.required = true;
  if (!reasons.length) {
    box.append(field("New VM name", name));
    if (image)
      box.append(field("Virtual CPUs", cpus), capacityField("Startup memory",memory,"MiB"));
    else
      box.append(el("p", t("CPU and memory come from the selected package.")));
    bridge.disabled = !!firmware;
    box.append(
      field("Destination bridge (optional)", bridge),
      el(
        "p",
        t(
          firmware
            ? "UEFI imports use isolated networking."
            : "Leave the bridge empty for an isolated VM. Mapped network links start disconnected.",
        ),
      ),
    );
  }
  reviewed(
    box,
    "Review import",
    "Import VM",
    () => ({
      kind: "vm.import",
      vmId: "",
      mode: "offline",
      format: file.format,
      target: file.name,
      value: name.value.trim(),
      extra: JSON.stringify({
        ...(bridge.value.trim() && { bridge: bridge.value.trim() }),
        ...(image && {
          cpus: cpus.valueAsNumber,
          memoryMiB: memory.valueAsNumber,
        }),
      }),
    }),
    (p) => {
      const b = p.before;
      if (
        !b?.directory ||
        b.destination !== s.instanceDirectory ||
        b.newName !== name.value.trim() ||
        !b.newVM
      )
        throw Error(t("Review does not match this operation."));
      return [
        b.newName,
        b.newVM,
        b.directory,
        b.hardware,
        b.network,
        b.notes,
        b.tpm,
        t("Required free bytes") + " · " + b.bytes,
      ]
        .filter(Boolean)
        .join(" · ");
    },
    () =>
      reasons.length
        ? reasons
        : [
            nameProblem(name.value.trim()),
            image && (!cpus.validity.valid || !memory.validity.valid)
              ? t("Enter valid CPU and memory values.")
              : "",
          ].filter(Boolean),
    done,
  );
  return recordPanel(
    file.name,
    file.format.toUpperCase(),
    [
      ["Source", s.transferDirectory + "/" + file.name],
      ["File size", formatBytes(file.fileBytes)],
      ["Modified", dateText(file.modified)],
      ["Set ID", file.set?.id],
      ["Virtual machine", file.set?.vmName],
      ["Disk targets", file.set?.diskTargets?.join(", ")],
      ["Recovery state", file.set?.recoveryRoles?.join(", ")],
      ["Declared size", formatBytes(file.set?.storedBytes)],
      ["Destination", s.instanceDirectory || t("Not configured")],
    ],
    [box],
  );
}
function exportRecord(vm: VM, ctx: LibraryContext, done: () => Promise<void>) {
  const { s } = ctx,
    common = ctx.conditions("stateDirectory", "transferDirectory");
  if (vm.error || !vm.saved) common.push(vm.error || t("VM unavailable"));
  if (vm.state !== "shut off" || vm.active)
    common.push(t("Shut down this VM before exporting or moving it."));
  if (vm.saved?.hostDevices)
    common.push(t("Host passthrough devices are unsupported for export."));
  if (vm.saved?.optical?.some((d) => d.source))
    common.push(t("Eject mounted media before exporting this VM."));
  const send = el("section", "", "avm-card");
  send.append(el("h3", t("Export a stopped VM")));
  reviewed(
    send,
    "Review export",
    "Export VM",
    () => ({
      kind: "vm.export",
      mode: "stopped-full",
      vmId: vm.uuid,
      target: "",
      value: "",
    }),
    (p) => {
      if (p.before?.repository !== s.transferDirectory || !p.before.bytes)
        throw Error(t("Review does not match this operation."));
      return [
        vm.name,
        p.before.repository + "/set-" + p.id,
        t("Required free bytes") + " · " + p.before.bytes,
      ].join(" · ");
    },
    () => common,
    done,
  );
  const move = el("section", "", "avm-card"),
    peer = el("select"),
    bridge = input();
  move.append(el("h3", t("Move a stopped VM to another host")));
  for (const h of s.hosts || []) {
    const opt = el("option", h.label);
    opt.value = h.label;
    peer.append(opt);
  }
  if (peer.options.length)
    move.append(
      field("Destination host", peer),
      field("Destination bridge override", bridge),
      el(
        "p",
        t(
          "Leave the bridge blank to keep each adapter on its original bridge.",
        ),
      ),
      el(
        "p",
        t(
          "The source registration is removed after verification. Its files are retained. The destination stays stopped with autostart off.",
        ),
      ),
    );
  reviewed(
    move,
    "Review offline move",
    "Move VM",
    () => ({
      kind: "vm.relocate",
      mode: "offline",
      vmId: vm.uuid,
      target: peer.value,
      value: bridge.value.trim(),
    }),
    (p) => {
      if (
        !p.before?.destinationHost ||
        !p.before.destinationDirectory ||
        p.before.name !== vm.name
      )
        throw Error(t("Review does not match this operation."));
      return [
        vm.name,
        peer.value,
        p.before.destinationDirectory,
        t("Required free bytes") + " · " + p.before.bytes,
        t("Source autostart") +
          " · " +
          t(p.before.sourceAutostart === "true" ? "Enabled" : "Disabled"),
      ].join(" · ");
    },
    () =>
      peer.options.length
        ? common
        : [
            ...common,
            t("Pair a destination under Hosts & Connections to move a VM."),
          ],
    done,
  );
  return recordPanel(
    vm.name,
    "Source VM",
    [
      ["VM UUID", vm.uuid],
      ["Status", t(vm.state)],
      ["Disk targets", vm.saved?.disks.map((d) => d.target).join(", ")],
      ["Destination", s.transferDirectory || t("Not configured")],
    ],
    [send, move],
  );
}

export function transferView(
  selection: RecoverySelection,
  done: () => Promise<void>,
) {
  return recoveryMenu(
    "Transfer sources",
    "Refresh transfer inventory",
    "Reading transfer inventory…",
    selection,
    async () => {
      const [ctx, [inventory, host]] = await Promise.all([
        libraryContext(),
        Promise.allSettled([
          api("transfers") as Promise<Inventory>,
          api("vms") as Promise<VM[]>,
        ]),
      ]);
      const entries: Section[] = [],
        warnings: string[] = [];
      const error =
        inventory.status === "rejected"
          ? String(inventory.reason.message)
          : inventory.value.directory !== (ctx.s.transferDirectory || "")
            ? t("Settings changed. Refresh this inventory.")
            : "";
      if (error) warnings.push(error);
      if (!error && inventory.status === "fulfilled") {
        for (const f of [
          ...(inventory.value.entries || []),
          ...(inventory.value.unavailable || []),
        ]) {
          entries.push({
            key: "file:" + f.name,
            title: f.name,
            icon: f.format === "avm" ? "archive" : "file-o",
            detail: [
              f.format.toUpperCase(),
              f.set?.vmName || formatBytes(f.fileBytes),
              f.blocked ? t("Unavailable") : "",
            ]
              .filter(Boolean)
              .join(" · "),
            open: () => importRecord(f, ctx, done,host.status==="fulfilled"?host.value.find(vm=>vm.hostMemoryMiB)?.hostMemoryMiB:undefined),
          });
        }
      }
      if (!entries.length)
        entries.push(
          emptyEntry(
            "Import files",
            "files",
            error ||
              (!ctx.s.transferDirectory
                ? "Select a transfer directory in Storage settings."
                : "No supported import sources found."),
          ),
        );
      if (host.status === "fulfilled") {
        for (const vm of host.value)
          entries.push({
            key: "vm:" + vm.uuid,
            title: vm.name || vm.uuid,
            icon: "desktop",
            detail: t("Source VM") + " · " + t(vm.state),
            open: () => exportRecord(vm, ctx, done),
          });
      } else
        warnings.push(
          t("Virtual machines") + " · " + String(host.reason.message),
        );
      return {
        entries: preserveMissing(entries, selection.key),
        notice: t("Import / Export"),
        warnings,
      };
    },
    () => [],
  );
}
