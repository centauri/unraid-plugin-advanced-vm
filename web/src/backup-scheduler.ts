// SPDX-License-Identifier: GPL-2.0-only
import { button, el, field, input } from "./dom";
import { t } from "./i18n";
import { sectionMenu, type Section } from "./sections";
import {
  backupModes,
  scheduleTime,
  timingFields,
  copyScheduleEditor,
} from "./schedules";
import type { BackupSchedule, Settings, VM } from "./types";

export function backupScheduler(
  vms: VM[],
  settings: Settings,
  selection: { key: string; copyVM?: string },
  save: (next: Settings) => Promise<void>,
  action: (fn: () => Promise<void>) => Promise<void>,
  openVM: (vm: VM) => void,
  back: () => void,
) {
  const schedules = settings.backupSchedules || [];
  const groups = new Map<string, BackupSchedule[]>();
  for (const s of schedules) {
    if (!s.group) continue;
    const members = groups.get(s.group) || [];
    members.push(s);
    groups.set(s.group, members);
  }
  const vmById = new Map(vms.map((vm) => [vm.uuid.toLowerCase(), vm]));
  const assigned = new Map(schedules.map((s) => [s.vmId, s]));
  const names = vms.map((vm) => vm.name);
  function label(id: string) {
    const name = vmById.get(id)?.name;
    if (!name) return id;
    return names.indexOf(name) === names.lastIndexOf(name)
      ? name
      : name + " · " + id;
  }
  async function persist(next: Settings, key: string) {
    const previous = selection.key;
    selection.key = key;
    try {
      await save(next);
    } catch (err) {
      selection.key = previous;
      throw err;
    }
  }
  function editor(group?: string) {
    const members = group ? groups.get(group)! : [];
    const selected = new Set(members.map((s) => s.vmId));
    const draft: BackupSchedule = structuredClone(
      members[0] || {
        vmId: "",
        enabled: false,
        time: "03:00",
        timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC",
        weekdays: [0, 1, 2, 3, 4, 5, 6],
      },
    );
    const pane = el("div", "", "avm-hardware");
    const form = el("section", "", "avm-card");
    const name = input(group || "");
    name.maxLength = 64;
    const mode = el("select");
    for (const [value, title] of backupModes) {
      const option = el("option", t(title));
      option.value = value;
      mode.append(option);
    }
    mode.value = draft.capture || "";
    form.append(
      el("h3", t(group ? "Shared backup schedule" : "New shared schedule")),
      field("Schedule name", name),
      timingFields(draft),
      field("Scheduled capture mode", mode),
    );
    const targets = el("section", "", "avm-card");
    targets.append(
      el("h3", t("Selected VMs")),
      el(
        "p",
        t(
          "Backups run one VM at a time. Each VM uses its own downtime and retention policy.",
        ),
      ),
    );
    const list = el("div", "", "avm-schedule-members");
    const reason = el("p", "", "avm-guidance");
    const replace = input("", "checkbox");
    const consent = field(
      "Replace the individual schedules for the selected VMs",
      replace,
    );
    const count = el("p");
    count.setAttribute("aria-live", "polite");
    const submit = button("Save shared schedule", () =>
      action(async () => {
        const title = name.value.trim();
        if (
          !title ||
          [...groups.keys()].some(
            (n) => n !== group && n.toLowerCase() === title.toLowerCase(),
          )
        )
          throw Error(t("Choose a unique schedule name."));
        if (
          !selected.size ||
          !draft.time ||
          !draft.timezone ||
          !draft.weekdays.length
        )
          throw Error(
            t("Select VMs, a time, a timezone and at least one weekday."),
          );
        if (!consent.hidden && !replace.checked)
          throw Error(
            t("Confirm replacement of the selected individual schedules."),
          );
        function updated(vmId: string): BackupSchedule {
          const schedule = { ...draft, vmId, group: title };
          if (mode.value) schedule.capture = mode.value;
          else delete schedule.capture;
          return schedule;
        }
        const rows = schedules.flatMap((s) => {
          if (selected.has(s.vmId)) return [updated(s.vmId)];
          return group && s.group === group ? [] : [s];
        });
        for (const vmId of selected) {
          if (!assigned.has(vmId)) rows.push(updated(vmId));
        }
        await persist({ ...settings, backupSchedules: rows }, "group:" + title);
      }),
    );
    function conditions() {
      const ids = [...selected];
      const singles = ids.filter(
        (id) => assigned.has(id) && !assigned.get(id)?.group,
      );
      const reasons: string[] = [];
      if (!settings.stateDirectory)
        reasons.push(
          t("Select an operation state directory in Storage settings."),
        );
      if (draft.enabled && !settings.backupDirectory)
        reasons.push(t("Select a backup directory in Storage settings."));
      if (draft.enabled && (!settings.enabled || !settings.allowChanges))
        reasons.push(
          t(
            "Schedules are paused while the service or experimental VM changes are disabled.",
          ),
        );
      if (!mode.value) {
        const blocked = ids.filter(
          (id) =>
            vmById.get(id)?.state === "running" &&
            !settings.backupShutdownSeconds?.[id],
        );
        if (blocked.length)
          reasons.push(
            t("Running VMs without shutdown permission") +
              " · " +
              blocked.map(label).join(", "),
          );
      }
      if (mode.value.startsWith("incremental-"))
        reasons.push(
          t(
            "Incremental schedules create a full base first, then preserve all dependent points. Missing checkpoints or incomplete captures pause continuation. QCOW2 disks and an empty snapshot inventory are required.",
          ),
        );
      if (singles.length)
        reasons.push(
          t("Individual schedules to replace") +
            " · " +
            singles.map(label).join(", "),
        );
      reason.textContent = reasons.join("\n");
      consent.hidden = !singles.length;
      count.textContent = t("Selected VMs") + " · " + ids.length;
      submit.disabled =
        !ids.length ||
        !name.value.trim() ||
        !draft.weekdays.length ||
        !draft.time ||
        !draft.timezone ||
        !settings.stateDirectory ||
        (draft.enabled && !settings.backupDirectory) ||
        (!!singles.length && !replace.checked);
    }
    // Include saved members even when the host temporarily cannot inventory them.
    for (const id of [...new Set([...vmById.keys(), ...selected])].sort(
      (a, b) => label(a).localeCompare(label(b)) || a.localeCompare(b),
    )) {
      const vm = vmById.get(id),
        schedule = assigned.get(id);
      const check = input("", "checkbox");
      check.checked = selected.has(id);
      check.disabled =
        (!!schedule?.group && schedule.group !== group) ||
        (!!vm?.error && !check.checked);
      const row = el("div", "", "avm-schedule-member");
      const item = el("label");
      item.append(check, document.createTextNode(label(id)));
      row.append(item);
      if (schedule?.group && schedule.group !== group)
        row.append(
          el("small", t("Shared backup schedule") + " · " + schedule.group),
        );
      else if (!vm || vm.error) row.append(el("small", t("VM unavailable")));
      else if (schedule && !schedule.group)
        row.append(
          el(
            "small",
            t("Individual schedule") + " · " + scheduleTime(schedule),
          ),
        );
      if (vm && !vm.error && members.some((m) => m.vmId === id))
        row.append(button("Open VM schedule", () => openVM(vm), "avm-link"));
      check.onchange = () => {
        if (check.checked) selected.add(id);
        else selected.delete(id);
        replace.checked = false;
        conditions();
      };
      list.append(row);
    }
    form.addEventListener("input", conditions);
    form.addEventListener("change", conditions);
    replace.onchange = conditions;
    targets.append(list, count, reason, consent, submit);
    if (group) {
      const confirm = el("div");
      const remove = button("Remove shared schedule", () => {
        confirm.replaceChildren(
          el(
            "p",
            t(
              "Remove this schedule for all its members? Existing backups are kept.",
            ),
          ),
          button("Confirm removal", () =>
            action(async () => {
              const next = {
                ...settings,
                backupSchedules: schedules.filter((s) => s.group !== group),
              };
              if (!next.backupSchedules.length)
                delete (next as Settings).backupSchedules;
              await persist(next, "new");
            }),
          ),
          button("Cancel", () => confirm.replaceChildren()),
        );
      });
      targets.append(remove, confirm);
    }
    conditions();
    pane.append(form, targets);
    return pane;
  }

  const items: Section[] = [
    {
      key: "new",
      title: t("New shared schedule"),
      icon: "plus",
      open: () => editor(),
    },
  ];
  for (const [name, members] of groups) {
    items.push({
      key: "group:" + name,
      title: name,
      icon: "calendar",
      detail: [
        t("Selected VMs") + " · " + members.length,
        members[0].enabled ? scheduleTime(members[0]) : t("Schedule disabled"),
      ].join(" · "),
      open: () => editor(name),
    });
  }
  for (const s of schedules.filter((s) => !s.group)) {
    const vm = vmById.get(s.vmId);
    items.push({
      key: "vm:" + s.vmId,
      title: label(s.vmId),
      icon: "desktop",
      detail: t("Individual schedule"),
      open: () => {
        const pane = el("section", "", "avm-card");
        pane.append(
          el("h3", label(s.vmId)),
          el("p", scheduleTime(s)),
          el("p", t(s.enabled ? "Schedule enabled" : "Schedule disabled")),
        );
        if (vm && !vm.error)
          pane.append(button("Open VM schedule", () => openVM(vm)));
        else pane.append(el("p", t("VM unavailable")));
        return pane;
      },
    });
  }
  items.push({
    key: "copies",
    title: t("Scheduled external copies"),
    icon: "cloud-upload",
    open: () => {
      const pane = el("section"),
        choose = el("select"),
        host = el("div");
      for (const vm of vms.filter((v) => !v.error)) {
        const spec = settings.copySchedules?.find((s) => s.vmId === vm.uuid);
        const option = el(
          "option",
          vm.name +
            (spec
              ? " · " +
                (spec.enabled ? scheduleTime(spec) : t("Schedule disabled"))
              : ""),
        );
        option.value = vm.uuid;
        choose.append(option);
      }
      const draw = () => {
        const vm = vmById.get(choose.value);
        host.replaceChildren(
          vm
            ? copyScheduleEditor(vm, settings, save, action)
            : el("p", t("VM unavailable")),
        );
      };
      if (selection.copyVM && vmById.has(selection.copyVM))
        choose.value = selection.copyVM;
      choose.onchange = () => {
        selection.copyVM = choose.value;
        draw();
      };
      draw();
      pane.append(field("Virtual machine", choose), host);
      return pane;
    },
  });
  const root = el("section");
  root.append(
    button("Back to backup management", back),
    el("h2", t("Backup scheduler")),
    sectionMenu(
      "Backup schedules",
      items,
      selection.key,
      (key) => (selection.key = key),
    ),
  );
  return root;
}
