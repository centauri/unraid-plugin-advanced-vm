// SPDX-License-Identifier: GPL-2.0-only
import { el, field } from "./dom";
import { t } from "./i18n";
import { capacityText } from "./capacity";
import { formatBytes } from "./library";
import { reviewed } from "./provisioning";
import type { BackupSet } from "./backups";
import type { Settings, SnapshotInventory, VM } from "./types";

export function incrementalCreator(
  vm: VM,
  settings: Settings,
  sets: BackupSet[],
  snapshots: Promise<SnapshotInventory>,
  submitted: () => Promise<void>,
) {
  const panel = el("section", "", "avm-card");
  panel.append(
    el("h4", t("Incremental disk backup")),
    el(
      "p",
      t(
        "Start with a full base, then capture changed blocks from all writable QCOW2 disks at one boundary. Firmware, TPM and guest memory are excluded.",
      ),
    ),
    el(
      "p",
      t(
        "Every ancestor is preserved. Full-backup retention does not prune incremental chains. Verification uses temporary full-image space on the pool.",
      ),
    ),
  );
  const parent = el("select");
  const base = el("option", t("New full base"));
  base.value = "";
  parent.append(base);
  const points = sets
    .filter(
      (s) =>
        s.vmId === vm.uuid &&
        s.mode?.startsWith("incremental") &&
        s.status === "completed",
    )
    .sort((a, b) => (b.created || "").localeCompare(a.created || ""));
  for (const point of points) {
    const o = el(
      "option",
      `${point.created ? new Date(point.created).toLocaleString() : point.id} · ${point.id.slice(0, 8)}`,
    );
    o.value = point.id;
    parent.append(o);
  }
  if (points[0]) parent.value = points[0].id;
  const consistency = el("select");
  for (const [value, title] of [
    ["crash", "Crash consistent"],
    ["filesystem", "Filesystem quiesced"],
  ]) {
    const o = el("option", t(title));
    o.value = value;
    consistency.append(o);
  }
  panel.append(
    field("Incremental parent", parent),
    field("Recorded consistency", consistency),
  );
  let snapshotReason = t(
    "Checking snapshot restrictions for incremental capture…",
  );
  snapshots
    .then((s) => {
      snapshotReason = !s.complete
        ? t("Snapshot inventory is incomplete. Incremental capture is blocked.")
        : s.entries.length
          ? t("Existing snapshots block incremental capture.") +
            " " +
            s.entries.map((x) => x.name).join(", ")
          : "";
      panel.dispatchEvent(new Event("change"));
    })
    .catch(() => {
      snapshotReason = t("Snapshot inventory could not be read.");
      panel.dispatchEvent(new Event("change"));
    });
  reviewed(
    panel,
    "Review incremental backup",
    "Create recovery point",
    () => ({
      kind: "backup.incremental",
      mode: parent.value ? "next" : "base",
      vmId: vm.uuid,
      target: parent.value,
      value: consistency.value,
    }),
    (p) =>
      t(
        "The recovery point preserves its entire ancestor chain. No VM is shut down.",
      ) +
      " " +
      t("Reserved working space") +
      " · " +
      capacityText(Number(p.before.bytes)),
    () => {
      const reasons: string[] = [];
      if (!settings.enabled || !settings.allowChanges)
        reasons.push(
          t("Enable experimental changes in Settings to run this operation."),
        );
      if (vm.state !== "running")
        reasons.push(t("This operation requires a running VM."));
      if (
        !vm.saved.disks.length ||
        vm.saved.disks.some((d) => d.format !== "qcow2")
      )
        reasons.push(
          t(
            "Incremental capture requires QCOW2 for every writable disk. Use a full backup for RAW disks.",
          ),
        );
      if (
        vm.saved.disks.some((d) => d.backing) ||
        vm.active?.disks.some((d) => d.backing)
      )
        reasons.push(
          t(
            "Incremental capture requires standalone disks without backing layers.",
          ),
        );
      if (snapshotReason) reasons.push(snapshotReason);
      if (!settings.stateDirectory || !settings.backupDirectory)
        reasons.push(
          t(
            "Select backup and operation state directories in Storage settings.",
          ),
        );
      return reasons;
    },
    async () => submitted(),
  );
  return panel;
}

export function incrementalDetail(
  set: BackupSet,
  settings: Settings,
  submitted: () => Promise<void>,
) {
  const panel = el("article", "", "avm-device-panel");
  const heading = el("header", "", "avm-card avm-device-heading");
  heading.append(
    el("h3", set.vmName || set.id),
    el(
      "p",
      t(
        set.mode === "incremental-base"
          ? "Incremental full base"
          : "Incremental recovery point",
      ),
    ),
    el("p", t("Set ID") + " · " + set.id),
  );
  panel.append(heading);
  const info = el("section", "", "avm-card");
  const rows = el("dl", "", "avm-snapshot-meta");
  for (const [label, value] of [
    [
      "Status",
      t(
        set.status === "completed"
          ? "Completed set"
          : set.status === "incomplete"
            ? "Incomplete set"
            : "Unavailable",
      ),
    ],
    [
      "Recorded consistency",
      t(
        set.consistency === "filesystem"
          ? "Filesystem quiesced"
          : set.consistency === "crash"
            ? "Crash consistent"
            : "unavailable",
      ),
    ],
    ["Virtual machine", set.vmName],
    ["Disks", set.diskTargets?.join(", ")],
    ["Stored data", formatBytes(set.storedBytes)],
    ["Reconstructed disk capacity", capacityText(set.virtualBytes || 0)],
    ["Required recovery points", String(set.chainLength || 0)],
    ["Incremental parent", set.parentSet || t("Full base")],
  ]) {
    if (value) rows.append(el("dt", t(label!)), el("dd", value));
  }
  info.append(
    rows,
    el(
      "p",
      t(
        "The full ancestor chain is required. Do not delete individual point directories. Automatic full-backup cleanup preserves every point.",
      ),
    ),
    el(
      "p",
      t(
        "To restore a VM, recover files or send an external copy, first reconstruct an independent full disk backup. Existing source data is preserved.",
      ),
    ),
  );
  const reasons = () => {
    if (set.status !== "completed" || !set.vmId)
      return [
        t(
          "An incremental ancestor is missing or the point is incomplete. Inspect its task before continuing.",
        ),
      ];
    if (!settings.enabled || !settings.allowChanges)
      return [
        t("Enable experimental changes in Settings to run this operation."),
      ];
    if (!settings.stateDirectory)
      return [t("Select an operation state directory in Storage settings.")];
    return [];
  };
  reviewed(
    info,
    "Review independent full backup",
    "Reconstruct full backup",
    () => ({
      kind: "backup.materialize",
      mode: "standalone",
      vmId: set.vmId!,
      target: set.id,
      value: "",
    }),
    (p) =>
      t(
        "A new independent disk backup will be created on the backup pool. The chain and the VM remain unchanged.",
      ) +
      " " +
      t("Reserved working space") +
      " · " +
      capacityText(Number(p.before.bytes)),
    reasons,
    async () => submitted(),
  );
  panel.append(info);
  return panel;
}
