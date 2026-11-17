// SPDX-License-Identifier: GPL-2.0-only
import { scheduleActivity } from "./schedule-status";
import { button, el, field, input } from "./dom";
import { t } from "./i18n";
import type { Settings, VM, BackupSchedule } from "./types";
export const weekdays = [
  "Sunday",
  "Monday",
  "Tuesday",
  "Wednesday",
  "Thursday",
  "Friday",
  "Saturday",
];
export function timingFields(draft: BackupSchedule, snapshot = false) {
  const section = el("div");
  const enabled = input("", "checkbox");
  enabled.checked = draft.enabled;
  enabled.onchange = () => (draft.enabled = enabled.checked);
  const time = input(draft.time, "time");
  time.oninput = () => (draft.time = time.value);
  const zone = input(draft.timezone);
  zone.oninput = () => (draft.timezone = zone.value);
  section.append(
    field(
      snapshot
        ? "Enable this snapshot schedule"
        : "Enable this backup schedule",
      enabled,
    ),
    field(snapshot ? "Snapshot time" : "Backup time", time),
    field("IANA timezone", zone),
  );
  const days = el("fieldset", "", "avm-weekdays");
  days.append(
    el("legend", t(snapshot ? "Snapshot weekdays" : "Backup weekdays")),
  );
  weekdays.forEach((name, index) => {
    const c = input("", "checkbox");
    c.checked = draft.weekdays.includes(index);
    c.onchange = () => {
      draft.weekdays = c.checked
        ? [...draft.weekdays, index].sort()
        : draft.weekdays.filter((d) => d !== index);
    };
    days.append(field(name, c));
  });
  section.append(days);

  return section;
}

export const backupModes = [
  ["", "Stopped VM backup"],
  ["live-filesystem", "Freeze guest filesystems"],
  ["live-crash", "Crash-consistent disk copy"],
  ["incremental-filesystem", "Incremental with filesystem quiescing"],
  ["incremental-crash", "Incremental crash-consistent capture"],
];

export function scheduleTime(s: BackupSchedule) {
  return [
    s.weekdays.length === 7
      ? t("Daily")
      : s.weekdays.map((d) => t(weekdays[d])).join(", "),
    s.time,
    s.timezone,
  ].join(" · ");
}

export function scheduleEditor(
  vm: VM,
  settings: Settings,
  save: (next: Settings) => Promise<void>,
  action: (fn: () => Promise<void>) => Promise<void>,
  snapshot = false,
  openTask?: (id: string) => void,
  openShared?: (group: string) => void,
  inventory: VM[] = [],
) {
  const section = el("section", "", "avm-card");
  const key = snapshot ? "snapshotSchedules" : "backupSchedules";
  section.append(
    el(
      "h3",
      t(snapshot ? "Snapshot schedule and retention" : "Scheduled backup"),
    ),
    el(
      "p",
      t(
        snapshot
          ? "After a new snapshot succeeds, remove the oldest managed points above the limit. This applies to manual and scheduled snapshots."
          : "Choose the required VM state and consistency. Conflicts and missed runs are skipped. Shutdown for a full backup requires this VM’s downtime permission.",
      ),
    ),
  );
  const existing = settings[key]?.find((s) => s.vmId === vm.uuid);
  if (!snapshot && existing?.group) {
    section.replaceChildren(
      el("h3", t("Shared backup schedule")),
      el("h4", existing.group),
      el("p", scheduleTime(existing)),
      el(
        "p",
        t(backupModes.find(([mode]) => mode === (existing.capture || ""))![1]),
      ),
    );
    const members = (settings.backupSchedules || []).filter(
      (s) => s.group === existing.group,
    );
    const labels = members.map(
      (member) =>
        inventory.find((v) => v.uuid.toLowerCase() === member.vmId)?.name ||
        member.vmId,
    );
    section.append(el("p", t("Selected VMs") + " · " + labels.join(", ")));
    if (openShared)
      section.append(
        button("Open shared schedule", () => openShared(existing.group!)),
      );
    const layout = el("div", "", "avm-automation-panels");
    layout.append(
      section,
      scheduleActivity(vm.uuid, "backup", existing, openTask),
    );
    return layout;
  }
  const draft: BackupSchedule = structuredClone(
    existing || {
      vmId: vm.uuid,
      enabled: false,
      time: snapshot ? "04:00" : "03:00",
      ...(snapshot ? { capture: "snapshot", keep: 3 } : {}),
      timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC",
      weekdays: [0, 1, 2, 3, 4, 5, 6],
    },
  );
  const conditions = el("div");
  conditions.setAttribute("aria-live", "polite");
  function showConditions() {
    conditions.replaceChildren();
    const reasons: string[] = [];
    if (!settings.stateDirectory)
      reasons.push("Select an operation state directory in Storage settings.");
    if (!snapshot && !settings.backupDirectory)
      reasons.push("Select a backup directory in Storage settings.");
    if (
      snapshot ||
      draft.capture?.startsWith("live-") ||
      draft.capture?.startsWith("incremental-")
    ) {
      if (vm.state !== "running")
        reasons.push(
          "The VM must be running at the scheduled time for this capture.",
        );
      else if (
        (draft.capture === "live-filesystem" ||
          draft.capture === "incremental-filesystem") &&
        vm.active?.hotplug?.agent === false
      )
        reasons.push(
          "Filesystem-consistent backups require a guest agent. This VM has no guest-agent channel.",
        );
    } else if (
      vm.state !== "shut off" &&
      !(vm.state === "running" && settings.backupShutdownSeconds?.[vm.uuid])
    ) {
      reasons.push(
        vm.state === "running"
          ? "A full backup will be skipped if the VM is still running at the scheduled time without shutdown permission."
          : "A full backup requires a fully stopped VM or a running VM with shutdown permission.",
      );
    }
    if (draft.capture?.startsWith("incremental-"))
      reasons.push(
        "Incremental schedules create a full base first, then preserve all dependent points. Missing checkpoints or incomplete captures pause continuation. QCOW2 disks and an empty snapshot inventory are required.",
      );
    for (const reason of reasons)
      conditions.append(el("p", t(reason), "avm-guidance avm-blocked"));
  }
  showConditions();
  section.append(conditions);
  const keep = input(String(draft.keep ?? 3), "number");
  if (snapshot) {
    keep.min = "1";
    keep.max = "62";
    keep.step = "1";
    keep.required = true;
    section.append(field("Managed snapshots to keep", keep));
  } else {
    const capture = el("select");
    for (const [v, k] of backupModes) {
      const opt = el("option", t(k));
      opt.value = v;
      capture.append(opt);
    }
    capture.value = draft.capture || "";
    capture.onchange = () => {
      if (capture.value) draft.capture = capture.value;
      else delete draft.capture;
      showConditions();
    };
    section.append(field("Scheduled capture mode", capture));
  }
  section.append(
    timingFields(draft, snapshot),
    el(
      "p",
      t(
        "The first occurrence of a repeated local time runs once. A nonexistent local time is skipped. Changing a schedule takes effect at a future occurrence.",
      ),
    ),
    el(
      "p",
      t(
        snapshot
          ? "Saving this policy preserves existing snapshots until the next successful creation. Removing the policy turns off automatic cleanup."
          : "Set the number of successful backups to keep in the Backups tab. Capacity is checked before each backup.",
      ),
    ),
  );
  if (!settings.enabled || !settings.allowChanges)
    section.append(
      el(
        "p",
        t(
          "Schedules are paused while the service or experimental VM changes are disabled.",
        ),
        "avm-warning",
      ),
    );
  section.append(
    button(snapshot ? "Save snapshot policy" : "Save backup schedule", () =>
      action(async () => {
        if (!draft.time || !draft.timezone || draft.weekdays.length === 0)
          throw Error(t("Select a time, timezone and at least one weekday."));
        if (snapshot) {
          if (!keep.checkValidity())
            throw Error(t("Choose a retention count between 1 and 62."));
          draft.keep = keep.valueAsNumber;
        }
        const next = structuredClone(settings);
        const schedules = next[key] || [];
        const index = schedules.findIndex((s) => s.vmId === vm.uuid);
        if (index >= 0) schedules[index] = draft;
        else schedules.push(draft);
        next[key] = schedules;
        await save(next);
      }),
    ),
  );
  if (existing)
    section.append(
      button(
        snapshot ? "Remove snapshot policy" : "Remove backup schedule",
        () =>
          action(async () => {
            const next = structuredClone(settings);
            next[key] = (next[key] || []).filter((s) => s.vmId !== vm.uuid);
            if (!next[key].length) delete next[key];
            await save(next);
          }),
      ),
    );
  const layout = el("div", "", "avm-automation-panels");
  layout.append(
    section,
    scheduleActivity(
      vm.uuid,
      snapshot ? "snapshot" : "backup",
      existing,
      openTask,
    ),
  );
  return layout;
}
