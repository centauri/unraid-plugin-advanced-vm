// SPDX-License-Identifier: GPL-2.0-only
import { button, el } from "./dom";
import { t } from "./i18n";
import { sectionMenu, type Section } from "./sections";
import { centralScheduleLink, vmScheduleKinds, vmSchedules, vmScheduleItem, unavailableSchedule } from "./schedule-selection";
import { startupEditor } from "./provisioning";
import { vmScheduleEditors } from "./vm-schedule-editors";
import { scheduleEditor } from "./schedules";
import type { VM, Settings } from "./types";

type Rules = NonNullable<Settings["startupRules"]>;
const checks: Record<string, string> = {
  running: "Running state",
  agent: "Guest agent",
  tcp: "TCP port",
  http: "HTTP success response",
};

function startupBlocker(id: string, vms: VM[], rules: Rules) {
  const visited = new Set<string>(),
    pending = [id];
  while (pending.length) {
    const next = pending.pop()!;
    if (visited.has(next)) continue;
    visited.add(next);
    const vm = vms.find((v) => v.uuid === next);
    if (!vm || vm.error)
      return t("VM unavailable") + " · " + (vm?.name || next);
    if (!rules[next])
      return t("No startup policy configured") + " · " + vm.name;
    if (vm.nativeAutostart)
      return (
        t(
          "Disable native autostart in VM Manager before using plugin startup.",
        ) +
        " " +
        vm.name
      );
    if (!["running", "shut off"].includes(vm.state))
      return (
        t("Startup requires a running or fully stopped VM.") +
        " " +
        vm.name +
        " · " +
        t(vm.state)
      );
    pending.push(...(rules[next].after || []));
  }
  return "";
}

export function automationView(
  vm: VM,
  vms: VM[],
  s: Settings,
  selection: { key: string },
  save: (s: Settings) => Promise<void>,
  action: (f: () => Promise<void>) => Promise<void>,
  done: () => Promise<void>,
  openTask: (id: string) => void,
  openPolicy: (vm: VM) => void,
  openBackupManagement: () => void,
  openScheduler: (key: string) => void,
  changed: (initial: boolean) => void,
  navigationSlot: HTMLElement,
) {
  const rules = s.startupRules || {},
    rule = rules[vm.uuid];
  const items: Section[] = [];
  const backupItem = vmScheduleItem(s, vm.uuid);
  if (selection.key === "backup") selection.key = backupItem;
  const backup = s.backupSchedules?.find(row => row.vmId === vm.uuid);
  items.push({
    key: backupItem, title: t("Backup schedule"), icon: "calendar",
    detail: backup?.enabled ? [backup.group, backup.time, backup.timezone].filter(Boolean).join(" · ")
      : t(backup ? "Schedule disabled" : "Not configured"),
    open: () => {
      const editor = scheduleEditor(vm, s, save, action, false, openTask, openScheduler, vms);
      editor.querySelector("section")?.append(button("Open in backup management", openBackupManagement));
      return editor;
    },
  });
  for (const kind of vmScheduleKinds) {
    const { title, icon, settings: records } = vmSchedules[kind];
    const spec = s[records]?.find(row => row.vmId === vm.uuid);
    items.push({
      key: kind, title: t(title), icon,
      detail: spec?.enabled ? spec.time + " · " + spec.timezone : t(spec ? "Schedule disabled" : "Not configured"),
      open: () => {
        const pane = el("section");
        pane.append(centralScheduleLink(kind, vm.uuid, openScheduler), vmScheduleEditors[kind](vm, s, save, action, openTask));
        return pane;
      },
    });
  }
  items.push({
    key: "startup",
    title: t("Startup dependencies"),
    icon: "sitemap",
    detail: t(
      !rule
        ? "Not configured"
        : rule.onArrayStart
          ? "On array start"
          : "Manual startup",
    ),
    open: () =>
      startupEditor(
        vm,
        vms,
        s,
        save,
        done,
        rule ? startupBlocker(vm.uuid, vms, rules) : "",
      ),
  });
  for (const id of rule?.after || []) {
    const parent = vms.find((v) => v.uuid === id),
      required = rules[id];
    items.push({
      key: "after:" + id,
      title: parent?.name || id,
      detail: t("Prerequisite VM") + " · " + t(parent?.state || "unavailable"),
      icon: "level-up",
      open: () => {
        const card = el("section", "", "avm-card"),
          rows = el("dl", "", "avm-snapshot-meta");
        card.append(el("h3", parent?.name || id));
        for (const [k, v] of [
          ["Required by", vm.name],
          ["VM state", t(parent?.state || "unavailable")],
          ["VM UUID", id],
          [
            "Native autostart",
            parent?.nativeAutostart === undefined
              ? t("unavailable")
              : t(parent.nativeAutostart ? "Enabled" : "Disabled"),
          ],
          ["Readiness check", t(checks[required?.ready] || "unavailable")],
          ["Guest address", required?.address],
          [
            "Readiness timeout in seconds",
            required && String(required.timeout),
          ],
        ])
          if (v) rows.append(el("dt", t(k!)), el("dd", v));
        card.append(rows);
        const reason = startupBlocker(id, vms, rules);
        if (reason) card.append(el("p", reason, "avm-guidance avm-blocked"));
        else
          card.append(
            el(
              "p",
              t(
                "The startup task checks this VM’s readiness before starting its dependent.",
              ),
            ),
          );
        if (parent && !parent.error)
          card.append(
            button("Open prerequisite startup settings", () =>
              openPolicy(parent),
            ),
          );
        return card;
      },
    });
  }
  if (selection.key.startsWith("schedule:") && selection.key !== backupItem)
    items.unshift(unavailableSchedule(selection.key, {settings:s, vmId:vm.uuid}));
  const menu = sectionMenu(
    "Automation items",
    items,
    selection.key,
    (key, initial) => { selection.key = key; changed(initial); }, false, navigationSlot,
  );
  menu.classList.add("avm-devices");
  return menu;
}
