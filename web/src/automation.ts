// SPDX-License-Identifier: GPL-2.0-only
import { button, el } from "./dom";
import { t } from "./i18n";
import { sectionMenu, type Section } from "./sections";
import { startupEditor } from "./provisioning";
import { scheduleEditor, copyScheduleEditor } from "./schedules";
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
  openShared: (name: string) => void,
) {
  const rules = s.startupRules || {},
    rule = rules[vm.uuid];
  const items: Section[] = [];
  for (const snapshot of [false, true]) {
    const schedule = (snapshot ? s.snapshotSchedules : s.backupSchedules)?.find(
      (r) => r.vmId === vm.uuid,
    );
    items.push({
      key: snapshot ? "snapshot" : "backup",
      title: t(snapshot ? "Snapshot schedule" : "Backup schedule"),
      icon: snapshot ? "camera" : "calendar",
      detail: schedule?.enabled
        ? [schedule.group, schedule.time, schedule.timezone].filter(Boolean).join(" · ")
        : t(schedule ? "Schedule disabled" : "Not configured"),
      open: () => {
        const editor = scheduleEditor(vm, s, save, action, snapshot, openTask, openShared, vms);
        if (!snapshot) editor.querySelector("section")?.append(button("Open in backup management", openBackupManagement));
        return editor;
      },
    });
  }
  const copy = s.copySchedules?.find(spec=>spec.vmId===vm.uuid);
  items.push({key:"copy", title:t("Scheduled external copy"),icon:"cloud-upload",detail:copy?.enabled ? copy.time+" · "+copy.timezone : t(copy?"Schedule disabled":"Not configured"),
    open:()=>copyScheduleEditor(vm,s,save,action,openTask)});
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
  const menu = sectionMenu(
    "Automation items",
    items,
    selection.key,
    (key) => (selection.key = key),
  );
  menu.classList.add("avm-devices");
  return menu;
}
