// SPDX-License-Identifier: GPL-2.0-only
import type { BackupSet } from "./backups";
import { scheduleTime } from "./schedules";
import { api } from "./api";
import { readWhileOpen } from "./live-read";
import { scheduleOutcome, type ScheduleStatus } from "./schedule-status";
import { button, el, field, input } from "./dom";
import { t } from "./i18n";
import type { Settings, VM } from "./types";

export type BackupFilter = { vmId: string; query: string };

export function backupCenter(
  vms: VM[],
  settings: Settings,
  filter: BackupFilter,
  select: (key: string, replace: boolean) => void,
  openScheduler: () => void,
  openTask: (vm: VM, id: string) => void,
  onlyVM?: VM,
) {
  const root = el("section", "", "avm-backup-center");
  const toolbar = el("div", "", "avm-toolbar");
  const picker = el("select"),
    search = input(filter.query, "search");
  const coverage = el("details", "", "avm-card");
  coverage.open = true;
  if (onlyVM) coverage.classList.add("avm-vm-protection");
  const table = el("table", "", "avm-table");
  const row = table.createTHead().insertRow();
  for (const title of [
    ...(onlyVM
      ? []
      : [
          "Virtual machine",
          "Backup schedule",
          "Next scheduled backup",
          "Last scheduled run",
        ]),
    "Latest local backup",
    "Last verified external copy",
    "Last successful restore test",
  ]) {
    const cell = el("th", t(title));
    cell.scope = "col";
    row.append(cell);
  }
  const body = table.createTBody();
  coverage.append(
    el("summary", t(onlyVM ? "Backup protection" : "Backup coverage")),
  );
  if (
    settings.backupSchedules?.some((s) => s.enabled) &&
    (!settings.enabled || !settings.allowChanges)
  )
    coverage.append(
      el(
        "p",
        t(
          "Schedules are paused while the service or experimental VM changes are disabled.",
        ),
        "avm-warning",
      ),
    );
  const tableArea = el("div", "", "avm-coverage-table");
  tableArea.append(table);
  coverage.append(tableArea);
  toolbar.append(
    field("Filter by VM", picker),
    field("Search backup sets", search),
    button("Backup scheduler", () => openScheduler()),
  );
  const empty = el("p", t("No matching backup sets"));
  empty.hidden = true;
  if (!onlyVM) root.append(toolbar);
  if (onlyVM) root.append(coverage);
  if (!onlyVM) root.append(empty);

  const schedules = new Map(
    settings.backupSchedules?.map((s) => [s.vmId.toLowerCase(), s]),
  );
  function displayTime(value?: string, zone?: string) {
    if (
      !value ||
      value.startsWith("0001-") ||
      !Number.isFinite(Date.parse(value))
    )
      return "";
    const options: Intl.DateTimeFormatOptions = {
      year: "numeric",
      month: "short",
      day: "numeric",
      hour: "numeric",
      minute: "2-digit",
      timeZoneName: "short",
    };
    const date = new Date(value);
    try {
      return date.toLocaleString(undefined, { ...options, timeZone: zone });
    } catch {
      // An older browser may not recognize an IANA zone accepted by the host.
      return date.toLocaleString(undefined, options);
    }
  }
  type Proof = { jobId: string; at: string };
  type Evidence = Record<string, { copy?: Proof; restore?: Proof }>;
  let evidence: Evidence | undefined;
  const cells = new Map<
    string,
    {
      vm: VM;
      next?: HTMLElement;
      last?: HTMLElement;
      copy: HTMLElement;
      restore: HTMLElement;
    }
  >();
  let report: ScheduleStatus | undefined;
  let request:
    | Promise<[ScheduleStatus | undefined, Evidence | undefined]>
    | undefined;
  let lastRequestAt = 0;
  function showTimes() {
    const next = new Map(
      (report?.states || [])
        .filter((state) => !state.kind || state.kind === "backup")
        .map((state) => [state.vmId.toLowerCase(), state.next]),
    );
    const runs = new Map<string, ScheduleStatus["runs"][number]>();
    for (const run of report?.runs || []) {
      const id = run.vmId.toLowerCase();
      if (
        run.key.toLowerCase().startsWith("schedule:" + id + ":") &&
        !runs.has(id)
      )
        runs.set(id, run);
    }
    for (const [id, cell] of cells) {
      const nextAt = next.get(id),
        run = runs.get(id);
      const schedule = schedules.get(id);
      const active =
        settings.enabled &&
        settings.allowChanges &&
        report?.initialized &&
        !report.paused &&
        !report.error;
      const time = active ? displayTime(nextAt, schedule?.timezone) : "";
      for (const kind of ["copy", "restore"] as const) {
        const proof = evidence?.[id]?.[kind];
        const node = cell[kind];
        const label = proof && displayTime(proof.at, schedule?.timezone);
        const key =
          label && proof
            ? proof.jobId + "|" + label
            : evidence
              ? "empty"
              : "unavailable";
        if (node.dataset.proof === key) continue;
        node.dataset.proof = key;
        node.replaceChildren();
        if (proof && label) {
          node.append(
            button(
              label,
              () => openTask(cell.vm, proof.jobId),
              "avm-link",
              false,
            ),
          );
        } else
          node.textContent = t(
            evidence ? "No verified result recorded" : "Unavailable",
          );
      }
      if (!cell.next || !cell.last) continue;
      cell.next.textContent = schedule?.enabled
        ? time || t("Unavailable")
        : "—";
      cell.last.textContent = run
        ? [scheduleOutcome(run.state), displayTime(run.due, schedule?.timezone)]
            .filter(Boolean)
            .join(" · ")
        : report?.initialized && !report.error
          ? "—"
          : t("Unavailable");
      cell.last.title = run?.reason ? t(run.reason) : "";
    }
  }
  async function observeSchedule() {
    if (coverage.hidden || !coverage.open || document.hidden) return;
    if (request) return;
    if (Date.now() - lastRequestAt < 60000) return;
    lastRequestAt = Date.now();
    const pending = Promise.all([
      onlyVM
        ? Promise.resolve(undefined)
        : api("schedules").catch(() => undefined),
      api("protection-evidence").catch(() => undefined),
    ] as const);
    request = pending;
    try {
      const result = await pending;
      if (request === pending && root.isConnected) [report, evidence] = result;
    } catch {
      if (request === pending) {
        report = undefined;
        evidence = undefined;
      }
    } finally {
      if (request === pending) {
        request = undefined;
        if (root.isConnected) showTimes();
      }
    }
  }
  coverage.addEventListener("toggle", () => void observeSchedule());
  readWhileOpen(coverage, observeSchedule, 60000);

  function choose(id: string, key: string) {
    if (onlyVM) {
      select(key, !key);
      return;
    }
    picker.value = filter.vmId = id;
    search.value = filter.query = "";
    coverage.hidden = !!id || !vms.length;
    void observeSchedule();
    select(key, !key);
  }
  picker.onchange = () => choose(picker.value, "");
  search.oninput = () => {
    filter.query = search.value;
    select("", true);
  };

  // A failed or unconfigured repository is distinct from an observed empty one.
  function update(sets?: BackupSet[]) {
    if (!sets) {
      lastRequestAt = 0;
      report = undefined;
      evidence = undefined;
      request = undefined;
    }
    cells.clear();
    // The repository list is sorted newest first, across all VMs.
    const names = new Map<string, string>();
    const latest = new Map<string, BackupSet>();
    for (const set of sets || []) {
      const id = set.vmId?.toLowerCase();
      if (!id) continue;
      if (!names.has(id)) names.set(id, set.vmName || id);
      if (set.status === "completed" && set.mode !== "template" && !set.copySource && !latest.has(id))
        latest.set(id, set);
    }
    const registered = new Map(vms.map((vm) => [vm.uuid.toLowerCase(), vm]));
    for (const [id, vm] of registered) names.set(id, vm.name);
    if (filter.vmId && !names.has(filter.vmId))
      names.set(filter.vmId, filter.vmId);
    const labels = new Set<string>(),
      duplicates = new Set<string>();
    for (const name of names.values()) {
      if (labels.has(name)) duplicates.add(name);
      labels.add(name);
    }
    const all = el("option", t("All VMs"));
    all.value = "";
    picker.replaceChildren(all);
    body.replaceChildren();

    for (const [id, name] of [...names].sort(
      (a, b) => a[1].localeCompare(b[1]) || a[0].localeCompare(b[0]),
    )) {
      const vm = registered.get(id);
      const label = duplicates.has(name) ? name + " · " + id : name;
      const option = el(
        "option",
        vm ? label : label + " · " + t("Outside VM inventory"),
      );
      option.value = id;
      picker.append(option);
      if (!vm || (onlyVM && onlyVM.uuid.toLowerCase() !== id)) continue;
      const tr = body.insertRow();
      const schedule = schedules.get(id);
      let next: HTMLElement | undefined, last: HTMLElement | undefined;
      if (!onlyVM) {
        tr.insertCell().append(
          button(
            label,
            () => choose(id, vm.error ? "" : "schedule"),
            "avm-link",
            false,
          ),
        );
        tr.insertCell().textContent = schedule
          ? [
              schedule.group,
              schedule.enabled
                ? scheduleTime(schedule)
                : t("Schedule disabled"),
            ]
              .filter(Boolean)
              .join(" · ")
          : t("Not configured");
        next = tr.insertCell();
        last = tr.insertCell();
      }
      const cell = tr.insertCell(),
        set = latest.get(id);
      if (set) {
        const link = button(
          displayTime(set.created, schedule?.timezone) || set.id,
          () => choose(id, "set:" + set.id),
          "avm-link",
          false,
        );
        cell.append(link);
      } else cell.textContent = t(sets ? "No completed backup" : "Unavailable");
      cells.set(id, {
        vm,
        next,
        last,
        copy: tr.insertCell(),
        restore: tr.insertCell(),
      });
      if (onlyVM) Array.from(tr.cells).forEach((cell, i) => {cell.dataset.label = row.cells[i].textContent || "";});
    }
    picker.value = filter.vmId;
    coverage.hidden = !onlyVM && (!!filter.vmId || !vms.length);
    showTimes();
    void observeSchedule();
  }
  return {
    root,
    coverage,
    update,
    showEmpty(show: boolean) {
      empty.hidden = !show;
    },
  };
}
