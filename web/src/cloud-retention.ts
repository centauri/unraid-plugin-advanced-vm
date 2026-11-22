// SPDX-License-Identifier: GPL-2.0-only
import { api } from "./api";
import { button, el, field, input } from "./dom";
import { formatBytes } from "./library";
import { t } from "./i18n";
import type { BackupTarget } from "./backup-targets";

type Row = {
  id: string;
  vmId?: string;
  name?: string;
  created?: string;
  bytes: number;
  decision: string;
  reason: string;
};
type Report = {
  destination: string;
  keep: number;
  candidates: number;
  candidateBytes: number;
  blocked?: string;
  rows: Row[];
};
const decisions: Record<string, string> = {
  keep: "Keep",
  candidate: "Cleanup candidate",
  protected: "Protected",
};
export function retentionPreview(
  target: BackupTarget,
  vmId?: string,
  saved = () => true,
) {
  const node = el("section"),
    result = el("div"),
    status = el("p");
  status.setAttribute("role", "status");
  let generation = 0;
  const read = button("Preview retention", async () => {
    const keep = target.keepCopies ?? 0,
      current = ++generation;
    read.disabled = true;
    result.replaceChildren();
    status.textContent = t("Checking remote copies and recovery holds…");
    try {
      const query: Record<string, string> = {
        targetId: target.id,
        keep: String(keep),
      };
      if (vmId) query.vmId = vmId;
      const report: Report = await api("cloud-retention", undefined, query);
      if (current !== generation || !node.isConnected) return;
      if (
        report.destination !== target.id ||
        report.keep !== keep ||
        !Array.isArray(report.rows)
      )
        throw Error(t("The retention preview changed. Refresh the preview."));
      status.textContent = [
        t("Cleanup candidates") + " · " + report.candidates,
        formatBytes(report.candidateBytes) ?? "0 B",
      ].join(" · ");
      result.append(
        el(
          "p",
          t(
            "This preview checks completion records and part sizes. Before cleanup, the plugin reads back and checksums the retained copies.",
          ),
        ),
      );
      if (report.blocked)
        result.append(el("p", t(report.blocked), "avm-guidance avm-blocked"));
      if (!report.rows.length) {
        result.append(el("p", t("No external copies found.")));
        return;
      }
      const table = el("table"),
        header = table.createTHead().insertRow();
      for (const label of [
        "Virtual machine",
        "Backup set",
        "Created",
        "Payload size",
        "Decision",
        "Reason",
      ])
        header.append(el("th", t(label)));
      const body = table.createTBody();
      for (const row of report.rows) {
        const cells = [
          row.name || row.vmId || "—",
          row.id,
          row.created ? new Date(row.created).toLocaleString() : "—",
          row.bytes ? formatBytes(row.bytes) : "—",
          t(decisions[row.decision] ?? "Protected"),
          t(row.reason),
        ];
        const tr = body.insertRow();
        for (const text of cells) tr.append(el("td", text));
      }
      result.append(table);
    } catch (e) {
      if (current === generation) status.textContent = t((e as Error).message);
    } finally {
      if (current === generation) read.disabled = !saved();
    }
  });
  const reset = () => {
    generation++;
    result.replaceChildren();
    status.textContent = saved()
      ? ""
      : t(
          "Save the destination connection settings before previewing retention.",
        );
    read.disabled = !saved();
  };
  node.append(read, status, result);
  reset();
  return { node, reset };
}
export function retentionFields(
  target: BackupTarget,
  edited: () => void,
  saved: () => boolean,
) {
  const box = el("fieldset"),
    count = input(String(target.keepCopies ?? 0), "number"),
    automatic = input("", "checkbox");
  count.min = "0";
  count.max = "100";
  count.step = "1";
  automatic.checked = !!target.autoPrune;
  automatic.disabled = !target.keepCopies;
  const preview = retentionPreview(target, undefined, saved);
  count.oninput = () => {
    const n = count.valueAsNumber;
    if (n === 0) delete target.keepCopies;
    else target.keepCopies = Number.isInteger(n) ? n : -1;
    automatic.disabled = !Number.isInteger(n) || n < 1 || n > 100;
    if (automatic.disabled) {
      automatic.checked = false;
      delete target.autoPrune;
    }
    edited();
  };
  automatic.onchange = () => {
    if (automatic.checked) target.autoPrune = true;
    else delete target.autoPrune;
    edited();
  };
  box.append(
    el("legend", t("External copy retention")),
    field("Copies to keep per VM", count),
    el(
      "p",
      t(
        "Choose 1 to 100, or 0 to disable. The newest complete stopped-VM backup is also protected.",
      ),
    ),
    field("Automatically clean up after a verified copy", automatic),
    el(
      "p",
      t(
        "Cleanup applies to older copies of the same VM and source host at this destination. Preview the current inventory before applying changes.",
      ),
    ),
    preview.node,
  );
  return { node: box, reset: preview.reset };
}
