// SPDX-License-Identifier: GPL-2.0-only
import { reviewed } from "./provisioning";
import { api } from "./api";
import { button, el } from "./dom";
import { t } from "./i18n";
import { readWhileOpen } from "./live-read";
import { pendingFields, type MemoryAssignment } from "./pending";
import type { Settings, VM } from "./types";

type Context = {
  rules: Settings["startupRules"] | null;
  order: string[];
  locks: Record<string, {job: string; state: string}> | null;
  memory: Record<string, MemoryAssignment> | null;
  blocked: string;
};
type Row = { vm: VM; fields: ReturnType<typeof pendingFields> };

function plan(rows: Map<string, Row>, selected: Set<string>, ctx: Context) {
  const rules = ctx.rules || {};
  const reasons = new Set<string>();
  const affected = new Set<string>();
  const name = (id: string) => rows.get(id)?.vm.name || id;
  function block(id: string, reason: string) { reasons.add(name(id) + " — " + reason); }
  function checkLock(id: string) {
    const lock = ctx.locks?.[id];
    if (lock) block(id, [t("Task holds this VM"), lock.job, t(lock.state)].join(" · "));
  }
  if (ctx.blocked) reasons.add(t(ctx.blocked));
  for (const id of selected) {
    const row = rows.get(id);
    if (!row || row.vm.error) { block(id, t("VM unavailable")); continue; }
    checkLock(id);
    if (row.vm.state === "shut off") continue;
    if (row.vm.state !== "running" || !row.vm.active) {
      block(id, t("Review the VM power state") + " · " + t(row.vm.state));
      continue;
    }
    if (row.fields.length) affected.add(id);
  }
  // The service supplies the validated startup DAG, with each parent before its children.
  // Propagate an interruption through unselected guests as well, to expose all impacted VMs.
  const interrupted = new Set(affected);
  for (const id of ctx.order) {
    const parents = (rules[id]?.after || []).filter(dep => interrupted.has(dep));
    if (!parents.length) continue;
    const vm = rows.get(id)?.vm;
    if (vm?.state === "shut off") continue;
    if (!vm || vm.error || vm.state !== "running") {
      block(id, t("Cannot verify dependent VM state"));
      interrupted.add(id);
      continue;
    }
    interrupted.add(id);
    if (selected.has(id)) affected.add(id);
    else block(id, t("Select this running dependent") + " · " + parents.map(name).join(", "));
  }
  // Check the complete upstream path, including prerequisites that stay running.
  const required = new Set(affected);
  for (const id of [...ctx.order].reverse()) {
    if (!required.has(id)) continue;
    const vm = rows.get(id)?.vm;
    if (!vm || vm.error || vm.state !== "running") block(id, t("Startup prerequisite is unavailable or not running"));
    if (vm && vm.nativeAutostart !== false)
      block(id, t(vm.nativeAutostart ? "Native autostart conflicts with the startup policy" : "Cannot verify native autostart ownership"));
    if (vm && !vm.error && rules[id]?.ready === "agent") {
      const definition = affected.has(id) ? vm.saved : vm.active;
      if (!definition?.hotplug?.agent) block(id, t("The readiness check requires a guest agent channel"));
    }
    checkLock(id);
    for (const dep of rules[id]?.after || []) required.add(dep);
  }
  const independent = [...affected].filter(id => !rules[id]).sort((a,b) => name(a).localeCompare(name(b)) || a.localeCompare(b));
  const starts = [...ctx.order.filter(id => affected.has(id)), ...independent];
  return {starts, stops:[...starts].reverse(), affected, reasons, required, name};
}

export function maintenanceView(selected: Set<string>, cadence: number, submitted: (job: {id:string}) => Promise<void>) {
  const root = el("section", "", "avm-maintenance");
  const head = el("header", "", "avm-inventory-heading");
  const refresh = button("Refresh", () => void read());
  head.append(el("h2", t("Maintenance")), refresh);
  const grid = el("div", "", "avm-maintenance-grid");
  const list = el("fieldset", "", "avm-maintenance-list");
  list.append(el("legend", t("Choose virtual machines")));
  const output = el("div", "", "avm-maintenance-plan");
  const feedback = el("p", t("Reading the local service."));
  feedback.setAttribute("role","status");
  grid.append(list, output);
  root.append(head, feedback, grid);
  let rows = new Map<string, Row>();
  let context: Context | undefined;
  const choices = new Map<string, HTMLLabelElement>();
  function renderChoices() {
    // Keep the checkbox nodes in place so polling never steals keyboard focus.
    const ids = new Set([...rows.keys(), ...selected]);
    for (const [id, label] of choices) if (!ids.has(id)) {label.remove(); choices.delete(id);}
    for (const id of ids) {
      const vm = rows.get(id)?.vm;
      let label = choices.get(id);
      if (!label) {
        label = el("label");
        const box = el("input");
        box.type = "checkbox";
        box.checked = selected.has(id);
        box.onchange = () => {
          if (box.checked) selected.add(id); else selected.delete(id);
          renderChoices(); renderPlan();
        };
        label.append(box, el("span"), el("small"));
        list.append(label);
        choices.set(id,label);
      }
      label.children[1].textContent = vm?.name || id;
      label.children[2].textContent = vm ? t(vm.state) : t("VM unavailable");
    }
  }
  function renderPlan() {
    output.replaceChildren();
    if (!context) return;
    if (!selected.size) {
      output.append(el("p", t("Select VMs to preview their maintenance order and blockers.")));
      return;
    }
    const { starts, stops, affected, required, reasons, name } = plan(rows, selected, context);
    const rules = context.rules || {};
    const status = el("section", "", "avm-card");
    status.append(el("h3", t(reasons.size ? "Maintenance blocked" : "No known blockers")));
    if (reasons.size) {
      const ul = el("ul");
      for (const reason of reasons) ul.append(el("li",reason));
      status.append(ul);
      if ([...selected].some(id => !rows.has(id))) {
        status.append(button("Remove missing VMs from selection", () => {
          for (const id of selected) if (!rows.has(id)) selected.delete(id);
          renderChoices(); renderPlan(); refresh.focus();
        }));
      }
    }
    output.append(status);
    const sequences = el("div", "", "avm-maintenance-orders");
    for (const [title, ids] of [["Shutdown order", stops], ["Startup order", starts]] as const) {
      const card = el("section", "", "avm-card");
      card.append(el("h3", t(title)));
      if (ids.length) {
        const ol = el("ol");
        for (const id of ids) ol.append(el("li",name(id)));
        card.append(ol);
      } else card.append(el("p",t("None required")));
      sequences.append(card);
    }
    output.append(sequences);
    const detail = el("section", "", "avm-card");
    detail.append(el("h3", t("Impact by VM")));
    for (const id of selected) {
      const row = rows.get(id);
      const vm = row?.vm;
      const item = el("div", "", "avm-maintenance-impact");
      item.append(el("strong",name(id)));
      const why = !vm || vm.error ? t("VM unavailable") :
        vm.state === "shut off" ? t("Already stopped. Stays off.") :
        vm.state !== "running" || !vm.active ? t("Review the VM power state") :
        row?.fields.length ? t("Full stop and start for saved changes") + " · " + row.fields.map(f => f[0]).join(", ") :
        affected.has(id) ? t("Stops with its prerequisite") : t("Stays running");
      item.append(el("span",why)); detail.append(item);
    }
    const checks = [...required].filter(id => rules[id]);
    if (checks.length) {
      detail.append(el("h4",t("Planned readiness checks")), el("p",t("Guest readiness is checked during startup.")));
      const names: Record<string,string> = {running:"Running state", agent:"Guest agent", tcp:"TCP", http:"HTTP"};
      for (const id of checks) {
        const r = rules[id];
        detail.append(el("div",[name(id), t(names[r.ready] || r.ready), r.address, r.timeout + " s"].filter(Boolean).join(" · ")));
      }
    }
    output.append(detail);
    if (starts.length && !reasons.size) {
      const actions = el("section", "", "avm-card");
      actions.append(el("h3", t("Run maintenance plan")));
      reviewed(actions, "Review downtime", "Confirm and run maintenance", () => ({
        kind:"maintenance.run", mode:"graceful", vmId: starts[0],
        value:starts.join(","), target:starts.map(id=>{
          const vm=rows.get(id)!.vm;
          return vm.diskDeviceRevision || vm.revision;
        }).join(",")
      }), p => {
        const checked: NonNullable<Context["rules"]> = JSON.parse(p.before.checks);
        const sameChecks = checks.length === Object.keys(checked).length && checks.every(id => {
          const before = checked[id], shown = rules[id];
          return before && before.ready === shown.ready && before.timeout === shown.timeout &&
            (before.address || "") === (shown.address || "") &&
            (before.after || []).join(",") === (shown.after || []).join(",");
        });
        if (!sameChecks || p.before.order !== starts.join(",")) throw Error(t("Maintenance order changed. Refresh and review again."));
        return [t("Shutdown order") + " · " + stops.map(id=>p.before["name-"+id]).join(" → "),
          t("Startup order") + " · " + starts.map(id=>p.before["name-"+id]).join(" → "),
          t("Graceful shutdown waits up to 120 seconds per VM. If readiness times out, subsequent VMs stay off.")].join("\n");
      }, true, submitted);
      actions.classList.add("avm-maintenance-confirm");
      output.append(actions);
    }
  }
  let reading = false;
  let previous = "";
  async function read() {
    if (reading) return;
    reading = true;
    refresh.disabled = true;
    try {
      const [inventory, ctx]: [VM[], Context] = await Promise.all([api("vms"),api("maintenance")]);
      if (!root.isConnected) return;
      const next = new Map([...inventory].sort((a,b) => a.name.localeCompare(b.name)).map(vm =>
        [vm.uuid, {vm, fields: vm.error ? [] : pendingFields(vm,ctx.memory?.[vm.uuid])}] as const));
      const signature = JSON.stringify([ctx,[...next].map(([id,r]) => [id,r.vm.name,r.vm.state,!!r.vm.active,r.vm.error,r.vm.nativeAutostart,r.vm.diskDeviceRevision || r.vm.revision,r.fields])]);
      if (!context || signature !== previous) {
        rows = next; context = ctx; previous = signature;
        renderChoices(); renderPlan();
      }
      feedback.textContent = t("Select VMs to preview downtime. Execution requires confirmation.");
    } catch (error) {
      context = undefined;
      output.replaceChildren();
      feedback.textContent = t("Maintenance preview unavailable") + " · " + (error as Error).message;
    } finally {refresh.disabled = false; reading = false;}
  }
  readWhileOpen(root,read,cadence);
  return root;
}
