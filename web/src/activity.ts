// SPDX-License-Identifier: GPL-2.0-only
import {reviewed} from "./provisioning";
import {capacityText} from "./capacity";
import { readWhileOpen } from "./live-read";
import { api } from "./api";
import { button, el } from "./dom";
import { t } from "./i18n";
import { operationNames } from "./operations";
import { sectionMenu, type Section } from "./sections";
import type { Job, VM, Settings, Plan, SnapshotInventory } from "./types";
type TaskPage = { jobs: Job[]; nextBefore?: string };
type Run = (fn: () => Promise<void>) => Promise<void>;
function taskTitle(j: Job) {
  const labels: Record<string, string> = {
    "vm.autostart":"Native autostart", "vm.restart":"Restart VM", "vm.start":"Start VM", "vm.shutdown":"Shut down", "vm.pause":"Pause", "vm.resume":"Resume",
    "vm.rename":"Rename VM", "vm.title":"Display title", "vm.description":"VM description",
    "restore.boot-test": "Test restored VM boot",
    "vm.create":"Create VM", "vm.clone":"Clone VM",
    "restore.define": "Define recovery VM",
    "restore.stage": "Recovery file staging",
    "backup.copy": "External backup copy",
    "backup.files.browse": "Browse backup files",
    "backup.files.export": "Export recovered file",
    "backup.retrieve":"Retrieve external backup",
    "restore.external-test":"Test external restore",
    "backup.complete": "Stopped VM backup",
    "backup.incremental": "Incremental disk backup",
    "backup.prune-chains": "Incremental chain cleanup",
    "numa.layout":"Guest NUMA topology",
    "platform.prepare":"Prepare firmware or TPM",
    "pci.group":"GPU passthrough group",
    "backup.verify-chain": "Verify incremental chain",
    "backup.materialize": "Reconstruct independent backup",
    "backup.verify": "Backup integrity check",
    "disk.create":"Create virtual disk", "disk.connect":"Connect existing disk to a controller","media.add":"Add CD-ROM drive","controller.add":"Add storage controller",
    "disk.relocate": "Live disk relocation",
    "vm.relocate": "Offline VM relocation",
    "vm.export": "Export VM",
    "vm.import": "Import VM",
  };
  return t(
    labels[j.plan.change.kind] ||
      operationNames[j.plan.change.kind] ||
      j.plan.change.kind,
  );
}
function verificationMessage(j: Job): string {
  if (j.code === "INTEGRITY_CHECKED")
    return "All declared backup sizes and checksums matched. VM restore has not been tested.";
  if (j.code === "INTEGRITY_FAILED")
    return "Backup integrity could not be established. Inspect file availability, sizes and checksums.";
  if (j.code === "CHECK_INTERRUPTED")
    return "Integrity checking was interrupted. No integrity result was established.";
  if (j.stage === "integrity_read") return "Checking backup files";
  return j.message || j.stage;
}

function taskPanel(
  j: Job,
  vms: VM[],
  settings: Settings,
  run: Run,
  load: (next?: string) => Promise<void>,
  related: Job | undefined,
  choose: (id: string) => void,
) {
  const c = el("article", "", "avm-card avm-task"),
    status = el("p");
  status.setAttribute("aria-live", "polite");
  const action = (work: () => Promise<void>) =>
    run(async () => {
      if (!c.isConnected) return;
      try {
        status.textContent = "";
        await work();
      } catch (err) {
        if (c.isConnected) status.textContent = (err as Error).message;
      }
    });
  const header = el("header", "", "avm-task-header");
  header.append(el("h2", taskTitle(j)), el("span", t(j.state), "avm-badge"));
  c.append(header);
  const summary =
    j.plan.change.kind === "backup.verify" ? verificationMessage(j) : j.message;
  if (summary)
    c.append(
      el(
        "p",
        t(summary),
        ["failed", "partial", "recovery_required"].includes(j.state)
          ? "avm-guidance avm-blocked"
          : "",
      ),
    );
  if (j.state === "running" || j.state === "verifying")
    c.append(
      el("p", t("Cancellation is only available while a task is queued.")),
    );
  const change = j.plan.change;
  const modes: Record<string, string> = {
    live: "Apply live",
    both: "Apply live and save",
    config: "Save for next full stop/start",
    "original-identity": "Restore with original UUID",
    "isolated-validation": "Isolated restore",
    "live-disks": "Live disk backup",
    "stopped-full": "Stopped VM backup",
    dependencies: "Startup dependencies",
    "array-start": "On array start",
  };
  const rows = el("dl", "", "avm-snapshot-meta");
  const targetLabel =
    change.kind === "restore.stage" || change.kind === "backup.verify"
      ? "Set ID"
      : "Target";
  for (const [label, value] of [
    [
      "Virtual machine",
      vms.find((v) => v.uuid === change.vmId)?.name || change.vmId,
    ],
    ["Apply mode", change.mode && t(modes[change.mode] || change.mode)],
    [targetLabel, change.target],
    [
      "Requested value",
      /^(?:cpu|memory|disk|nic|media)\./.test(change.kind)
        ? change.value
        : undefined,
    ],
    ["Storage controller",["disk.create","disk.connect","media.add","controller.add"].includes(change.kind)?change.extra:undefined],
    ["Virtual disk capacity",change.capacityMiB?capacityText(change.capacityMiB*2**20):undefined],
    ["Stage", j.stage],
    ["Task ID", j.id],
  ])
    if (value) rows.append(el("dt", t(label!)), el("dd", value));
  c.append(rows, status);
  if(change.kind==="restore.define" && change.mode==="isolated-validation" && j.state==="succeeded"){
    const test=el("section","","avm-card");
    test.append(el("h3",t("Test restored VM boot")),el("p",t("Start the isolated recovery VM and wait for a guest OS response. It stays running for inspection.")));
    reviewed(test,"Review boot test","Start recovery VM and test boot",()=>({kind:"restore.boot-test",vmId:change.vmId,mode:"isolated-validation",target:change.target||"",value:""}),p=>[p.before.newName,p.before.newVM,p.before.sourceSet].join(" · "),
      ()=>settings.enabled&&settings.allowChanges&&settings.stateDirectory?[]:[t("Enable experimental VM changes and select an operation state directory in Settings.")],async job=>load(job.id));c.append(test);
  }
  if (related)
    c.append(button("Open registration task", () => choose(related.id)));
  if (j.state === "succeeded" && j.code === "RESTORE_STAGED" && j.plan.id) {
    const original = j.plan.change.mode === "original-identity";
    const definitionPanel = el("div"),
      definitionStatus = el("p");
    definitionStatus.setAttribute("role", "status");
    const review = button("Review defining recovery VM", () =>
      action(async () => {
        definitionPanel.replaceChildren();
        const plan: Plan = await api("", {
          action: "plan",
          change: {
            kind: "restore.define",
            mode: original ? "original-identity" : "isolated-validation",
            vmId: j.plan.change.vmId,
            target: j.plan.id,
            value: "",
          },
        });
        if (!c.isConnected) return;
        if (
          !plan.id ||
          plan.change.kind !== "restore.define" ||
          plan.change.mode !==
            (original ? "original-identity" : "isolated-validation") ||
          (original &&
            (plan.before?.newVM !== j.plan.change.vmId ||
              !["stopped", "absent"].includes(
                plan.before?.priorState ?? "",
              ))) ||
          plan.change.vmId !== j.plan.change.vmId ||
          plan.change.target !== j.plan.id ||
          !plan.before?.newVM ||
          !Number.isFinite(Date.parse(plan.expires))
        )
          throw new Error(
            t("Restore review does not match the selected backup."),
          );
        definitionStatus.textContent = original
          ? `${t("Original VM UUID")} · ${plan.before.newVM} · ${plan.before.priorState === "stopped" ? t("Replace the existing stopped registration. Previous storage and XML are retained.") : t("Register the missing VM from the staged files.")} ${t("The restored VM stays stopped with autostart disabled.")}`
          : `${t("New VM UUID")}: ${plan.before.newVM}. ${t("Every staged file is verified before defining the isolated VM. The VM remains stopped and autostart stays disabled.")}`;
        definitionPanel.append(
          button(
            original
              ? "Restore original VM registration"
              : "Define stopped recovery VM",
            () =>
              action(async () => {
                if (
                  !definitionPanel.isConnected ||
                  Date.now() >= Date.parse(plan.expires)
                )
                  throw new Error(t("Review expired. Load a new review."));
                const next = await api("", {
                  action: "submit",
                  planId: plan.id,
                  key: plan.id,
                });
                if (c.isConnected) await load(next.id);
              }),
          ),
        );
      }),
    );
    c.append(review, definitionStatus, definitionPanel);
    const block = (reason: string) => {
      review.disabled = true;
      definitionStatus.textContent = reason;
      definitionStatus.className = "avm-guidance avm-blocked";
    };
    const source = vms.find((v) => v.uuid === j.plan.change.vmId);
    if (!settings.enabled || !settings.allowChanges)
      block(
        t(
          "Enable the service and VM changes in Settings to register a recovery VM.",
        ),
      );
    else if (
      !original &&
      j.plan.before?.newVM &&
      vms.some((v) => v.uuid === j.plan.before?.newVM)
    )
      block(t("The isolated recovery UUID is already registered."));
    else if (original && source) {
      if (source.state !== "shut off")
        block(t("Registration requires the original VM to be shut down."));
      else {
        block(t("Checking snapshot restrictions for registration…"));
        void api("snapshots", undefined, { vmId: source.uuid })
          .then((result: SnapshotInventory) => {
            if (!c.isConnected) return;
            if (result.vmId !== source.uuid || !Array.isArray(result.entries))
              throw Error();
            if (result.entries.length)
              block(
                t("Registration is blocked by existing snapshots.") +
                  " " +
                  result.entries.map((e) => e.name).join(", "),
              );
            else if (!result.complete) throw Error();
            else {
              review.disabled = false;
              definitionStatus.textContent = "";
              definitionStatus.className = "";
            }
          })
          .catch(() => {
            if (c.isConnected) {
              definitionStatus.textContent = t(
                "Snapshot restrictions could not be verified. Registration requires a separate check.",
              );
              review.disabled = false;
            }
          });
      }
    }
  }
  if (j.state === "queued")
    c.append(
      button("Cancel queued task", () =>
        action(async () => {
          await api("", { action: "cancel", jobId: j.id });
          await load();
        }),
      ),
    );
  if (["partial", "recovery_required"].includes(j.state)) {
    const inspection = el("div");
    c.append(inspection);
    const inspect = async () => {
      inspection.replaceChildren(el("p", t("Inspecting current task state…")));
      const result = await api("", { action: "inspect", jobId: j.id });
      if (!c.isConnected) return;
      if (!result.revision || !result.outcomes)
        throw Error(t("Inspection returned no usable task state."));
      const panel = el("div");
      panel.append(
        el(
          "p",
          t(
            "Inspection reads current values. Acknowledgement closes the task without undoing changes.",
          ),
        ),
      );
      if (
        j.plan.change.kind.startsWith("snapshot.") ||
        j.plan.change.kind.startsWith("template.") ||
        [
          "cpu.hotplug",
          "memory.hotplug",
          "resource.prepare",
          "cpu.assign",
          "memory.assign",
          "nic.source",
          "nic.reconnect",
          "nic.bridge",
          "vm.create","vm.clone","boot.first","disk.disconnect","disk.replug","media.remove","controller.remove","usb.attach","usb.detach","restore.boot-test","restore.external-test",
          "disk.relocate",
          "vm.relocate",
        ].includes(j.plan.change.kind) ||
        (j.plan.change.kind === "restore.define" &&
          j.plan.change.mode === "original-identity") ||
        j.plan.change.kind === "vm.import" ||
        j.plan.change.kind === "startup.start"
      ) {
        if (j.plan.change.kind === "restore.external-test" && result.message) panel.append(el("p",t(result.message)));
        for (const [key, value] of Object.entries(result.outcomes))
          panel.append(el("p", key + " · " + String(value)));
      } else if (result.copyState) {
        panel.append(el("p", t("Destination copy state") + " · " + result.copyState), el("p", t("Received artifacts") + " · " + (result.receivedArtifacts || []).length), el("p", t("Acknowledge the inspected task, then review a new copy to resume remaining files and verify the complete backup.")));
      } else if (result.workflow) {
        if (j.plan.change.mode === "graceful-full" && result.outcomes.vm)
          panel.append(
            el("p", t("VM state") + " · " + t(result.outcomes.vm)),
            el("p", t("Check guest state before starting it manually.")),
          );
        if (j.plan.change.kind === "backup.live")
          for (const key of ["domainJob", "guestFilesystems"])
            if (result.outcomes[key])
              panel.append(el("p", key + " · " + result.outcomes[key]));
        panel.append(
          el(
            "p",
            t(
              "Backup recovery inspection does not repeat copying or prove integrity. Retained files are never deleted by acknowledgement.",
            ),
          ),
        );
        panel.append(
          el("p", `${t("Set ID")}: ${result.setId}`),
          el("p", `${t("Destination")}: ${result.repository}`),
        );
        if (result.outcomes.retention)
          panel.append(
            el("p", t("Interrupted cleanup")),
            el("code", String(result.outcomes.candidate)),
            el(
              "p",
              t(
                (
                  {
                    quarantine_present:
                      "Quarantine retained for inspection",
                    candidate_present: "Candidate still present",
                    candidate_absent: "Candidate no longer present",
                  } as Record<string, string>
                )[result.outcomes.retention] || "Unavailable",
              ),
            ),
          );
        const labels: Record<string, string> = {
          completed: "Completed set",
          incomplete: "Incomplete set",
          invalid: "Invalid metadata",
          absent: "No backup set exists",
          files_ready: "Recovery files ready",
          defined_stopped: "Recovery VM defined and stopped",
          not_defined: "Recovery VM not defined",
        };
        panel.append(
          el("p", t(labels[result.outcomes.backup] || "Unavailable")),
        );
      } else if (result.readOnly) {
        panel.append(
          el(
            "p",
            t(
              "An interrupted check has no verified integrity result. Inspection does not repeat the file check.",
            ),
          ),
        );
        panel.append(
          el(
            "p",
            t(
              result.outcomes.metadata === "metadata_unchanged"
                ? "Backup metadata still matches the reviewed set."
                : "Backup metadata changed or is unavailable.",
            ),
          ),
        );
      } else
        for (const [scope, outcome] of Object.entries(result.outcomes)) {
          panel.append(
            el(
              "p",
              `${t(scope === "live" ? "Active" : "Saved")}: ${t(outcome === "verified" ? "Requested value verified" : outcome === "unknown" ? "Outcome unknown" : "Requested value not verified")}`,
            ),
          );
        }
      if (
        (result.rollbackAction ||
          result.canFinishHandover ||
          result.moveAction) &&
        !settings.allowChanges
      ) {
        panel.append(
          el(
            "p",
            t(
              "Enable VM changes in Settings to run the inspected recovery action.",
            ),
            "avm-guidance avm-blocked",
          ),
        );
      } else if (result.rollbackAction && settings.allowChanges) {
        panel.append(
          button(
            result.rollbackAction === "finish"
              ? "Finish verified snapshot registration"
              : "Close interrupted restore and retain staged files",
            () =>
              action(async () => {
                if (!panel.isConnected) return;
                await api("", {
                  action: "rollback.reconcile",
                  jobId: j.id,
                  revision: result.revision,
                });
                await load();
              }),
          ),
        );
      } else if (result.canFinishHandover && settings.allowChanges) {
        panel.append(
          button("Finish verified handover", () =>
            action(async () => {
              if (!panel.isConnected) return;
              await api("", {
                action: "move.reconcile",
                jobId: j.id,
                revision: result.revision,
                recovery: "finish_handover",
              });
              await load();
            }),
          ),
        );
      } else if (result.moveAction && settings.allowChanges) {
        panel.append(
          button(
            result.moveAction === "cancel_mirror"
              ? "Cancel mirror and keep original disk"
              : "Save verified relocated disk for next start",
            () =>
              action(async () => {
                await api("", {
                  action: "move.reconcile",
                  jobId: j.id,
                  revision: result.revision,
                  recovery: result.moveAction,
                });
                await load();
              }),
          ),
        );
      } else if (result.canResolve === false)
        panel.append(
          el("p", t("Storage or guest state still requires recovery.")),
        );
      else
        panel.append(
          button("Acknowledge inspected outcome", () =>
            action(async () => {
              if (!panel.isConnected) return;
              await api("", {
                action: "resolve",
                jobId: j.id,
                revision: result.revision,
              });
              await load();
            }),
          ),
        );
      inspection.replaceChildren(panel);
    };
    readWhileOpen(inspection, inspect);
    c.append(button("Inspect again", () => readWhileOpen(inspection, inspect)));
  }

  const details = el("details", "", "avm-task-record"),
    extra = el("dl", "", "avm-snapshot-meta");
  details.append(el("summary", t("Journal details")));
  for (const [label, value] of [
    ["VM UUID", change.vmId],
    ["Result code", j.code],
    ["Created", j.created && new Date(j.created).toLocaleString()],
    ["Recorded at", j.updated && new Date(j.updated).toLocaleString()],
  ])
    if (value) extra.append(el("dt", t(label!)), el("dd", value));
  details.append(extra);
  c.append(details);
  return c;
}

export function activityView(
  vmID: string | undefined,
  vms: VM[],
  settings: Settings,
  selection: { key: string },
  run: Run,
  load: (next?: string) => Promise<void>,
) {
  const root = el("section", "", "avm-activity"),
    notice = el("p", "", "avm-error"),
    body = el("div");
  notice.setAttribute("aria-live", "polite");
  const controls = el("div", "", "avm-actions");
  const browse = button("Browse task history", () => void readPage([""]));
  const recent = button("Back to recent tasks", () => {
    requestNumber++;
    reading = false;
    cursors = [];
    nextBefore = "";
    selection.key = recentSelection;
    lastList = "";
    showControls();
    update(recentJobs, recentError);
    browse.focus();
  });
  const newer = button("Newer tasks", () => void readPage(cursors.slice(0, -1)));
  const older = button("Older tasks", () => void readPage([...cursors, nextBefore]));
  const pageLabel = el("span");
  pageLabel.setAttribute("role", "status");
  controls.append(browse, recent, newer, older, pageLabel);
  root.append(controls, notice, body);
  let recentJobs: Job[] = [];
  let recentError = "";
  let recentSelection = "";
  let cursors: string[] = [];
  let nextBefore = "";
  let reading = false;
  let requestNumber = 0;
  let previousLookup: { key: string; job?: Job } | undefined;
  const scope: Record<string,string> = vmID ? {vmId: vmID} : {};
  async function history(params: Record<string,string>): Promise<TaskPage> {
    return api("task-history", undefined, {...scope, ...params});
  }
  function showControls() {
    const archived = cursors.length > 0;
    controls.hidden = !settings.stateDirectory && !items.length && !archived;
    browse.hidden = archived;
    browse.disabled = reading;
    for (const b of [recent, newer, older]) b.hidden = !archived;
    newer.disabled = reading || cursors.length < 2;
    older.disabled = reading || !nextBefore;
    pageLabel.hidden = !archived;
    pageLabel.textContent = archived ? t("History page") + " " + cursors.length : "";
    controls.setAttribute("aria-busy", String(reading));
  }
  async function readPage(path: string[], refresh = false) {
    const generation = ++requestNumber;
    reading = true;
    showControls();
    try {
      const before = path[path.length - 1];
      const page = await history(before ? {before} : {});
      if (!root.isConnected || requestNumber !== generation) return;
      if (!cursors.length) recentSelection = selection.key;
      if (!refresh) { selection.key = ""; lastList = ""; }
      cursors = path;
      nextBefore = page.nextBefore || "";
      showJobs(page.jobs);
    } catch (err) {
      if (root.isConnected && requestNumber === generation)
        notice.textContent = (err as Error).message;
    } finally {
      if (requestNumber === generation) {
        reading = false;
        showControls();
      }
    }
  }
  let active: { stamp: string; node: HTMLElement } | undefined;
  let items: Job[] = [];
  let lastList = "";
  function choose(key: string) {
    selection.key = key;
    display();
  }
  function display() {
    const oldFocus = document.activeElement;
    const focusedKey =
      oldFocus instanceof HTMLElement && body.contains(oldFocus)
        ? oldFocus.closest<HTMLElement>("[data-section-key]")?.dataset
            .sectionKey
        : undefined;
    const registrations = new Map(
      items
        .filter(
          (j) =>
            j.plan.change.kind === "restore.define" && j.plan.change.target,
        )
        .slice()
        .reverse()
        .map((j) => [j.plan.change.vmId + "/" + j.plan.change.target, j]),
    );
    const sections: Section[] = items.map((j) => {
      const date = j.updated ? new Date(j.updated).toLocaleString() : "";
      const related =
        j.plan.change.kind === "restore.stage"
          ? registrations.get(j.plan.change.vmId + "/" + j.plan.id)
          : undefined;
      return {
        key: j.id,
        title: taskTitle(j),
        detail: [t(j.state), date, j.id.slice(0, 8)]
          .filter(Boolean)
          .join(" · "),
        icon: "tasks",
        open: () => {
          const stamp = JSON.stringify([j, related?.id]);
          if (active?.stamp !== stamp)
            active = {
              stamp,
              node: taskPanel(j, vms, settings, run, load, related, choose),
            };
          return active.node;
        },
      };
    });
    if (selection.key && !items.some((j) => j.id === selection.key)) {
      sections.unshift({
        key: selection.key,
        title: t("Task unavailable"),
        detail: selection.key.slice(0, 8),
        icon: "info-circle",
        open: () => {
          active = undefined;
          const card = el("section", "", "avm-card");
          card.append(
            el("h3", t("Task unavailable")),
            el("code", selection.key),
            el(
              "p",
              t("The selected task is outside the current journal view."),
            ),
          );
          return card;
        },
      });
    }
    if (!sections.length) {
      active = undefined;
      const card = el("section", "", "avm-card");
      card.append(
        el("h3", t(vmID ? "Activity" : "Tasks")),
        el(
          "p",
          t(
            settings.stateDirectory
              ? "No tasks recorded"
              : "Select an operation state directory in Storage settings.",
          ),
        ),
      );
      body.replaceChildren(card);
      return;
    }
    const menu = sectionMenu(
      vmID ? "VM tasks" : "Host tasks",
      sections,
      selection.key,
      (key) => (selection.key = key),
    );
    menu.classList.add("avm-devices");
    body.replaceChildren(menu);
    if (oldFocus instanceof HTMLElement && body.contains(oldFocus))
      oldFocus.focus({ preventScroll: true });
    else if (focusedKey)
      Array.from(menu.querySelectorAll<HTMLElement>("[data-section-key]"))
        .find((n) => n.dataset.sectionKey === focusedKey)
        ?.focus({ preventScroll: true });
  }
  function showJobs(jobs: Job[], error = "") {
    notice.textContent = error;
    if (error) {
      body.replaceChildren();
      active = undefined;
      lastList = "";
      return;
    }
    const scoped = vmID
      ? jobs.filter(
          (j) =>
            j.plan.change.vmId?.toLowerCase() === vmID.toLowerCase() ||
            (j.plan.change.kind === "startup.start" &&
              j.plan.before?.order?.toLowerCase().split(",").includes(vmID.toLowerCase())),
        )
      : jobs;
    // Plans are immutable. Polling updates stage and outcome without losing a review for another task.
    const stamp = JSON.stringify(
      scoped.map((j) => [
        j.id,
        j.updated,
        j.state,
        j.stage,
        j.code,
        j.message,
        j.liveVerified,
        j.savedVerified,
      ]),
    );
    if (stamp === lastList) return;
    lastList = stamp;
    items = scoped;
    display();
  }
  function update(jobs: Job[], error = "") {
    recentJobs = jobs;
    recentError = error;
    if (cursors.length) return;
    showJobs(jobs, error);
    showControls();
  }
  async function readRecent(): Promise<Job[] | undefined> {
    if (cursors.length || reading) {
      if (!reading && items.some(j => ["queued", "running", "verifying"].includes(j.state)))
        await readPage(cursors, true);
      return;
    }
    const generation = requestNumber;
    const latest: Job[] = await api("tasks", undefined, scope);
    if (generation !== requestNumber || !root.isConnected) return;
    // Schedule links may point beyond the recent list. Look up only the selected
    // record and keep VM membership checks on the server.
    const key = selection.key;
    if (/^[0-9a-f]{32}$/.test(key) && !latest.some(j => j.id === key)) {
      if (previousLookup?.key !== key || (previousLookup.job &&
          !["succeeded","cancelled","failed"].includes(previousLookup.job.state))) {
        const page = await history({taskId:key});
        if (generation !== requestNumber || !root.isConnected || key !== selection.key) return;
        previousLookup = {key, job:page.jobs[0]};
      }
      if (previousLookup.job) latest.push(previousLookup.job);
    }
    return latest;
  }
  return {root, update, readRecent, vmID};
}
