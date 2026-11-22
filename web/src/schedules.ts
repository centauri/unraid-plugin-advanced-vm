// SPDX-License-Identifier: GPL-2.0-only
import { scheduleKey } from "./schedule-selection";
import { scheduleRecovery } from "./schedule-recovery";
import { plannerDestinations } from "./planner-destinations";
import { scheduleActivity } from "./schedule-status";
import { button, el, field, input } from "./dom";
import { t } from "./i18n";
import type { Settings, VM, BackupSchedule } from "./types";
// Updating one VM's time must not move its row or rewrite an unchanged configuration.
export function withSchedule(records: BackupSchedule[], draft: BackupSchedule) {
  const i = records.findIndex(row => row.vmId === draft.vmId);
  if (i === -1) return [...records, draft];
  const next = records.slice();
  next[i] = draft;
  return next;
}

export const weekdays = [
  "Sunday",
  "Monday",
  "Tuesday",
  "Wednesday",
  "Thursday",
  "Friday",
  "Saturday",
];
export function timingFields(
  draft: BackupSchedule,
  snapshot = false,
  copy = false,
) {
  const section = el("div", "", "avm-timing-fields");
  const restore = draft.capture === "restore-external";
  const enabled = input("", "checkbox");
  enabled.checked = draft.enabled;
  enabled.onchange = () => (draft.enabled = enabled.checked);
  const time = input(draft.time, "time");
  time.oninput = () => (draft.time = time.value);
  const zone = input(draft.timezone);
  zone.oninput = () => (draft.timezone = zone.value);
  section.append(
    field(
      restore
        ? "Enable this restore test schedule"
        : snapshot
          ? "Enable this snapshot schedule"
          : copy
            ? "Enable this copy schedule"
            : "Enable this backup schedule",
      enabled,
    ),
    field(
      restore
        ? "Restore test time"
        : snapshot
          ? "Snapshot time"
          : copy
            ? "Copy time"
            : "Backup time",
      time,
    ),
    field("IANA timezone", zone),
  );
  const days = el("fieldset", "", "avm-weekdays");
  days.append(
    el(
      "legend",
      t(
        restore
          ? "Restore test weekdays"
          : snapshot
            ? "Snapshot weekdays"
            : "Backup weekdays",
      ),
    ),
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
  openShared?: (key: string) => void,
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
    section.append(scheduleRecovery([{ label: vm.name, vm }], existing.capture, settings));
    if (openShared && existing.capture && vm.backupProfile?.full &&
      settings.backupShutdownSeconds?.[vm.uuid] && (settings.bitLockerVMs?.[vm.uuid] || vm.saved.tpm || vm.saved.nvram || vm.saved.firmware === "efi")) {
      section.append(button("Review stopped full backup in shared schedule", () => openShared(scheduleKey(existing))));
    }
    if (openShared) {
      const link = button("Open shared schedule", () => openShared(scheduleKey(existing)));
      link.dataset.navFocus = "shared-schedule/" + vm.uuid;
      section.append(link);
    }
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
    const recovery = el("div");
    const redraw = () => {
      recovery.replaceChildren(scheduleRecovery([{ label: vm.name, vm }], capture.value, settings, () => {
        capture.value = "";
        capture.dispatchEvent(new Event("change"));
        capture.focus();
      }));
    };
    capture.onchange = () => {
      if (capture.value) draft.capture = capture.value;
      else delete draft.capture;
      showConditions();
      redraw();
    };
    redraw();
    section.append(field("Scheduled capture mode", capture), recovery);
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
  const submit = button(snapshot ? "Save snapshot policy" : "Save backup schedule", () =>
    action(async () => {
      if (!draft.time || !draft.timezone || draft.weekdays.length === 0)
        throw Error(t("Select a time, timezone and at least one weekday."));
      if (snapshot) {
        if (!keep.checkValidity())
          throw Error(t("Choose a retention count between 1 and 62."));
        draft.keep = keep.valueAsNumber;
      }
      const next = structuredClone(settings);
      next[key] = withSchedule(next[key] || [], draft);
      await save(next);
    }),
  );
  submit.dataset.navFocus = (snapshot ? "save-snapshot/" : "save-backup/") + vm.uuid;
  section.append(submit);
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

export function copyScheduleEditor(
  vm: VM,
  settings: Settings,
  save: (s: Settings) => Promise<void>,
  action: (f: () => Promise<void>) => Promise<void>,
  openTask?: (id: string) => void,
) {
  const records = settings.copySchedules || [];
  const saved = records.find((s) => s.vmId === vm.uuid);
  const draft: BackupSchedule = structuredClone(
    saved || {
      vmId: vm.uuid,
      capture: "copy-external",
      enabled: false,
      time: "05:00",
      timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC",
      weekdays: [0, 1, 2, 3, 4, 5, 6],
    },
  );
  const card = el("section", "", "avm-card");
  const destination = el("select");
  const targets = () => [
    ...(settings.backupTargets || []).map((target) => ({
      mode: "copy-external",
      id: target.id,
      label: target.name,
    })),
    ...(settings.hosts || []).map((peer) => ({
      mode: "copy-remote",
      id: peer.label,
      label: peer.label,
    })),
  ];
  let choices = targets();
  const drawChoices = (mode?: string, id?: string) => {
    choices = targets();
    destination.replaceChildren();
    for (const [i, target] of choices.entries()) {
      const option = el("option", target.label);
      option.value = String(i);
      option.selected = target.mode === mode && target.id === id;
      destination.append(option);
    }
  };
  drawChoices(draft.capture, draft.destination);
  const selected = () => choices[destination.selectedIndex];
  const manager = plannerDestinations(settings, selected, (item) => {
    drawChoices(item.mode, item.id);
    manager.sync();
    update();
  });
  destination.onchange = manager.sync;
  card.append(
    el("h3", t("Scheduled external copy")),
    el("p", vm.name),
    el(
      "p",
      t(
        "Copy the latest completed local full backup at this time. A copy already present at the destination is skipped.",
      ),
    ),
    field("Copy destination", destination),
    manager.root,
    timingFields(draft, false, true),
  );
  const currentRecords = () => {
    const all = settings.copySchedules || [];
    if (
      JSON.stringify(all.find((s) => s.vmId === vm.uuid)) !==
      JSON.stringify(saved)
    )
      throw Error(t("Destination settings changed. Reload before testing."));
    return all;
  };
  const submit = button("Save copy schedule", () =>
    action(async () => {
      const target = selected();
      if (!target || !draft.time || !draft.timezone || !draft.weekdays.length)
        throw Error(t("Choose a destination, time, timezone and weekday."));
      await save({
        ...settings,
        copySchedules: withSchedule(currentRecords(), { ...draft, capture: target.mode, destination: target.id }),
      });
    }),
  );
  submit.dataset.navFocus = "save-copy/" + vm.uuid;
  const hint = el(
    "p",
    t("Configure a paired host, NAS share or S3 bucket first."),
    "avm-guidance",
  );
  function update() {
    hint.hidden = choices.length > 0;
    submit.disabled =
      !choices.length || !settings.stateDirectory || !settings.backupDirectory;
  }
  update();
  card.append(hint);
  if (!settings.stateDirectory || !settings.backupDirectory)
    card.append(
      el(
        "p",
        t(
          "Configure the backup directory and operation state directory first.",
        ),
        "avm-guidance",
      ),
    );
  card.append(submit);
  if (saved)
    card.append(
      button("Remove copy schedule", () =>
        action(() =>
          save({
            ...settings,
            copySchedules: currentRecords().filter((s) => s.vmId !== vm.uuid),
          }),
        ),
      ),
    );
  const pane = el("div", "", "avm-automation-panels");
  pane.append(card, scheduleActivity(vm.uuid, "copy", saved, openTask));
  return pane;
}
