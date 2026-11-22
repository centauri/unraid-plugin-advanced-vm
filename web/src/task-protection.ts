// SPDX-License-Identifier: GPL-2.0-only
import type { Job } from "./types";

export type TaskProtection = { area: "Backups" | "Snapshots"; key: string; vm: string };

export function externalTaskCopy(job: Job): TaskProtection | undefined {
  const {kind, mode, value, target, vmId} = job.plan.change;
  if (mode !== "external" || !["backup.copy", "backup.retrieve", "backup.copy-chain", "backup.retrieve-chain", "restore.external-test"].includes(kind)) return;
  if (!value || !target || !/^[0-9a-f]{32}$/.test(value) || !/^[0-9a-f]{32}$/.test(target)) return;
  const format = kind.endsWith("-chain") ? "chain" : "set";
  return {area:"Backups", vm:vmId, key:["external", format, value, target].join(":")};
}

function prunedCheckpoint(job: Job) {
  try {
    const point = JSON.parse(job.plan.before?.checkpoint || "null");
    if (point?.UUID === job.plan.change.vmId && point.Name === job.plan.change.target) return point.ID;
  } catch { /* Older or incomplete journal entries may lack a checkpoint. */ }
}

export function taskProtection(job: Job): TaskProtection | undefined {
  const {change, before, id, resources} = job.plan;
  let area: TaskProtection["area"] = "Backups";
  let record: string | undefined;
  switch (change.kind) {
    case "backup.complete":
    case "backup.live":
    case "backup.incremental":
    case "backup.materialize":
    case "backup.retrieve-chain":
      record = id;
      break;
    case "backup.verify":
    case "backup.copy":
    case "backup.retrieve":
    case "backup.verify-chain":
    case "backup.copy-chain":
    case "backup.files.browse":
    case "backup.files.export":
    case "restore.stage":
    case "restore.external-test":
      record = change.target;
      break;
    case "restore.boot-test":
      record = before?.sourceSet;
      break;
    case "restore.define": {
      // The change target identifies the staging job. Its lock identifies the original set.
      const prefix = "backup-set:" + before?.repository + ":";
      const sets = before?.repository && resources?.filter(r => r.startsWith(prefix));
      if (sets && sets.length === 1) record = sets[0].slice(prefix.length);
      break;
    }
    case "snapshot.create":
    case "snapshot.prune":
    case "snapshot.restore":
      area = "Snapshots";
      record = change.kind === "snapshot.create" ? id :
        change.kind === "snapshot.restore" ? before?.selectedID : prunedCheckpoint(job);
      break;
    default:
      return;
  }
  const prefix = area === "Backups" ? "set:" : "snapshot:managed:";
  const key = typeof record === "string" && /^[0-9a-f]{32}$/.test(record) ? prefix + record : "";
  return { area, key, vm: change.vmId };
}
