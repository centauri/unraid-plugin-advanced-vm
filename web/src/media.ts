// SPDX-License-Identifier: GPL-2.0-only
import { api } from "./api";
import { button, el, field, input, select } from "./dom";
import { t } from "./i18n";
import { comparison } from "./operations";
import { browseField } from "./path-picker";
import type { Change, Job, Plan, Settings, VM } from "./types";

// Media changes use the normal validated plan and durable task contracts.
// The user's Load/Eject action supplies consent, without a second review page.
export function opticalMedia(
  vm: VM,
  target: string,
  settings: Settings,
  refreshed: () => Promise<void>,
  showTask: (id: string) => void,
) {
  const card = el("section", "", "avm-card avm-optical-media");
  card.setAttribute("aria-label", t("CD-ROM media"));
  const a = vm.active?.optical?.find((d) => d.target === target);
  const s = vm.saved.optical?.find((d) => d.target === target);
  const drives = (mode: string) =>
    mode === "both" ? [a, s] : [mode === "live" ? a : s];
  const compatible = (mode: string) =>
    drives(mode).every((d) => d?.supported) &&
    (mode !== "both" ||
      (a?.bus === s?.bus &&
        a?.controller === s?.controller &&
        a?.position === s?.position));
  const allowed = (kind: string, mode: string) => {
    const cap = vm.capabilities[kind];
    return (
      !!cap?.available &&
      !!cap.modes?.includes(mode) &&
      compatible(mode) &&
      (kind !== "media.eject" || drives(mode).every((d) => !!d?.source))
    );
  };
  const modes = ["live", "both", "config"].filter(
    (mode) => allowed("media.mount", mode) || allowed("media.eject", mode),
  );
  const mode = select(modes);
  const labels: Record<string, string> = {
    live: "Live · this session only",
    both: "Live · also save for next start",
    config: "On next full start",
  };
  for (const o of mode.options) o.textContent = t(labels[o.value]);
  if (modes.includes("both") && a?.source === s?.source) mode.value = "both";
  const location = input();
  location.maxLength = 4096;
  location.placeholder = t("Click to choose an ISO or enter its path");
  const note = el("p", "", "avm-guidance");
  const status = el("p", "", "avm-media-status");
  status.setAttribute("role", "status");
  status.setAttribute("aria-live", "polite");
  const current = a || s;
  const file = el(
    "strong",
    current?.source?.split("/").pop() || t("Empty drive"),
  );
  file.title = current?.source || "";
  const summary = el("div", "", "avm-media-current");
  summary.append(el("span", "◉", "avm-media-disc"), file);
  if (vm.active && a?.source !== s?.source) {
    summary.append(
      comparison([
        [
          "ISO image path",
          a ? a.source || t("Empty drive") : t("Absent"),
          s ? s.source || t("Empty drive") : t("Absent"),
        ],
      ]),
    );
  }
  let busy = false,
    locked = false,
    taskID = "";
  const load = button(
    "Load ISO",
    () => void change("media.mount"),
    "avm-primary",
  );
  const eject = button("", () => void change("media.eject"), "avm-media-eject");
  eject.setAttribute("aria-label", t("Eject ISO"));
  eject.title = t("Eject ISO");
  const icon = el("i", "", "fa fa-eject");
  icon.setAttribute("aria-hidden", "true");
  eject.append(icon);
  const task = button("Open task", () => showTask(taskID));
  task.hidden = true;
  const refresh = button("Refresh media", async () => {
    refresh.disabled = true;
    try {
      await refreshed();
    } catch (error) {
      status.textContent = t((error as Error).message);
      status.className = "avm-media-status avm-error";
    } finally {
      refresh.disabled = false;
    }
  });
  refresh.hidden = true;
  const actions = el("div", "", "avm-media-actions");
  actions.append(load, eject, task, refresh);
  card.append(
    el("h3", t("CD-ROM media")),
    summary,
    browseField("ISO image path", location, "iso"),
    field("Apply media change", mode),
    note,
    actions,
    status,
  );

  const blocked = !settings.enabled
    ? "Enable the service in General settings."
    : !settings.allowChanges
      ? "VM changes are disabled in Settings"
      : !settings.stateDirectory
        ? "Select an operation state directory in Storage settings."
        : !modes.length
          ? "The selected drive does not support media changes in the current VM state."
          : "";
  function update() {
    load.disabled =
      busy ||
      locked ||
      !!blocked ||
      !allowed("media.mount", mode.value) ||
      !location.value.trim() ||
      drives(mode.value).every((d) => d?.source === location.value.trim());
    eject.disabled =
      busy || locked || !!blocked || !allowed("media.eject", mode.value);
    location.disabled = mode.disabled = busy || locked || !!blocked;
    note.textContent = t(
      blocked ||
        (mode.value === "both"
          ? "Changes immediately and keeps the same media at the next start."
          : mode.value === "live"
            ? "Changes immediately. The saved media for the next start stays unchanged."
            : vm.state === "shut off"
              ? "The VM is stopped. The selected media is used at its next start."
              : "This drive requires a full stop/start to use the saved media."),
    );
    if (!blocked && eject.disabled && !busy && !locked)
      eject.title = t("No removable media in the selected configuration.");
    else eject.title = t("Eject ISO");
    card.setAttribute("aria-busy", String(busy));
  }
  location.addEventListener("input", update);
  mode.addEventListener("change", update);
  location.addEventListener("keydown", (event) => {
    if (event.key === "Enter" && !load.disabled) {
      event.preventDefault();
      void change("media.mount");
    }
  });
  update();

  async function change(kind: string) {
    if (
      busy ||
      locked ||
      !card.isConnected ||
      (kind === "media.mount" ? load.disabled : eject.disabled)
    )
      return;
    const request: Change = {
      vmId: vm.uuid,
      kind,
      target,
      mode: mode.value,
      value: kind === "media.mount" ? location.value.trim() : "",
    };
    busy = true;
    status.className = "avm-media-status";
    status.textContent = t(
      kind === "media.mount" ? "Loading ISO…" : "Ejecting ISO…",
    );
    update();
    let submitting = false;
    try {
      const plan: Plan = await api("", { action: "plan", change: request });
      if (!card.isConnected) return;
      // The current medium must still match what the user saw when clicking.
      // Never silently eject a different ISO selected by another manager.
      const scopes =
        request.mode === "both" ? ["live", "config"] : [request.mode];
      if (
        Date.now() >= Date.parse(plan.expires) ||
        !Number.isFinite(Date.parse(plan.expires)) ||
        ["vmId", "kind", "target", "mode", "value"].some(
          (k) => plan.change[k as keyof Change] !== request[k as keyof Change],
        ) ||
        scopes.some(
          (scope) =>
            plan.beforeScopes?.[scope]?.value !==
            (scope === "live" ? a?.source : s?.source),
        )
      ) {
        locked = true;
        refresh.hidden = false;
        throw Error(
          t("The media changed. Refresh the drive before trying again."),
        );
      }
      submitting = true;
      const job: Job = await api("", {
        action: "submit",
        planId: plan.id,
        key: plan.id,
      });
      taskID = job.id;
      task.hidden = false;
      // Work continues in the daemon if the user navigates away. Poll only
      // this task while this card exists, with a finite UI wait.
      const deadline = Date.now() + 60000;
      while (card.isConnected && Date.now() < deadline) {
        const page: { jobs: Job[] } = await api("task-history", undefined, {
          vmId: vm.uuid,
          taskId: taskID,
        });
        if (!card.isConnected) return;
        const latest = page.jobs?.find((j) => j.id === taskID);
        if (
          latest &&
          !["queued", "running", "verifying"].includes(latest.state)
        ) {
          if (
            latest.state !== "succeeded" ||
            (request.mode !== "config" && !latest.liveVerified) ||
            (request.mode !== "live" && !latest.savedVerified)
          ) {
            locked = true;
            refresh.hidden = false;
            throw Error(
              t("Media change needs attention. Open the task for details.") +
                (latest.message ? " " + t(latest.message) : ""),
            );
          }
          await refreshed();
          return;
        }
        await new Promise((resolve) => setTimeout(resolve, 1000));
      }
      locked = true;
      status.textContent = t(
        "The media task is still being checked. Open the task for its outcome.",
      );
    } catch (error) {
      if (submitting) {
        locked = true;
        task.hidden = false;
        status.textContent =
          t(
            "Check the task before trying again. The operation may already have started.",
          ) + " ";
      } else status.textContent = "";
      status.textContent += t((error as Error).message);
      status.className = "avm-media-status avm-error";
    } finally {
      busy = false;
      update();
    }
  }
  return card;
}
