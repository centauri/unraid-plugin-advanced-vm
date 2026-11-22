// SPDX-License-Identifier: GPL-2.0-only
import { componentSettings } from "./component-settings";
import { api } from "./api";
import { button, el } from "./dom";
import { t } from "./i18n";
import { readWhileOpen } from "./live-read";
import type { Job, VM } from "./types";

export function diskSources(vm: VM, target: string): string[] {
  const paths = [vm.active, vm.saved].flatMap((definition) =>
    (definition?.disks || [])
      .filter((disk) => disk.target === target)
      .map((disk) => disk.source || disk.displaySource || ""),
  );
  return [...new Set(paths)].sort();
}

export type DiskSelection = { vm: string; key: string; sources: string[]; poolSource?: string };
type Submit = (job: { id: string }) => Promise<void>;
type Editor = (submit: Submit) => HTMLElement;

export function diskEditors(
  vmId: string,
  editors: Editor[],
  openTask: (id: string) => void,
  update: (vm: VM, job: Job) => boolean,
) {
  const card = el("div");
  const slots = editors.map((make) => {
    const slot = el("div");
    let dirty = false;
    function refresh() {
      dirty = false;
      slot.replaceChildren(
        make(async ({ id }) => {
          if (!slot.isConnected || !id) return;
          const message = el("span", t("Task submitted"));
          message.setAttribute("aria-live", "polite");
          const task = button("View task", () => openTask(id));
          const feedback = el("div", "", "avm-adapter-result");
          feedback.append(message, task);
          const editor = slot.firstElementChild as HTMLElement;
          editor.inert = true;
          slot.append(feedback);
          task.focus({ preventScroll: true });
          readWhileOpen(
            feedback,
            async () => {
              try {
                const history: { jobs: Job[] } = await api(
                  "task-history",
                  undefined,
                  { vmId, taskId: id },
                );
                if (!feedback.isConnected) return;
                const job = history.jobs?.find(
                  (j) => j.id === id && j.plan?.change.vmId === vmId,
                );
                if (!job) return;
                message.textContent =
                  t(job.state) + (job.message ? " · " + t(job.message) : "");
                if (["queued", "running", "verifying"].includes(job.state))
                  return;
                const inventory: VM[] = await api("vms");
                if (!feedback.isConnected) return;
                const fresh = inventory.find(
                  (v) => v.uuid === vmId && !v.error,
                );
                const focused = document.activeElement === task;
                // Moving the result out of the watched node stops polling. Other drafts retain their inputs.
                const result = el("div", "", "avm-adapter-result");
                result.append(message, task);
                if (!fresh || !update(fresh, job)) {
                  card.replaceChildren(
                    el(
                      "p",
                      t(
                        "This device is no longer available. Select another device.",
                      ),
                    ),
                    result,
                  );
                } else {
                  for (const item of slots)
                    if (item.slot === slot || item.pristine()) item.refresh();
                  slot.append(result);
                }
                if (focused) task.focus({ preventScroll: true });
              } catch {
                message.textContent = t(
                  "Status could not be verified. Check the task before trying again.",
                );
              }
            },
            2500,
          );
        }),
      );
    }
    const changed = () => {
      dirty = true;
    };
    slot.addEventListener("input", changed);
    slot.addEventListener("change", changed);
    refresh();

    return {
      slot,
      refresh,
      pristine: () => !dirty && !slot.querySelector("[inert]"),
    };
  });
  const forms = slots.map(item => item.slot);
  card.append(componentSettings(forms, forms[1]));
  return card;
}
