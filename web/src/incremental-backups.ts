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
      capacityText(Number(p.before.bytes)) +
      (p.before.chainKeep
        ? " · " +
          t(
            "After verification, older eligible chains may be removed. Complete chains to keep",
          ) +
          ": " +
          p.before.chainKeep
        : ""),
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
  vm: VM | undefined,
  snapshots: Promise<SnapshotInventory>,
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
  if (set.mode === "incremental-retirement") {
    panel.append(
      incrementalCleanup(
        set.vmId || "",
        settings,
        submitted,
        vm,
        snapshots,
        set.id,
      ),
    );
    return panel;
  }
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
        "The full ancestor chain is required. Do not delete individual point directories. Use separate whole-chain cleanup to remove old recovery points.",
      ),
    ),
    el(
      "p",
      t(
        "Reconstruct an independent disk backup for VM or file recovery, or copy this point and its ancestors to an external destination.",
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
  const targets = settings.backupTargets || [];
  if (targets.length){
    const transfer=el("section"), destination=el("select");
    for(const target of targets){ const option=el("option",target.name);option.value=target.id;destination.append(option); }
    transfer.append(field("External destination",destination));
    reviewed(transfer,"Review incremental copy","Copy recovery point",()=>({kind:"backup.copy-chain",mode:"external",target:set.id,vmId:set.vmId!,value:destination.value}),
      p=>[p.before.externalName,p.before.points+" "+t("Required recovery points"),t("Existing ancestors are verified and reused.")].join(" · "),reasons,submitted);
    info.append(transfer);
  }
  reviewed(
    info,
    "Review chain verification",
    "Verify incremental chain",
    () => ({
      kind: "backup.verify-chain",
      mode: "verify",
      vmId: set.vmId!,
      target: set.id,
      value: "",
    }),
    () =>
      t(
        "Read and verify the configuration and disk artifacts of every ancestor in the selected incremental chain.",
      ),
    reasons,
    async () => submitted(),
  );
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
  panel.append(
    info,
    incrementalCleanup(set.vmId || "", settings, submitted, vm, snapshots),
  );
  return panel;
}

export function incrementalCleanup(
  vmId: string,
  settings: Settings,
  submitted: () => Promise<void>,
  vm: VM | undefined,
  snapshots: Promise<SnapshotInventory>,
  retirementId = "",
) {
  const panel = el("section", "", "avm-card");
  const keep = el("select");
  for (let n = 1; n <= 16; n++) {
    const option = el("option", String(n));
    option.value = String(n);
    keep.append(option);
  }
  keep.value = String(settings.incrementalRetention?.[vmId]?.keepChains ?? 2);
  let snapshotReason = t(
    "Checking snapshot restrictions for incremental capture…",
  );
  snapshots
    .then((s) => {
      snapshotReason = !s.complete
        ? t("Snapshot inventory is incomplete. Incremental capture is blocked.")
        : s.entries.length
          ? t("Existing snapshots block incremental cleanup.") +
            " " +
            s.entries.map((x) => x.name).join(", ")
          : "";
      panel.dispatchEvent(new Event("change"));
    })
    .catch(() => {
      snapshotReason = t("Snapshot inventory could not be read.");
      panel.dispatchEvent(new Event("change"));
    });

  panel.append(
    el(
      "h4",
      t(
        retirementId
          ? "Interrupted chain cleanup"
          : "Incremental chain cleanup",
      ),
    ),
  );
  if (!retirementId) panel.append(field("Complete chains to keep", keep));
  panel.append(
    el(
      "p",
      t(
        retirementId
          ? "Inspect and resolve the interrupted task first. Resume checks the remaining files against the durable removal record. Checkpoint deletion is never replayed."
          : "A chain contains a full base and all its branches. Only older complete chains can be removed after a newer full base passes verification. Recent branches, incomplete work and the retained chains are protected.",
      ),
    ),
  );
  reviewed(
    panel,
    retirementId ? "Review interrupted cleanup" : "Review old chain cleanup",
    retirementId ? "Resume chain cleanup" : "Remove old chains",
    () => ({
      kind: "backup.prune-chains",
      mode: retirementId ? "resume" : "whole-chains",
      vmId,
      target: retirementId,
      value: retirementId ? "" : keep.value,
    }),
    (p) =>
      t("Recovery points to remove") +
      " · " +
      p.before.points +
      ". " +
      t(
        "This permanently removes the reviewed recovery points. The retained chains remain available.",
      ) +
      " " +
      t("Chains to remove") +
      ": " +
      (p.before.removedChains || "—") +
      ". " +
      t("Chains to retain") +
      ": " +
      (p.before.keptChains || "—"),
    () =>
      !settings.enabled || !settings.allowChanges
        ? [t("Enable experimental changes in Settings to run this operation.")]
        : !settings.stateDirectory || !settings.backupDirectory
          ? [
              t(
                "Select backup and operation state directories in Storage settings.",
              ),
            ]
          : !vmId || !vm
            ? [t("Virtual machine identity is unavailable.")]
            : vm.state !== "running"
              ? [
                  t(
                    "Chain cleanup requires a running VM to safely retire its backup checkpoints. The plugin does not start the VM automatically.",
                  ),
                ]
              : snapshotReason
                ? [snapshotReason]
                : [],
    async () => submitted(),
  );
  return panel;
}
