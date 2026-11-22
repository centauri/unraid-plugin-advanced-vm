// SPDX-License-Identifier: GPL-2.0-only
import {hostRecords, recordsReady} from "./host-records";
import { vmScheduleKinds, vmSchedulerItem, vmSchedules, selectedSchedulerItem, scheduleKey, unavailableSchedule, type SchedulerSelection } from "./schedule-selection";
import { scheduleRecovery } from "./schedule-recovery";
import { vmScheduleEditors } from "./vm-schedule-editors";
import { button, el, field, input } from "./dom";
import { t } from "./i18n";
import { sectionMenu, type Section } from "./sections";
import {
  backupModes,
  scheduleTime,
  scheduleEditor,
  timingFields,
} from "./schedules";
import type { BackupSchedule, Settings, VM } from "./types";

export function backupScheduler(
  vms: VM[],
  settings: Settings,
  selection: SchedulerSelection,
  save: (next: Settings, onSaved?: () => void) => Promise<void>,
  action: (fn: () => Promise<void>) => Promise<void>,
  openVM: (vm: VM, key: string, area?: "Backups" | "Automation") => void,
  changed: (initial: boolean) => void,
  back: () => void,
) {
  const workspace = hostRecords("Backup scheduler");
  workspace.root.classList.add("avm-scheduler");
  workspace.heading.append(button("Back to backup management", back, "avm-link"));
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
    await save(next, () => { selection.key = key; });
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
    const pane = el("div", "", "avm-schedule-editor");
    const heading = el("header", "", "avm-device-heading");
    const memberSummary = el("p");
    heading.append(el("h3", group || t("New shared schedule")), memberSummary);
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
      el("h4", t(group ? "Shared backup schedule" : "Settings")),
      field("Schedule name", name),
      timingFields(draft),
      field("Scheduled capture mode", mode),
    );
    const targets = el("section", "", "avm-card avm-schedule-targets");
    targets.append(
      el("h4", t("Selected VMs")),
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
    memberSummary.setAttribute("aria-live", "polite");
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
        // Keep links made before stable IDs were stored, including across a rename.
        const id = group ? scheduleKey(members[0]) : "shared:" + Array.from(
          crypto.getRandomValues(new Uint8Array(16)), b => b.toString(16).padStart(2, "0"),
        ).join("");
        function updated(vmId: string): BackupSchedule {
          const schedule = { ...draft, vmId, group: title };
          if (!group || group !== title || draft.groupId) schedule.groupId = id;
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
        await persist({ ...settings, backupSchedules: rows }, id);
      }),
    );
    submit.dataset.navFocus = "save-shared-schedule";
    const recovery = el("div");
    function drawRecovery() {
      recovery.replaceChildren(scheduleRecovery(
        [...selected].map((id) => ({ label: label(id), vm: vmById.get(id) })),
        mode.value, settings, () => {
          mode.value = "";
          mode.dispatchEvent(new Event("change", { bubbles: true }));
          mode.focus();
        },
      ));
    }
    mode.addEventListener("change", drawRecovery);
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
      const sample = ids.slice(0, 3).map(label).join(", ");
      memberSummary.textContent = [t("Selected VMs") + " · " + ids.length, sample, ids.length > 3 ? "+" + (ids.length - 3) : ""].filter(Boolean).join(" · ");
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
      if (vm && !vm.error && schedule && members.some(m => m.vmId === id)) {
        const link = button("Open VM schedule", () => openVM(vm, "schedule:" + scheduleKey(schedule)), "avm-link");
        link.dataset.navFocus = "schedule-member/" + vm.uuid;
        row.append(link);
      }
      check.onchange = () => {
        if (check.checked) selected.add(id);
        else selected.delete(id);
        replace.checked = false;
        drawRecovery();
        conditions();
      };
      list.append(row);
    }
    form.addEventListener("input", conditions);
    form.addEventListener("change", conditions);
    replace.onchange = conditions;
    targets.append(list);
    const footer = el("div", "", "avm-schedule-footer");
    footer.append(reason, consent, submit);
    drawRecovery();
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
      footer.append(remove, confirm);
    }
    conditions();
    pane.append(heading, form, targets, footer, recovery);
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
      key: scheduleKey(members[0]),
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
        const pane = el("section");
        if (vm && !vm.error) {
          pane.append(el("h3", label(s.vmId)), scheduleEditor(vm, settings, save, action),
            button("Open VM schedule", () => openVM(vm, "schedule:" + scheduleKey(s))));
        } else {
          pane.append(el("h3", label(s.vmId)), el("p", scheduleTime(s)),
            scheduleRecovery([{ label: label(s.vmId) }], s.capture, settings));
        }
        return pane;
      },
    });
  }
  for (const kind of vmScheduleKinds) {
    const { section, centralTitle, icon, settings: records } = vmSchedules[kind];
    function ownerEditor(owner?: string) {
      const pane = el("section"),
        choose = el("select"),
        host = el("div");
      for (const vm of vms.filter((v) => !v.error)) {
        const spec = settings[records]?.find(s => s.vmId === vm.uuid.toLowerCase());
        const option = el(
          "option",
          label(vm.uuid.toLowerCase()) +
            (spec
              ? " · " +
                (spec.enabled ? scheduleTime(spec) : t("Schedule disabled"))
              : ""),
        );
        option.value = vm.uuid.toLowerCase();
        choose.append(option);
      }
      const current = owner || selection.owners[section];
      if (current && !Array.from(choose.options).some(option => option.value === current)) {
        const missing = el("option", t("VM unavailable") + " · " + current);
        missing.value = current;
        missing.disabled = true;
        choose.append(missing);
      }
      if (current) choose.value = current;
      choose.dataset.navFocus = "scheduler-owner/" + section;
      const draw = () => {
        selection.owners[section] = choose.value;
        const vm = vmById.get(choose.value);
        if (!vm || vm.error) {
          host.replaceChildren(el("p", t("VM unavailable")));
          return;
        }
        const link = button("Open VM schedule", () => openVM(vm, kind, "Automation"), "avm-link");
        link.dataset.navFocus = section + "/" + choose.value;
        host.replaceChildren(link, vmScheduleEditors[kind](vm, settings, save, action));
      };
      choose.onchange = () => {
        selection.owners[section] = choose.value;
        changed(false);
        renderMenu();
        workspace.detail.querySelector<HTMLElement>("[data-nav-focus=" + CSS.escape(choose.dataset.navFocus!) + "]")?.focus({preventScroll:true});
      };
      draw();
      pane.append(field("Virtual machine", choose), host);
      return pane;
    }
    const stored = settings[records] || [];
    const ownerKey = (id: string) => section + ":" + id.toLowerCase();
    items.push({
      key: section, title: t(centralTitle), icon,
      // The category opens the same editor as its first or last selected VM.
      resolveKey: () => ownerKey(selection.owners[section] || vms.find(vm => !vm.error)?.uuid || ""),
      open: () => ownerEditor(),
    });
    for (const policy of stored) {
      items.push({
        key: ownerKey(policy.vmId), title: label(policy.vmId), icon, child:true,
        detail: t(vmSchedules[kind].title) + " · " + (policy.enabled ? scheduleTime(policy) : t("Schedule disabled")),
        open: () => ownerEditor(policy.vmId),
      });
    }
  }
  if (!items.some(item => item.key === selection.key))
    items.unshift(unavailableSchedule(selection.key));
  function renderMenu() {
    const key = selectedSchedulerItem(selection);
    const pane = sectionMenu("Backup schedules", items, items.some(item => item.key === key) ? key : selection.key, (key, initial) => {
      selection.key = vmSchedulerItem(key)?.section || key;
      changed(initial);
    }, false, workspace.rail);
    workspace.detail.replaceChildren(pane);
  }
  renderMenu();
  recordsReady(workspace.root);
  return workspace.root;
}
