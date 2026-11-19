// SPDX-License-Identifier: GPL-2.0-only
import { protectionForm } from "./protection";
import { api } from "./api";
import {backupCreator} from "./backups";
import { button,el } from "./dom";
import { t } from "./i18n";
import type { VM, SnapshotInventory } from "./types";

import {
  recoveryMenu,
  blockedAction,
  type RecoverySelection,
} from "./recovery-menu";

const warningMessages = [
  "Managed snapshot records require inspection.",
  "Snapshot metadata uses an unsupported format.",
  "Native snapshot catalogue could not be read.",
  "Native catalogue identity is based on the VM name. Verify it before recovery.",
  "Libvirt snapshot metadata could not be read.",
  "Snapshot metadata could not be read.",
  "Storage mount information could not be read.",
  "Snapshot creation time is unavailable.",
  "Some referenced files are unavailable.",
];
function warningText(message: string) {
  return t(
    warningMessages.includes(message)
      ? message
      : "Snapshot metadata could not be read.",
  );
}

type Snapshot = SnapshotInventory["entries"][number];
function fileTable(entry: Snapshot) {
  const table = el("table", "", "avm-table"),
    head = el("thead"),
    row = el("tr");
  for (const label of [
    "Disk target",
    "File role",
    "Path",
    "File status",
    "Allocated file bytes",
    "Reported use by this VM",
  ])
    row.append(el("th", t(label)));
  head.append(row);
  table.append(head);
  const body = el("tbody");
  for (const file of entry.files) {
    const row = el("tr");
    const role =
      file.role === "overlay"
        ? "Overlay"
        : file.role === "backing"
          ? "Backing image"
          : "Dependency";
    const use =
      file.usedByVM
        .map((s) => t(s === "live" ? "Active" : "Saved"))
        .join(", ") || t("Not shown in this VM definition");
    for (const value of [
      file.target || "—",
      t(role),
      file.path,
      t(file.available ? "Available" : "Unavailable"),
      file.allocatedBytes === undefined
        ? t("unavailable")
        : String(file.allocatedBytes),
      use,
    ])
      row.append(el("td", value));
    body.append(row);
  }
  table.append(body);
  return table;
}

function sourceLabel(entry: Snapshot) {
  return t(entry.source === "native" ? "Unraid catalogue" : "Libvirt metadata");
}

function catalogueReason(vm: VM, result?: SnapshotInventory) {
  if (!result || !result.complete) return "Snapshot inventory is incomplete";
  if (!result.writable)
    return "Snapshot changes require the validated Unraid catalogue version.";
  if (result.vmRevision && vm.revision && result.vmRevision !== vm.revision)
    return "The VM changed. Refresh the VM inventory before reviewing this snapshot.";
  return "";
}

function snapshotPanel(
  vm: VM,
  result: SnapshotInventory,
  entry: Snapshot,
  allowed: boolean,
  submitted: () => Promise<void>,
) {
  const panel = el("article", "", "avm-device-panel");
  const heading = el("header", "", "avm-card avm-device-heading");
  heading.append(
    el("h3", entry.name),
    el(
      "p",
      [
        sourceLabel(entry),
        entry.created && new Date(entry.created).toLocaleString(),
        entry.parent && t("Parent") + " · " + entry.parent,
      ]
        .filter(Boolean)
        .join(" · "),
    ),
  );
  if (entry.description) heading.append(el("p", entry.description));
  panel.append(heading);
  const managed =
    entry.source === "native" &&
    (result.managedNames?.includes(entry.name) ||
      result.ownedName === entry.name);
  let reason = catalogueReason(vm, result);
  if (!entry.recognized)
    reason = "Unknown snapshot format. Recovery actions remain disabled.";
  if (
    !reason &&
    result.entries.some((other) => other !== entry && other.name === entry.name)
  )
    reason =
      "Conflicting snapshot records use this name. Inspect the catalogue before changing the disk chain.";
  const restoreReason =
    reason ||
    (!managed
      ? "This snapshot has no Advanced VM recovery record. The plugin cannot safely switch the VM disks to it."
      : "") ||
    ((result.managedNames?.length || 0) >= 62
      ? "The chain needs space for a pre-restore recovery point. Retire the oldest managed snapshot first."
      : "");
  const pruneReason =
    reason ||
    (!managed
      ? "Advanced VM does not own this snapshot chain. It cannot safely merge or delete these disk layers."
      : "") ||
    (result.ownedName !== entry.name
      ? "Only the oldest managed snapshot can be merged into its base."
      : "");
  const controls = el("div", "", "avm-hardware");
  const prune = pruneReason
    ? blockedAction("Remove disk snapshot", pruneReason)
    : protectionForm(vm, "snapshot.prune", allowed, submitted, entry.name);
  if (!reason && managed && pruneReason && result.ownedName)
    prune.append(
      el("p", t("Oldest managed snapshot") + " · " + result.ownedName),
    );
  controls.append(
    restoreReason
      ? blockedAction("Restore disk snapshot", restoreReason)
      : protectionForm(vm, "snapshot.restore", allowed, submitted, entry.name),
    prune,
  );
  panel.append(controls);
  const files = el("details", "", "avm-card avm-record-details");
  files.append(el("summary", t("Snapshot files and consistency")));
  const details = el("dl", "", "avm-snapshot-meta");
  for (const [k, v] of [
    [
      "Created",
      entry.created
        ? new Date(entry.created).toLocaleString()
        : t("unavailable"),
    ],
    [
      "Capture type",
      t(
        entry.capture === "disk_only"
          ? "Disk checkpoint"
          : entry.capture === "memory_included"
            ? "Memory state recorded"
            : "Capture type unknown",
      ),
    ],
    [
      "Consistency",
      t(managed ? "Crash-consistent" : "Not established by this metadata"),
    ],
    ["Parent", entry.parent || "—"],
  ])
    details.append(el("dt", t(k)), el("dd", v));
  files.append(
    details,
    el(
      "p",
      t(
        "Snapshots depend on their underlying storage and are not independent backups.",
      ),
    ),
  );
  if (entry.files.length)
    files.append(
      fileTable(entry),
      el(
        "p",
        t(
          "Allocated bytes describe each file and may include shared data. They are not the space recoverable by deleting a snapshot.",
        ),
      ),
      el(
        "p",
        t(
          "File use shows only paths reported by this VM. It does not prove that a file is unused elsewhere.",
        ),
      ),
    );
  for (const w of entry.warnings)
    heading.append(el("p", warningText(w), "avm-warning"));
  panel.append(files);
  return panel;
}

export function snapshotView(
  vm: VM,
  allowed: boolean,
  submitted: () => Promise<void>,
  selection: RecoverySelection,
  policy: () => HTMLElement,
  recovery?: { configured:boolean; open:()=>void },
) {
  let result: SnapshotInventory | undefined;
  return recoveryMenu(
    "Snapshot timeline",
    "Refresh snapshot timeline",
    "Loading snapshot metadata",
    selection,
    async () => {
      result = undefined;
      const observation: SnapshotInventory = await api("snapshots", undefined, {
        vmId: vm.uuid,
      });
      if (observation.vmId?.toLowerCase() !== vm.uuid.toLowerCase())
        throw Error(t("Snapshot response belongs to another VM."));
      result = observation;
      return {
        notice: t(
          !observation.complete
            ? "Snapshot inventory is incomplete"
            : !observation.entries.length
              ? "No snapshots recorded"
              : "Snapshot metadata loaded",
        ),
        observedAt: observation.observedAt,
        warnings: observation.warnings.map(warningText),
        entries: observation.entries.map((entry) => ({
          key: "snapshot:" + entry.source + ":" + entry.name,
          title: entry.name,
          detail: [
            entry.created && new Date(entry.created).toLocaleString(),
            sourceLabel(entry),
          ]
            .filter(Boolean)
            .join(" · "),
          icon: "camera",
          open: () => snapshotPanel(vm, observation, entry, allowed, submitted),
        })),
      };
    },
    () => [
      {
        key: "create",
        title: t("Create disk snapshot"),
        icon: "plus",
        open: () => {
          const reason = catalogueReason(vm, result);
          return reason
            ? blockedAction("Create disk snapshot", reason)
            : protectionForm(vm, "snapshot.create", allowed, submitted);
        },
      },
      {
        key:"stopped-point", title:t("Stopped recovery point"), icon:"archive",
        open:()=>{
          const card=el("section","","avm-card");
          card.append(el("h3",t("Stopped recovery point")),el("p",t("Capture independent copies of the disks, firmware variables and supported software TPM together. This full recovery point uses the backup directory and its retention policy.")));
          if(vm.state!=="shut off"||!recovery?.configured)card.append(blockedAction("Create stopped recovery point",vm.state!=="shut off"?"The VM must be fully stopped.":"Select backup and operation state directories in Storage settings."));
          else card.append(backupCreator(vm,allowed,0,submitted));
          if(recovery)card.append(button("Open VM backups to restore",recovery.open));
          return card;
        }
      },
      {
        key: "policy",
        title: t("Snapshot schedule and retention"),
        icon: "calendar",
        open: policy,
      },
    ],
  );
}
