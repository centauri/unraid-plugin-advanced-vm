// SPDX-License-Identifier: GPL-2.0-only
import { readWhileOpen } from "./live-read";
import { api } from "./api";
import { button, el } from "./dom";
import { t } from "./i18n";
import type { BackupSchedule } from "./types";

export type ScheduleStatus = {
  states: { vmId: string; kind?: string; next?: string }[];
  runs: {
    vmId: string;
    key: string;
    due: string;
    state: string;
    reason: string;
    jobId?: string;
  }[];
  error?: string;
  paused?: string;
  initialized: boolean;
  snapshotWritable?: boolean;
};

const outcomes: Record<string, string> = {
  up_to_date: "Already copied",
  submitted: "Submitted",
  skipped: "Skipped",
  claimed: "Claimed",
  waiting: "Waiting for the backup worker",
  interrupted: "Interrupted",
};
export function scheduleOutcome(state: string) {
  return t(outcomes[state] || state);
}

export function scheduleActivity(
  vmID?: string,
  kind?: "backup" | "snapshot" | "copy",
  saved?: BackupSchedule,
  openTask?: (id: string) => void,
) {
  const panel = el("section", "", "avm-card avm-schedule-activity"),
    output = el("div");
  const selected = !!kind;
  panel.append(el("h3", t("Schedule status")));
  if (selected)
    panel.append(
      el(
        "p",
        t(
          !saved
            ? "No schedule configured"
            : saved.enabled
              ? "Schedule enabled"
              : "Schedule disabled",
        ),
        "avm-badge",
      ),
    );
  output.setAttribute("aria-live", "polite");
  async function load() {
    if (!output.childElementCount)
      output.append(el("p", t("Reading schedule status…")));
    try {
      const data: ScheduleStatus = await api("schedules");
      if (!panel.isConnected) return;
      output.replaceChildren();
      if (data.error)
        output.append(el("p", data.error, "avm-guidance avm-blocked"));
      if (data.paused)
        output.append(el("p", t(data.paused), "avm-guidance avm-blocked"));
      if (kind === "snapshot" && data.snapshotWritable === false)
        output.append(
          el(
            "p",
            t(
              "Snapshot changes require the validated Unraid catalogue version.",
            ),
            "avm-guidance avm-blocked",
          ),
        );
      if (!data.initialized && (!selected || saved?.enabled))
        output.append(
          el(
            "p",
            t(
              "Scheduler has not initialized. Save a schedule and check the selected pool.",
            ),
          ),
        );
      for (const s of data.states || []) {
        const type = s.kind || "backup";
        if ((vmID && s.vmId !== vmID) || (kind && type !== kind)) continue;
        if (
          s.next &&
          !s.next.startsWith("0001-") &&
          (!selected || saved?.enabled)
        )
          output.append(
            el(
              "p",
              t(
                type === "snapshot"
                  ? "Next scheduled snapshot"
                  : type === "copy"
                    ? "Next external copy"
                    : "Next scheduled backup",
              ) +
                ": " +
                s.next +
                " (" +
                t("UTC") +
                ")",
            ),
          );
      }
      const runs = (data.runs || [])
        .filter(
          (r) =>
            (!vmID || r.vmId === vmID) &&
            (!kind ||
              kind ===
                (r.key?.startsWith("schedule:snapshot:")
                  ? "snapshot"
                  : r.key?.startsWith("schedule:copy:")
                    ? "copy"
                    : "backup")),
        )
        .slice(0, 100);
      if (!runs.length)
        output.append(el("p", t("No schedule executions recorded")));
      for (const run of runs) {
        const row = el("article", "", "avm-schedule-run");
        const isSnapshot = run.key?.startsWith("schedule:snapshot:");
        row.append(
          el(
            "strong",
            [
              !selected &&
                t(
                  isSnapshot
                    ? "Snapshot"
                    : run.key?.startsWith("schedule:copy:")
                      ? "External copy"
                      : "Backup",
                ),
              scheduleOutcome(run.state),
              run.due,
            ]
              .filter(Boolean)
              .join(" · "),
          ),
          el("p", t(run.reason)),
        );
        if (!vmID) row.append(el("code", run.vmId));
        if (run.jobId) {
          row.append(el("p", t("Task ID") + " · " + run.jobId));
          if (openTask)
            row.append(button("Open task", () => openTask(run.jobId!)));
        }
        output.append(row);
      }
    } catch (err) {
      if (panel.isConnected)
        output.replaceChildren(el("p", (err as Error).message, "avm-error"));
    }
  }
  panel.append(output);
  readWhileOpen(output, load, 60000);
  return panel;
}
