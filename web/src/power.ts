// SPDX-License-Identifier: GPL-2.0-only
import { api } from "./api";
import { button, el } from "./dom";
import { t } from "./i18n";
import type { Change, Job, Plan, Settings, VM } from "./types";

type PowerState = {
  busy: boolean;
  locked: boolean;
  retryable?: boolean;
  message: string;
  error: boolean;
  job: string;
  kind: string;
  paint?: () => void;
};
// Keep a submitted operation visible when the user changes VM tabs. Nothing
// here persists to flash; the daemon's journal remains the authority.
const states = new Map<string, PowerState>();
const active = (job: Job) =>
  ["queued", "running", "verifying"].includes(job.state);
const choices: Record<string, [string, string][]> = {
  "shut off": [["vm.start", "Start VM"]],
  running: [
    ["vm.shutdown", "Shut down"],
    ["vm.restart", "Restart VM"],
    ["vm.pause", "Pause"],
  ],
  paused: [["vm.resume", "Resume"]],
};
const pending: Record<string, string> = {
  "vm.start": "Starting VM…",
  "startup.start": "Starting VM and dependencies…",
  "vm.shutdown": "Waiting for graceful shutdown…",
  "vm.restart": "Shutting down gracefully, then starting again…",
  "vm.pause": "Pausing VM…",
  "vm.resume": "Resuming VM…",
};
const completed: Record<string, string> = {
  "vm.start": "VM started.",
  "startup.start": "Startup dependencies completed.",
  "vm.shutdown": "VM shut down.",
  "vm.restart": "VM restarted.",
  "vm.pause": "VM paused.",
  "vm.resume": "VM resumed.",
};
export function powerControls(
  vm: VM,
  settings: Settings,
  inventory: VM[],
  jobs: Job[],
  refreshed: () => Promise<void>,
  showTask: (id: string) => void,
) {
  const root = el("div", "", "avm-power-controls");
  if (vm.error) return root;
  let state = states.get(vm.uuid);
  if (!state) {
    state = {
      busy: false,
      locked: false,
      error: false,
      message: "",
      job: "",
      kind: "",
    };
    states.set(vm.uuid, state);
  }
  const current = state;
  const menu = el("details", "", "avm-power-menu"),
    trigger = el("summary", t("Power"));
  const options = el("div", "", "avm-console-options");
  menu.append(trigger, options);
  const note = el("div", "", "avm-power-status"),
    message = el("span");
  message.setAttribute("role", "status");
  message.setAttribute("aria-live", "polite");
  const task = button("Open task", () => showTask(current.job));
  const refresh = button("Refresh VM", async () => {
    refresh.disabled = true;
    try {
      await refreshed();
      if (current.retryable) {
        current.locked = false;
        current.message = "";
        current.error = false;
        current.paint?.();
      }
    } catch (error) {
      current.error = true;
      current.message = t((error as Error).message);
      current.paint?.();
    } finally {
      refresh.disabled = false;
    }
  });
  const confirm = el("div", "", "avm-power-confirm");
  confirm.hidden = true;
  confirm.setAttribute("role", "group");
  confirm.setAttribute("aria-label", t("Confirm power action"));
  note.append(message, task, refresh);
  root.append(menu, note, confirm);
  const blocked = !settings.enabled
    ? "Enable the service in General settings."
    : !settings.allowChanges
      ? "Enable experimental VM changes in Settings."
      : !settings.stateDirectory
        ? "Select an operation state directory in Storage settings."
        : "";
  const buttons: HTMLButtonElement[] = [];
  function paint() {
    if (!root.isConnected) return;
    for (const b of buttons)
      b.disabled =
        !!blocked || current.busy || current.locked || !confirm.hidden;
    message.textContent = current.message;
    note.classList.toggle("avm-error", current.error);
    note.hidden = !current.message;
    task.hidden = !current.job && !current.locked;
    refresh.hidden = !current.error;
    root.setAttribute("aria-busy", String(current.busy));
  }
  current.paint = paint;
  function cancel() {
    confirm.hidden = true;
    confirm.replaceChildren();
    paint();
    trigger.focus();
  }
  root.addEventListener("keydown", (event) => {
    if (event.key === "Escape") {
      menu.open = false;
      if (!confirm.hidden) cancel();
      else trigger.focus();
    }
  });
  menu.addEventListener("focusout", (event) => {
    if (
      event.relatedTarget instanceof Node &&
      !menu.contains(event.relatedTarget)
    )
      menu.open = false;
  });
  // The existing native startup graph is also used for the compact multi-VM
  // warning. A changed graph is rejected again against the fresh server plan.
  function startupOrder() {
    const order: string[] = [],
      seen = new Set<string>();
    function visit(id: string) {
      if (seen.has(id)) return;
      seen.add(id);
      for (const parent of [
        ...(settings.startupRules?.[id]?.after || []),
      ].sort())
        visit(parent);
      order.push(id);
    }
    visit(vm.uuid);
    return order;
  }
  for (const [kind, label] of choices[vm.state] || []) {
    const dependencies =
      kind === "vm.start" && !!settings.startupRules?.[vm.uuid];
    const b = button(label, () => {
      if (current.busy || current.locked || blocked || !confirm.hidden) return;
      menu.open = false;
      if (kind === "vm.restart" || kind === "vm.pause" || dependencies) {
        confirm.replaceChildren(
          el("strong", vm.name),
          el(
            "p",
            t(
              dependencies
                ? "Starting this VM also checks and starts its dependencies in order."
                : kind === "vm.restart"
                  ? "This interrupts the guest. A full stop/start applies saved hardware changes. If graceful shutdown times out, the VM is not forced off."
                  : "Pausing stops guest execution and interrupts its services. Memory stays allocated until you resume or stop the VM.",
            ),
          ),
        );
        if (dependencies) {
          const list = el("ul");
          for (const id of startupOrder())
            list.append(
              el("li", inventory.find((v) => v.uuid === id)?.name || id),
            );
          confirm.append(list);
        }
        const proceed = button(
          dependencies
            ? "Start with dependencies"
            : kind === "vm.restart"
              ? "Confirm restart"
              : "Confirm pause",
          () => {
            confirm.hidden = true;
            void run(kind, dependencies);
          },
          "avm-primary",
        );
        confirm.append(button("Cancel", cancel), proceed);
        confirm.hidden = false;
        paint();
        proceed.focus();
      } else void run(kind, false);
    });
    b.disabled = !!blocked || current.busy || current.locked;
    buttons.push(b);
    options.append(b);
  }
  options.append(
    el(
      "small",
      t(blocked || "Shutdown is graceful. The VM is never forced off."),
    ),
  );
  // Reloading the page can discover an existing durable power task. Reattach
  // to its status instead of submitting the same action again.
  const existing = jobs.find(
    (j) =>
      active(j) &&
      j.plan.change.vmId === vm.uuid &&
      j.plan.change.kind in pending,
  );
  if (
    existing &&
    existing.id !== current.job &&
    !current.busy &&
    !current.locked
  ) {
    current.job = existing.id;
    current.kind = existing.plan.change.kind;
    current.busy = true;
    current.message = t(pending[current.kind]);
    void watch();
  }
  queueMicrotask(paint);

  async function watch() {
    const deadline = Date.now() + 300000;
    try {
      while (Date.now() < deadline) {
        const page: { jobs: Job[] } = await api("task-history", undefined, {
          vmId: vm.uuid,
          taskId: current.job,
        });
        const job = page.jobs?.find((j) => j.id === current.job);
        if (job && !active(job)) {
          if (job.state !== "succeeded") {
            current.locked = true;
            current.error = true;
            current.message =
              t(
                "Power action needs attention. Open the task before trying again.",
              ) + (job.message ? " " + t(job.message) : "");
          } else {
            current.message = t(completed[current.kind]);
            current.error = false;
          }
          current.paint?.();
          await refreshed();
          return;
        }
        await new Promise((resolve) => setTimeout(resolve, 1000));
      }
      current.locked = true;
      current.message = t(
        "The task continues in the background. Open the task to check its outcome.",
      );
    } catch (error) {
      current.locked = true;
      current.error = true;
      current.message =
        t("Status could not be verified. Check the task before trying again.") +
        " " +
        t((error as Error).message);
    } finally {
      current.busy = false;
      current.paint?.();
    }
  }
  async function run(kind: string, dependencies: boolean) {
    if (current.busy || current.locked || blocked || !root.isConnected) return;
    const request: Change = {
      kind: dependencies ? "startup.start" : kind,
      vmId: vm.uuid,
      mode: dependencies ? "dependencies" : "power",
      target: "",
      value: "",
    };
    current.busy = true;
    current.retryable = false;
    current.error = false;
    current.job = "";
    current.kind = request.kind;
    current.message = t(pending[request.kind]);
    paint();
    let submitting = false;
    try {
      const plan: Plan = await api("", { action: "plan", change: request });
      if (!root.isConnected) {
        current.message = "";
        return;
      }
      if (
        !Number.isFinite(Date.parse(plan.expires)) ||
        Date.now() >= Date.parse(plan.expires) ||
        ["vmId", "kind", "mode", "target", "value"].some(
          (k) => plan.change[k as keyof Change] !== request[k as keyof Change],
        ) ||
        (dependencies
          ? plan.before.order !== startupOrder().join(",")
          : plan.before.state !== vm.state)
      )
        throw Error(
          t(
            "The VM state or startup policy changed. Refresh the VM before trying again.",
          ),
        );
      submitting = true;
      const job: Job = await api("", {
        action: "submit",
        planId: plan.id,
        key: plan.id,
      });
      current.job = job.id;
      current.paint?.();
      await watch();
    } catch (error) {
      current.error = true;
      current.locked = true;
      current.retryable = !submitting;
      current.message =
        (submitting
          ? t(
              "Check the task before trying again. The operation may already have started.",
            ) + " "
          : "") + t((error as Error).message);
    } finally {
      current.busy = false;
      current.paint?.();
    }
  }
  return root;
}
