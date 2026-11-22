// SPDX-License-Identifier: GPL-2.0-only
import { button, el, field, input } from "./dom";
import { t } from "./i18n";
import { scheduleActivity } from "./schedule-status";
import { timingFields, withSchedule } from "./schedules";
import type { BackupSchedule, Settings, VM } from "./types";

export function restoreTestEditor(
  vm: VM,
  settings: Settings,
  save: (s: Settings) => Promise<void>,
  action: (f: () => Promise<void>) => Promise<void>,
  openTask?: (id: string) => void,
) {
  const all = settings.restoreTestSchedules || [];
  const saved = all.find((s) => s.vmId === vm.uuid);
  const draft: BackupSchedule = structuredClone(
    saved || {
      vmId: vm.uuid,
      capture: "restore-external",
      enabled: false,
      weekdays: [0],
      time: "03:00",
      timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC",
      windowMinutes: 120,
      maxAgeDays: 7,
    },
  );
  const pane = el("div", "", "avm-automation-panels"),
    card = el("section", "", "avm-card");
  const source = el("select");
  for (const target of (settings.backupTargets || []).filter(
    (v) => v.kind === "s3",
  )) {
    const option = el("option", target.name);
    option.value = target.id;
    option.selected = target.id === draft.destination;
    source.append(option);
  }
  const checks = el("select");
  for (const [id, label] of [
    ["", "Guest agent boot check"],
    ["windows-secure", "Windows Secure Boot, TPM and BitLocker"],
  ]) {
    const opt = el("option", t(label));
    opt.value = id;
    opt.selected = (draft.check || "") === id;
    checks.append(opt);
  }
  const age = input(String(draft.maxAgeDays), "number"),
    window = input(String(draft.windowMinutes), "number");
  age.min = "1";
  age.max = "365";
  window.min = "1";
  window.max = "720";
  card.append(
    el("h3", t("Scheduled restore tests")),
    el("p", vm.name),
    el(
      "p",
      t(
        "Boot an isolated temporary VM from the newest eligible full backup at this destination. A successful guest check and cleanup complete the test.",
      ),
    ),
    field("External backup source", source),
    field("Maximum backup age in days", age),
    field("Guest verification", checks),
    timingFields(draft),
    field("Verification window in minutes", window),
    el(
      "p",
      t(
        "A busy worker can start the test during this window. If proof is missing at the deadline, the schedule becomes overdue. A test already running may finish after the deadline.",
      ),
    ),
    el(
      "p",
      t(
        settings.notifications
          ? "Unraid sends a warning when overdue and a recovery notice after a successful scheduled test."
          : "Native notifications are disabled. Enable them in Settings to receive overdue and recovery notices.",
      ),
    ),
  );
  const blocked =
    !source.options.length ||
    !settings.stateDirectory ||
    !settings.restoreDirectory;
  if (blocked)
    card.append(
      el(
        "p",
        t(
          "Configure an S3 destination, operation directory and restore directory first.",
        ),
        "avm-guidance avm-blocked",
      ),
    );
  function others() {
    return (settings.restoreTestSchedules || []).filter(
      (s) => s.vmId !== vm.uuid,
    );
  }
  const submit = button("Save restore test schedule", () =>
    action(async () => {
      if (!source.value || !age.reportValidity() || !window.reportValidity())
        return;
      await save({
        ...settings,
        restoreTestSchedules: withSchedule(all, {
          ...draft,
          destination: source.value,
          check: checks.value,
          maxAgeDays: age.valueAsNumber,
          windowMinutes: window.valueAsNumber,
        }),
      });
    }),
  );
  age.required = true;
  window.required = true;
  submit.disabled = blocked;
  submit.dataset.navFocus = "save-restore-test/" + vm.uuid;
  card.append(submit);
  if (saved)
    card.append(
      button("Remove restore test schedule", () =>
        action(() => save({ ...settings, restoreTestSchedules: others() })),
      ),
    );
  pane.append(card, scheduleActivity(vm.uuid, "restore", saved, openTask));
  return pane;
}
