// SPDX-License-Identifier: GPL-2.0-only
import {hostRecords, recordsReady} from "./host-records";
import {componentFacts, componentSettings} from "./component-settings";
import { watchTransfers } from './transfer-progress';
import { backupFiles } from "./backup-files";
import { incrementalCreator, incrementalDetail } from "./incremental-backups";
import { externalBackups } from "./external-backups";
import { vmScheduleItem, unavailableSchedule } from "./schedule-selection";
import { backupCenter, type BackupFilter } from "./backup-center";
import { reviewed } from "./provisioning";
import { protectionForm } from "./protection";
import { api } from "./api";
import { button, el, field } from "./dom";
import { t } from "./i18n";
import {
  blockedAction,
  recoveryMenu,
  type RecoverySelection,
} from "./recovery-menu";
import { type Section } from "./sections";
import type { VM, Plan, Settings, SnapshotInventory, Job } from "./types";

export type BackupInventory = {
  configured: boolean;
  directory: string;
  vmId?: string;
  observedAt: string;
  sets: {
    id: string;
    status: string;
    vmId?: string;
    vmName?: string;
    created?: string;
    mode?: string;
    consistency?: string;
    retentionManaged?: boolean;
    cleanup?: string;
    keep?: number;
    diskTargets?: string[];
    recoveryRoles?: string[];
    copySource?: string;
    parentSet?: string;
    chainLength?: number;
    virtualBytes?: number;
    storedBytes: number;
    message?: string;
  }[];
};
export type BackupSet = BackupInventory["sets"][number];
function integrityPanel(set: BackupSet, onSubmitted: () => Promise<void>) {
  const card = el("section", "", "avm-card");
  card.append(el("h4", t("Backup integrity check")));
  const controls = el("div");
  const reviewNotice = el("p");
  reviewNotice.setAttribute("role", "status");
  const review = button("Review integrity check", async () => {
    review.disabled = true;
    controls.replaceChildren();
    reviewNotice.textContent = t("Reviewing backup identity");
    try {
      const change = {
        kind: "backup.verify",
        mode: "verify",
        vmId: set.vmId!,
        target: set.id,
        value: "",
      };
      const plan: Plan = await api("", {
        action: "backup.verify.plan",
        change,
      });
      if (!card.isConnected) return;
      if (
        !plan.id ||
        plan.change.kind !== change.kind ||
        plan.change.mode !== change.mode ||
        plan.change.target !== change.target ||
        plan.change.vmId !== change.vmId ||
        !Number.isFinite(Date.parse(plan.expires))
      )
        throw new Error(t("Integrity review does not match the selected set."));
      reviewNotice.textContent = t(
        "The task reads every declared backup file and checks its size and SHA-256. It does not start or restore a VM.",
      );
      const submit = button("Start integrity check", async () => {
        submit.disabled = true;
        try {
          if (
            !card.isConnected ||
            !controls.contains(submit) ||
            Date.now() >= Date.parse(plan.expires)
          )
            throw new Error(t("Review expired. Load a new review."));
          const job = await api("", {
            action: "backup.verify.submit",
            planId: plan.id,
            key: plan.id,
          });
          reviewNotice.textContent = `${t("Task submitted")}: ${job.id}`;
          controls.replaceChildren();
          if (onSubmitted) await onSubmitted();
        } catch (error) {
          reviewNotice.textContent = (error as Error).message;
          submit.disabled = false;
        }
      });
      controls.append(submit);
    } catch (error) {
      reviewNotice.textContent = (error as Error).message;
    } finally {
      review.disabled = false;
    }
  });
  card.append(review, reviewNotice, controls);
  return card;
}
export function backupCreator(
  vm: VM,
  allowed: boolean,
  shutdownSeconds: number,
  submitted?: () => Promise<void>,
): HTMLElement {
  const downtime = vm.state === "running" && shutdownSeconds > 0;
  const mode = downtime ? "graceful-full" : "stopped-full";
  const panel = el("div");
  const status = el("p");
  status.setAttribute("role", "status");
  const controls = el("div");
  panel.append(
    el(
      "p",
      t(
        downtime
          ? "This complete backup requests a graceful shutdown and restarts the VM afterwards."
          : "The VM must already be stopped. All supported disks are flattened into independent RAW images, with configuration and available firmware state.",
      ),
    ),
  );
  if (vm.saved.tpm)
    panel.append(
      el(
        "p",
        t(
          "A stopped backup includes the supported software TPM, UEFI variables and firmware. Keep the backup private because it contains the guest TPM identity.",
        ),
      ),
    );
  const review = button(
    downtime ? "Review backup with shutdown" : "Review stopped VM backup",
    async () => {
      review.disabled = true;
      controls.replaceChildren();
      try {
        const plan: Plan = await api("", {
          action: "plan",
          change: {
            kind: "backup.complete",
            mode,
            vmId: vm.uuid,
            target: "",
            value: "",
          },
        });
        if (!panel.isConnected) return;
        if (
          !plan.id ||
          plan.change.kind !== "backup.complete" ||
          plan.change.mode !== mode ||
          (downtime &&
            Number(plan.before?.shutdownSeconds) !== shutdownSeconds) ||
          plan.change.vmId !== vm.uuid ||
          plan.change.target !== "" ||
          plan.change.value !== "" ||
          !Number.isFinite(Date.parse(plan.expires)) ||
          !plan.before?.repository ||
          !/^\d+$/.test(plan.before.bytes || "")
        )
          throw new Error(t("Backup review does not match this VM."));
        status.textContent = `${t("Destination")}: ${plan.before.repository}. ${t("Required free bytes")}: ${plan.before.bytes}. ${downtime ? t("Graceful shutdown timeout in seconds") + " · " + shutdownSeconds : t("The VM remains stopped. Do not edit or start it while this task captures its files.")}`;
        const submit = button(
          downtime ? "Shut down and back up VM" : "Create stopped VM backup",
          async () => {
            if (!panel.isConnected || !controls.contains(submit)) return;
            submit.disabled = true;
            try {
              if (Date.now() >= Date.parse(plan.expires))
                throw new Error(t("Review expired. Load a new review."));
              const job = await api("", {
                action: "submit",
                planId: plan.id,
                key: plan.id,
              });
              status.textContent = `${t("Task submitted")}: ${job.id}`;
              controls.replaceChildren();
              if (submitted) await submitted();
            } catch (e) {
              status.textContent = (e as Error).message;
              submit.disabled = false;
            }
          },
        );
        controls.append(submit);
      } catch (e) {
        status.textContent = (e as Error).message;
      } finally {
        review.disabled = false;
      }
    },
  );
  review.disabled = !allowed || (!downtime && vm.state !== "shut off");
  if (!allowed)
    panel.append(
      el("p", t("Enable VM changes in General settings to create backups.")),
    );
  if (!downtime && vm.state !== "shut off")
    panel.append(el("p", t("This backup requires an already stopped VM.")));
  panel.append(review, status, controls);
  return panel;
}

function restoreControls(
  setId: string,
  vmId: string,
  allowed: boolean,
  submitted?: () => Promise<void>,
  original = false,
): HTMLElement {
  const panel = el("div"),
    status = el("p"),
    controls = el("div");
  status.setAttribute("role", "status");
  const review = button(
    original
      ? "Review restore with original UUID"
      : "Review recovery file staging",
    async () => {
      review.disabled = true;
      controls.replaceChildren();
      try {
        const change = {
          kind: "restore.stage",
          mode: original ? "original-identity" : "isolated-validation",
          vmId,
          target: setId,
          value: "",
        };
        const plan: Plan = await api("", { action: "plan", change });
        if (!panel.isConnected) return;
        if (
          !plan.id ||
          plan.change.kind !== change.kind ||
          plan.change.mode !== change.mode ||
          plan.change.vmId !== vmId ||
          plan.change.target !== setId ||
          !plan.before?.directory ||
          !plan.before?.newVM ||
          (original && plan.before.newVM !== vmId) ||
          !Number.isFinite(Date.parse(plan.expires))
        )
          throw new Error(
            t("Restore review does not match the selected backup."),
          );
        status.textContent = `${t("Destination")}: ${plan.before.directory}. ${t(original ? "Original VM UUID" : "New VM UUID")}: ${plan.before.newVM}. ${t(original ? "Stage verified recovery files. Review registration separately to switch the original VM to these files. An existing VM must be stopped and free of snapshot records before registration." : "Files are verified and staged with an isolated definition. No VM is defined or started.")}`;
        const submit = button("Stage recovery files", async () => {
          if (!panel.isConnected || !controls.contains(submit)) return;
          submit.disabled = true;
          try {
            if (Date.now() >= Date.parse(plan.expires))
              throw new Error(t("Review expired. Load a new review."));
            const job = await api("", {
              action: "submit",
              planId: plan.id,
              key: plan.id,
            });
            status.textContent = `${t("Task submitted")}: ${job.id}`;
            controls.replaceChildren();
            if (submitted) await submitted();
          } catch (e) {
            status.textContent = (e as Error).message;
            submit.disabled = false;
          }
        });
        controls.append(submit);
      } catch (e) {
        status.textContent = (e as Error).message;
      } finally {
        review.disabled = false;
      }
    },
  );
  review.disabled = !allowed;
  panel.append(review, status, controls);
  return panel;
}

function statusLabel(set: BackupSet) {
  return t(
    set.status === "completed"
      ? "Completed set"
      : set.status === "incomplete"
        ? "Incomplete set"
        : set.status === "invalid"
          ? "Invalid metadata"
          : "Unavailable",
  );
}
function cleanupPanel(set: BackupSet) {
  const panel = el("section", "", "avm-card");
  panel.append(el("h4", t("Automatic cleanup")));
  const reasons: Record<string, string> = {
    incomplete:
      "This set is excluded from normal restore and retention selection.",
    unmanaged:
      "This backup was created outside the retention policy. Automatic cleanup preserves it.",
    restore_hold: "A restore uses this backup. Automatic cleanup preserves it.",
    disabled: "Automatic cleanup is disabled for this VM.",
    other_policy:
      "This backup belongs to a different retention policy. The current policy preserves it.",
    kept: "This backup is within the number of successful backups to keep for this VM and backup mode.",
    over_limit:
      "This backup is outside the keep count. After a new backup of the same mode passes verification, cleanup checks storage references and active jobs before removing eligible sets.",
    unknown:
      "The retention status could not be verified. Cleanup eligibility is unknown.",
  };
  const code =
    set.cleanup ||
    (set.status !== "completed"
      ? "incomplete"
      : !set.retentionManaged
        ? "unmanaged"
        : "unknown");
  panel.append(
    el(
      "p",
      t(reasons[code] || reasons.unknown),
      code === "over_limit" ? "" : "avm-guidance avm-blocked",
    ),
  );
  if (set.keep)
    panel.append(el("p", t("Successful backups to keep") + " · " + set.keep));
  return panel;
}

function backupPanel(
  set: BackupSet,
  settings: Settings,
  directory: string,
  sourceVM: VM | undefined,
  jobs: Job[],
  snapshots: (id: string) => Promise<SnapshotInventory>,
  submitted: () => Promise<void>,
) {
  if (set.mode?.startsWith("incremental"))
    return incrementalDetail(
      set,
      settings,
      submitted,
      sourceVM,
      snapshots(set.vmId || ""),
    );
  const panel = el("article", "", "avm-device-panel"),
    heading = el("header", "", "avm-card avm-device-heading");
  const observation = (kind: string) => {
    const job = jobs
      .filter(
        (j) =>
          j.plan.change.kind === kind &&
          j.state === "succeeded" &&
          j.plan.change.vmId === set.vmId &&
          j.plan.before?.repository === directory &&
          (kind === "restore.boot-test"
            ? j.plan.before.sourceSet
            : j.plan.change.target) === set.id,
      )
      .sort((a, b) => (b.updated || "").localeCompare(a.updated || ""))[0];
    return job?.updated ? new Date(job.updated).toLocaleString() : "";
  };
  const full = set.mode === "stopped-full",
    live = set.mode === "live-disks";
  const mode = t(
    full ? "Stopped VM backup" : live ? "Live disk backup" : "unavailable",
  );
  heading.append(
    el("h3", set.vmName || set.id),
    componentFacts([["Status", statusLabel(set)], ["Type", mode],
      ["Created", set.created ? new Date(set.created).toLocaleString() : undefined]]),
    el("p", t("Set ID") + " · " + set.id, "avm-record-id"),
  );
  const details = el("details");
  details.append(el("summary", t("Backup contents and verification")));
  const rows = el("dl", "", "avm-snapshot-meta");
  const roles: Record<string, string> = {
    config: "Configuration",
    firmware: "Firmware",
    nvram: "UEFI variables",
    tpm: "Software TPM",
  };
  for (const [label, value] of [
    ["VM UUID", set.vmId],
    ["Copied from host", set.copySource],
    ["Virtual machine", sourceVM?.name],
    ["Destination", directory],
    ["Disks", set.diskTargets?.join(", ")],
    [
      "Recovery state",
      set.recoveryRoles?.map((r) => (roles[r] ? t(roles[r]) : r)).join(", "),
    ],
    [
      "Recorded consistency",
      t(
        set.consistency === "shutdown"
          ? "Guest stopped"
          : set.consistency === "filesystem"
            ? "Filesystem quiesced"
            : set.consistency === "crash"
              ? "Crash consistent"
              : "unavailable",
      ),
    ],
    ["Declared artifact bytes", String(set.storedBytes)],
    [
      "Integrity",
      observation("backup.verify") || t("Not checked in this view"),
    ],
    [
      "Restore validation",
      observation("restore.boot-test")
        ? t("Isolated guest boot verified") +
          " · " +
          observation("restore.boot-test")
        : t("Not established"),
    ],
  ])
    if (value) rows.append(el("dt", t(label!)), el("dd", value));
  details.append(rows);
  heading.append(details);
  panel.append(heading);
  const actions: HTMLElement[] = [];
  const complete = set.status === "completed" && !!set.vmId;
  const baseReason = !complete
    ? "Restore requires a completed set with a known VM UUID."
    : !full && !live
      ? "This backup mode is unsupported for recovery."
      : !settings.enabled || !settings.allowChanges
        ? "Enable experimental changes in Settings to run this operation."
        : !settings.stateDirectory
          ? "Select an operation state directory in Storage settings."
          : !settings.restoreDirectory
            ? "Select a restore directory in Storage settings."
            : settings.restoreDirectory === directory
              ? "Choose separate backup and restore directories."
              : "";
  const isolatedReason =
    baseReason ||
    (live &&
    set.recoveryRoles?.some((r) => ["tpm", "firmware", "nvram"].includes(r))
      ? "Isolated recovery from a live backup requires a supported BIOS guest. The copy uses the disks at the recorded consistency level."
      : "");
  for (const original of [false, true]) {
    const label = original ? "Restore with original UUID" : "Isolated restore";
    const reason = original
      ? !full && live && complete
        ? "Original UUID recovery requires a stopped full backup. A live disk set excludes firmware and TPM state."
        : baseReason
      : isolatedReason;
    if (reason) {
      actions.push(blockedAction(label, reason));
      continue;
    }
    const card = el("section", "", "avm-card");
    card.append(
      el("h4", t(label)),
      el(
        "p",
        t(
          original
            ? "Prepare independent recovery files with the original UUID. Registration is reviewed separately in Tasks."
            : live
              ? "Isolated recovery from a live backup requires a supported BIOS guest. The copy uses the disks at the recorded consistency level."
              : "Stage a separate copy with a new UUID and isolated networking.",
        ),
      ),
    );
    if (original && !sourceVM) {
      card.append(el("p", t("On a replacement host, test an isolated copy first. Confirm the original host cannot start this VM before registering its UUID in Tasks."), "avm-guidance"));
    }
    if (original && sourceVM) {
      if (sourceVM.state !== "shut off")
        card.append(
          el(
            "p",
            t("Registration requires the original VM to be shut down."),
            "avm-guidance avm-blocked",
          ),
        );
      const notice = el(
        "p",
        t("Checking snapshot restrictions for registration…"),
      );
      notice.setAttribute("role", "status");
      card.append(notice);
      void snapshots(sourceVM.uuid)
        .then((result) => {
          if (!card.isConnected) return;
          if (result.entries.length) {
            notice.className = "avm-guidance avm-blocked";
            notice.textContent =
              t(
                "Registration is blocked by existing snapshots. Recovery files can still be staged.",
              ) +
              " " +
              result.entries.map((e) => e.name).join(", ");
          } else if (!result.complete) throw Error();
          else notice.remove();
        })
        .catch(() => {
          if (card.isConnected)
            notice.textContent = t(
              "Snapshot restrictions could not be verified. Registration requires a separate check.",
            );
        });
    }
    card.append(restoreControls(set.id, set.vmId!, true, submitted, original));
    if (!original) {
      const validation = el("details");
      validation.append(el("summary", t("Test restore")));
      const staged = jobs
        .filter(
          (j) =>
            j.state === "succeeded" &&
            j.plan.change.kind === "restore.stage" &&
            j.plan.change.mode === "isolated-validation" &&
            j.plan.change.vmId === set.vmId &&
            j.plan.change.target === set.id &&
            j.plan.before?.repository === directory &&
            j.plan.before?.destination === settings.restoreDirectory,
        )
        .sort((a, b) => (b.updated || "").localeCompare(a.updated || ""))[0];
      const registered =
        staged &&
        jobs.some(
          (j) =>
            j.state === "succeeded" &&
            j.plan.change.kind === "restore.define" &&
            j.plan.change.mode === "isolated-validation" &&
            j.plan.change.vmId === set.vmId &&
            j.plan.change.target === staged.plan.id &&
            !!staged.plan.before?.newVM &&
            j.plan.before?.newVM === staged.plan.before.newVM &&
            j.plan.before?.repository === directory &&
            j.plan.before.destination === settings.restoreDirectory,
        );
      if (!staged?.plan.id) {
        validation.append(
          el(
            "p",
            t(
              "Stage a separate recovery copy above. Return here to register it and test its boot.",
            ),
          ),
        );
      } else {
        const kind = registered ? "restore.boot-test" : "restore.define";
        validation.append(
          el(
            "p",
            registered
              ? t(
                  "Start the isolated recovery VM and wait for a guest OS response. It stays running for inspection.",
                )
              : t(
                  "Every staged file is verified before defining the isolated VM. The VM remains stopped and autostart stays disabled.",
                ),
          ),
        );
        reviewed(
          validation,
          registered ? "Review boot test" : "Review isolated VM registration",
          registered
            ? "Start recovery VM and test boot"
            : "Define stopped recovery VM",
          () => ({
            kind,
            mode: "isolated-validation",
            vmId: set.vmId!,
            target: staged.plan.id!,
            value: "",
          }),
          (p) => [p.before.newName, p.before.newVM, set.id].join(" · "),
          true,
          submitted,
        );
      }
      card.append(validation);
    }
    actions.push(card);
  }
  actions.push(
    externalCopyPanel(set, settings, directory, jobs, submitted),
    backupFiles(set, settings, jobs, directory),
    cleanupPanel(set),
    complete && settings.stateDirectory
      ? integrityPanel(set, submitted)
      : blockedAction(
          "Backup integrity check",
          complete
            ? "Select an operation state directory in Storage settings."
            : "Integrity checking requires a completed set with a known VM UUID.",
        ),
  );
  panel.classList.add("avm-component-page");
  panel.append(componentSettings(actions, actions[0], "actions"));
  return panel;
}

export function backupView(
  settings: Settings,
  vms: VM[],
  submitted: () => Promise<void>,
  selection: RecoverySelection,
  actions: {
    policy: (vm: VM) => HTMLElement;
    schedule: (vm: VM) => HTMLElement;
    selectionChanged: (replace: boolean) => void;
    switchView: (vm: VM, key: string) => void;
    openScheduler: () => void;
    openSettings: (section: string) => void;
    openTask:(vm:VM,id:string)=>void;
  },
  jobs: Job[],
  filter: BackupFilter,
  vm?: VM,
  navigationSlot?: HTMLElement,
) {
  let sets: BackupSet[] = [];
  let directory = "";
  let configured = false;
  let center: ReturnType<typeof backupCenter> | undefined;
  let snapshotsByVM = new Map<string, Promise<SnapshotInventory>>();
  function snapshots(id: string) {
    let request = snapshotsByVM.get(id);
    if (!request) {
      request = api("snapshots", undefined, { vmId: id }).then(
        (s: SnapshotInventory) => {
          if (
            s.vmId?.toLowerCase() !== id.toLowerCase() ||
            !Array.isArray(s.entries)
          )
            throw Error();
          return s;
        },
      );
      snapshotsByVM.set(id, request);
    }
    return request;
  }
  function vmTools(vm: VM): Section[] {
    return [
      {
        key: "create",
        title: t("Create backup"),
        icon: "plus",
        open: () => {
          const root = el("div", "", "avm-hardware");
          const running = vm.state === "running";
          const seconds = settings.backupShutdownSeconds?.[vm.uuid] || 0;
          const allowed = settings.enabled && settings.allowChanges;
          if (!settings.backupDirectory || !settings.stateDirectory)
            return blockedAction(
              "Create backup",
              "Select backup and operation state directories in Storage settings.",
            );
          root.append(
            running
              ? protectionForm(vm, "backup.live", allowed, submitted)
              : blockedAction(
                  "Live disk backup",
                  "This operation requires a running VM.",
                ),
          );
          root.append(
            incrementalCreator(
              vm,
              settings,
              sets,
              snapshots(vm.uuid),
              submitted,
            ),
          );
          if (running && !seconds)
            root.append(
              blockedAction(
                "Stopped VM backup",
                "This running VM has no permission to shut down for a full backup. Review Backup downtime in the VM backup policy.",
              ),
            );
          else {
            const full = el("section", "", "avm-card");
            full.append(
              el("h4", t("Stopped VM backup")),
              backupCreator(vm, allowed, seconds, submitted),
            );
            root.append(full);
          }
          return root;
        },
      },
      {
        key: "policy",
        title: t("VM backup policy"),
        icon: "sliders",
        open: () => actions.policy(vm),
      },
      {
        key: vmScheduleItem(settings, vm.uuid),
        title: t("Backup schedule"),
        icon: "calendar",
        open: () => actions.schedule(vm),
      },
    ];
  }
  function navigation(panel: HTMLElement, owner: VM | undefined, key: string) {
    if (vm) return panel;
    if (owner && !owner.error) {
      const link = button("Open VM backups", () =>
        actions.switchView(owner, key),
      );
      link.dataset.navFocus = "vm-backup/" + owner.uuid + "/" + key;
      const header = panel.querySelector("header") || panel;
      if (header === panel) panel.prepend(link);
      else header.append(link);
    } else {
      panel.prepend(
        el(
          "p",
          t("The source VM is unavailable in the current inventory."),
          "avm-guidance",
        ),
      );
    }
    return panel;
  }
  function filteredSets() {
    const id = vm?.uuid.toLowerCase() || filter.vmId;
    const text = vm ? "" : filter.query.trim().toLowerCase();
    const owners = new Map(vms.map((v) => [v.uuid.toLowerCase(), v]));
    return sets.filter((set) => {
      const owner = set.vmId?.toLowerCase();
      return (
        (!id || owner === id) &&
        (!text ||
          [
            set.id,
            owner,
            owner && owners.get(owner)?.name,
            set.vmName,
            statusLabel(set),
          ].some((value) => value?.toLowerCase().includes(text)))
      );
    });
  }
  function sections(): Section[] {
    const id = vm?.uuid.toLowerCase() || filter.vmId;
    const text = vm ? "" : filter.query.trim();
    const owners = new Map(vms.map(v => [v.uuid.toLowerCase(), v]));
    const visible = filteredSets();
    const entries: Section[] = visible.map((set) => {
      const key = "set:" + set.id;
      const date = set.created ? new Date(set.created).toLocaleString() : "";
      const owner = set.vmId ? owners.get(set.vmId.toLowerCase()) : undefined;
      return {
        key,
        title: vm ? date || set.id : set.vmName || owner?.name || set.id,
        detail: [!vm && date, statusLabel(set), set.id.slice(0, 8)]
          .filter(Boolean)
          .join(" · "),
        icon: "archive",
        open: () =>
          navigation(
            backupPanel(
              set,
              settings,
              directory,
              owner,
              jobs,
              snapshots,
              submitted,
            ),
            owner,
            key,
          ),
      };
    });
    if (
      selection.key.startsWith("set:") &&
      !entries.some((s) => s.key === selection.key)
    ) {
      const missing = selection.key;
      entries.unshift({
        key: missing,
        title: t("Selected backup unavailable"),
        detail: missing.slice(4),
        icon: "archive",
        open: () =>
          blockedAction(
            "Selected backup unavailable",
            "Refresh the repository or select another backup set.",
          ),
      });
    }
    center?.showEmpty(configured && !visible.length && !!(text || id));
    const target = vm || owners.get(id);
    // Resolve unqualified links from earlier versions and the coverage table.
    if (target && selection.key === "schedule") selection.key = vmScheduleItem(settings, target.uuid);
    if (target && !target.error) {
      for (const item of vmTools(target)) {
        entries.push({
          ...item,
          open: () => navigation(item.open(), target, item.key!),
        });
      }
    }
    if (selection.key.startsWith("schedule:") && !entries.some(s => s.key === selection.key))
      entries.unshift(unavailableSchedule(selection.key, target ? {settings, vmId:target.uuid} : undefined));
    const pinned = /^external:(set|chain):([a-f0-9]{32}):([a-f0-9]{32})$/.exec(selection.key);
    if (pinned) {
      entries.push({key:selection.key,title:t("Selected external backup"),detail:pinned[3],icon:"cloud",
        open:() => id ? externalBackups(settings,id,submitted,{targetId:pinned[2],setId:pinned[3],chain:pinned[1]==="chain"})
          : blockedAction("Selected backup unavailable", "Select the source VM to view this external copy.")});
    }
    entries.push({
      key: "external",
      title: t("External backup copies"),
      icon: "cloud",
      open: () => {
        const panel = externalBackups(settings, vm?.uuid || filter.vmId || undefined, submitted);
        if (!vm && vms.length === 0) {
          const guide = el("section", "", "avm-guidance");
          const steps = el("ol");
          steps.append(
            el("li", t("Select local operation, backup and restore directories on mounted pools.")),
            el("li", t("Add the original external destination and its credentials. Encrypted copies require the original recovery key.")),
            el("li", t("Retrieve a stopped full backup below. Open the local set and select Restore with original UUID.")),
            el("li", t("Prevent the source host from starting the VM. Open the staging task to review registration, then check hardware and networks before starting the recovered VM.")),
          );
          guide.append(el("h3", t("Recover on a replacement host")), steps,
            button("Open storage settings", () => actions.openSettings("Storage")),
            button("Open destination settings", () => actions.openSettings("External backup destinations")));
          panel.prepend(guide);
        }
        return panel;
      },
    });
    return entries;
  }
  const workspace = vm ? undefined : hostRecords("Backup management");
  const menu = recoveryMenu(
    "Backup sets",
    "Refresh backup sets",
    "Reading backup manifests",
    selection,
    async () => {
      snapshotsByVM = new Map();
      sets = [];
      directory = "";
      configured = false;
      center?.update();
      center?.showEmpty(false);
      const result: BackupInventory = await api(
        "backups",
        undefined,
        vm ? { vmId: vm.uuid } : {},
      );
      if (
        (result.vmId || "").toLowerCase() !== (vm?.uuid || "").toLowerCase() ||
        !Array.isArray(result.sets) ||
        (vm &&
          result.sets.some(
            (s) => s.vmId?.toLowerCase() !== vm.uuid.toLowerCase(),
          ))
      )
        throw Error(t("Backup response belongs to another selection."));
      configured = result.configured;
      if (!configured)
        return {
          entries: [],
          notice: t("Select a backup directory in Storage settings."),
        };
      directory = result.directory;
      sets = [...result.sets].sort(
        (a, b) =>
          (Date.parse(b.created || "") || 0) -
            (Date.parse(a.created || "") || 0) || a.id.localeCompare(b.id),
      );
      center?.update(sets);
      return {
        entries: [],
        observedAt: result.observedAt,
        notice: t(
          sets.length ? "Backup manifests loaded" : "No backup sets recorded",
        ),
      };
    },
    sections,
    (redraw) => {
      center = backupCenter(
        vms,
        settings,
        filter,
        (key, replace) => {
          // Typing a broader search or clearing a VM filter keeps the open set
          // if it is still one of the visible results.
          if (key || !filteredSets().some(set => "set:" + set.id === selection.key)) selection.key = key;
          redraw(replace, true);
        },
        actions.openScheduler, actions.openTask, vm,
      );
      if (vm) {
        const link = button("Open in backup management", () => actions.switchView(vm, selection.key));
        link.dataset.navFocus = "backup-center/" + vm.uuid;
        center.root.prepend(link);
      }
      if (workspace) {
        workspace.heading.append(center.root);
        workspace.root.append(center.coverage);
        return el("div");
      }
      return center.root;
    },
    actions.selectionChanged, 0, workspace?.rail || navigationSlot,
    () => recordsReady(workspace?.root || navigationSlot?.closest<HTMLElement>(".avm-vm-backups") || undefined),
  );
  if (!workspace) return menu;
  workspace.detail.append(menu);
  return workspace.root;
}

function externalCopyPanel(
  set: BackupSet,
  settings: Settings,
  directory: string,
  jobs: Job[],
  submitted: () => Promise<void>,
) {
  const root = el("section", "", "avm-card");
  root.append(
    el("h4", t("External backup copies")),
    el(
      "p",
      t(
        "Send an independent, verified copy to another Unraid host, a mounted NAS share or S3-compatible storage. The complete set includes any firmware and TPM state.",
      ),
    ),
  );
  if (set.vmId && settings.backupTargets?.some(d => d.kind === 's3')) root.append(watchTransfers(set.vmId,set.id));
  const copies = jobs
    .filter(
      (j) =>
        j.plan.change.kind === "backup.copy" &&
        j.plan.change.target === set.id &&
        j.plan.change.vmId === set.vmId &&
        j.plan.before?.repository === directory,
    )
    .sort((a, b) => (b.updated || "").localeCompare(a.updated || ""));
  if (copies.length) {
    const list = el("ul");
    for (const j of copies.slice(0, 12))
      list.append(
        el(
          "li",
          [
            j.plan.before?.externalName || j.plan.change.value,
            t(j.state),
            j.updated && new Date(j.updated).toLocaleString(),
            j.state === "succeeded"
              ? t("Verified at completion")
              : t("See Tasks for progress or recovery"),
          ]
            .filter(Boolean)
            .join(" · "),
        ),
      );
    root.append(
      list,
      el(
        "p",
        t(
          "Recorded results describe the last transfer. Later deletion or changes on the other host are not monitored.",
        ),
      ),
    );
  } else
    root.append(
      el("p", t("No external copy task is recorded for this backup.")),
    );
  const peers = settings.hosts || [],
    destinations = settings.backupTargets || [],
    host = el("select");
  for (const p of peers) {
    const o = el("option", p.label);
    o.value = p.label;
    host.append(o);
  }
  for (const p of destinations) {
    const o = el(
      "option",
      p.name + " · " + (p.kind === "s3" ? "S3" : "SMB / NFS"),
    );
    o.value = "external:" + p.id;
    o.dataset.targetId = p.id;
    host.append(o);
  }
  root.append(
    field("Backup destination host", host),
    el(
      "p",
      t(
        "Verification reads the full remote copy back. Cloud providers may charge for requests and downloaded data.",
      ),
    ),
  );
  const reason =
    set.status !== "completed" || !set.vmId
      ? "Choose a completed backup before copying."
      : !settings.enabled || !settings.allowChanges
        ? "Enable experimental changes in Settings to run this operation."
        : !settings.stateDirectory
          ? "Select an operation state directory in Storage settings."
          : !peers.length && !destinations.length
            ? "Configure an external backup destination or a paired host in Settings."
            : "";
  root.append(
    el(
      "p",
      t(
        "For another Unraid host, enable receiving copies and authorize the restricted SSH key. NAS and S3 destinations are configured in External backup destinations. S3 retention can be configured per destination.",
      ),
    ),
  );
  if (reason) root.append(el("p", t(reason), "avm-guidance avm-blocked"));
  reviewed(
    root,
    "Review external copy",
    "Copy backup",
    () => ({
      kind: "backup.copy",
      mode: host.selectedOptions[0]?.dataset.targetId ? "external" : "remote",
      vmId: set.vmId!,
      target: set.id,
      value: host.selectedOptions[0]?.dataset.targetId || host.value,
    }),
    (p) =>
      [
        host.value,
        p.before.destination,
        ...(p.before.autoPruneKeep ? [t("Automatic cleanup after verification") + " · " + t("Copies to keep per VM") + " · " + p.before.autoPruneKeep] : []),
        t("No VM is changed. No existing backup is overwritten."),
      ].join(" · "),
    !reason,
    submitted,
  );
  return root;
}
