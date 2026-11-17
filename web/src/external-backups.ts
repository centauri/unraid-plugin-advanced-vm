// SPDX-License-Identifier: GPL-2.0-only
import { api } from "./api";
import { button, el, field } from "./dom";
import { readWhileOpen } from "./live-read";
import { reviewed } from "./provisioning";
import { t } from "./i18n";
import type { BackupSet } from "./backups";
import type { Settings } from "./types";
export function externalBackups(
  settings: Settings,
  vmId: string | undefined,
  done: () => Promise<void>,
) {
  const root = el("article", "", "avm-card"),
    target = el("select"),
    sets = el("select"),
    details = el("section"),
    message = el("p");
  message.setAttribute("role", "status");
  root.append(
    el("h3", t("External backup copies")),
    el(
      "p",
      t(
        "Retrieve a completed external copy to the local backup pool. The existing restore workflow can then recover the VM.",
      ),
    ),
  );
  for (const t of settings.backupTargets || []) {
    const o = el("option", t.name);
    o.value = t.id;
    target.append(o);
  }
  let rows: BackupSet[] = [],
    next = "",
    generation = 0;
  const selected = () => {
    details.replaceChildren();
    const set = rows.find((s) => s.id === sets.value);
    if (!set) return;
    details.append(
      el("h4", set.vmName || set.id),
      el(
        "p",
        [
          set.id,
          set.created && new Date(set.created).toLocaleString(),
          t(set.status),
        ]
          .filter(Boolean)
          .join(" · "),
      ),
    );
    const reason =
      set.status !== "completed" || !set.vmId
        ? "Only completed external backups can be retrieved."
        : !settings.enabled || !settings.allowChanges
          ? "Enable experimental changes in Settings to run this operation."
          : !settings.backupDirectory || !settings.stateDirectory
            ? "Select backup and operation state directories in Storage settings."
            : "";
    if (reason) details.append(el("p", t(reason), "avm-guidance avm-blocked"));
    reviewed(
      details,
      "Review retrieval",
      "Retrieve backup",
      () => ({
        kind: "backup.retrieve",
        mode: "external",
        vmId: set.vmId!,
        target: set.id,
        value: target.value,
      }),
      () =>
        t(
          "Reconstruct and independently verify the complete set on the local backup pool. The VM is not changed.",
        ),
      !reason,
      done,
    );
  };
  const load = async (more = false) => {
    const current = ++generation;
    message.textContent = t("Reading external backup copies…");
    details.replaceChildren();
    moreButton.disabled = true;
    if (!more) {
      rows = [];
      next = "";
      sets.replaceChildren();
    }
    try {
      const query: Record<string, string> = { targetId: target.value };
      if (vmId) query.vmId = vmId;
      if (more && next) query.after = next;
      const result: { sets: BackupSet[]; next?: string } = await api(
        "external-backups",
        undefined,
        query,
      );
      if (current !== generation || !root.isConnected) return;
      rows.push(...result.sets);
      next = result.next || "";
      const value = sets.value;
      sets.replaceChildren();
      for (const s of rows) {
        const option = el(
          "option",
          [
            s.vmName || s.id,
            s.created && new Date(s.created).toLocaleString(),
            t(s.status),
          ]
            .filter(Boolean)
            .join(" · "),
        );
        option.value = s.id;
        sets.append(option);
      }
      if (rows.some((s) => s.id === value)) sets.value = value;
      message.textContent = rows.length
        ? t(
            "External backup metadata loaded. Integrity is checked during retrieval.",
          )
        : t("No matching external backups on this page.");
      moreButton.disabled = !next;
      selected();
    } catch (e) {
      if (current === generation) message.textContent = t((e as Error).message);
    }
  };
  const moreButton = button("Load more external backups", () => load(true));
  moreButton.disabled = true;
  target.onchange = () => void load();
  sets.onchange = selected;
  if (!target.options.length) {
    root.append(
      el(
        "p",
        t(
          "Configure NAS or S3 destinations in Settings → External backup destinations.",
        ),
      ),
    );
    return root;
  }
  root.append(
    field("Backup destination", target),
    field("External backup set", sets),
    message,
    moreButton,
    details,
  );
  readWhileOpen(root, () => load());
  return root;
}
