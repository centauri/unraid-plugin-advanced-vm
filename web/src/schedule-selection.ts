// SPDX-License-Identifier: GPL-2.0-only
import type { BackupSchedule, Settings } from "./types";
import { button, el } from "./dom";
import { t } from "./i18n";
import type { Section } from "./sections";

export const vmScheduleKinds = ["snapshot", "copy", "restore-test"] as const;
export type VMScheduleKind = typeof vmScheduleKinds[number];
export const vmSchedules = {
  snapshot: { section: "snapshots", settings: "snapshotSchedules", icon: "camera", title: "Snapshot schedule", centralTitle: "Snapshot schedules" },
  copy: { section: "copies", settings: "copySchedules", icon: "cloud-upload", title: "Scheduled external copy", centralTitle: "Scheduled external copies" },
  "restore-test": { section: "restore-tests", settings: "restoreTestSchedules", icon: "history", title: "Scheduled restore tests", centralTitle: "Scheduled restore tests" },
} as const;
type SchedulerSection = typeof vmSchedules[VMScheduleKind]["section"];

export type SchedulerSelection = {
  key: string;
  owners: Partial<Record<SchedulerSection, string>>;
};

export function isVMScheduleKind(key?: string): key is VMScheduleKind {
  return vmScheduleKinds.some(kind => kind === key);
}

export function vmSchedulerItem(item: string) {
  const colon = item.indexOf(":");
  const section = colon < 0 ? item : item.slice(0, colon);
  const kind = vmScheduleKinds.find(kind => vmSchedules[kind].section === section);
  if (kind) return {section: vmSchedules[kind].section, owner: colon < 0 ? "" : item.slice(colon + 1).toLowerCase()};
}

export function selectSchedulerItem(selection: SchedulerSelection, item: string) {
  const scoped = vmSchedulerItem(item);
  selection.key = scoped?.section ?? item;
  if (scoped) selection.owners[scoped.section] = scoped.owner;
}

export function selectedSchedulerItem(selection: SchedulerSelection) {
  const scoped = vmSchedulerItem(selection.key);
  const owner = scoped && selection.owners[scoped.section];
  return owner ? selection.key + ":" + owner : selection.key;
}

export function centralScheduleLink(kind: VMScheduleKind, uuid: string, open: (item: string) => void) {
  const link = button("Open in backup scheduler", () => open(vmSchedules[kind].section + ":" + uuid), "avm-link");
  link.dataset.navFocus = "central-schedule/" + kind + "/" + uuid;
  return link;
}

export function scheduleKey(s: BackupSchedule) {
  return s.group ? s.groupId || "group:" + s.group : "vm:" + s.vmId;
}

export function vmScheduleItem(settings: Settings, vmId: string) {
  const spec = settings.backupSchedules?.find(s => s.vmId === vmId);
  return spec ? "schedule:" + scheduleKey(spec) : "schedule";
}

export function unavailableSchedule(key: string, owner?: {settings: Settings; vmId: string}): Section {
  // An old VM link can still identify a current group after that VM leaves it.
  const group = owner && vmScheduleItem(owner.settings, owner.vmId.toLowerCase()) !== key
    ? owner.settings.backupSchedules?.find(row => row.group && "schedule:" + scheduleKey(row) === key)?.group
    : undefined;
  const title = group ? t("VM not in this schedule") : t("Selected schedule unavailable");
  return {
    key, title, icon: "calendar",
    open: () => {
      const panel = el("section", "", "avm-card");
      panel.append(el("h3", title), el("p", group
        ? t("Shared backup schedule") + " · " + group
        : t("This schedule was removed or its VM membership changed. Select a current schedule.")));
      return panel;
    },
  };
}
