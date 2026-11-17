// SPDX-License-Identifier: GPL-2.0-only
import { api } from "./api";
import { el } from "./dom";
import { t } from "./i18n";
import { blockedAction } from "./recovery-menu";
import type { Section } from "./sections";
import type { Settings } from "./types";

const paths = {
  stateDirectory: "Select an operation state directory in Storage settings.",
  transferDirectory: "Select a transfer directory in Storage settings.",
  backupDirectory: "Select a backup directory in Storage settings.",
  templateDirectory:
    "Select a template directory in Templates & Provisioning settings.",
  instanceDirectory:
    "Select a provisioned VM directory in Templates & Provisioning settings.",
};
type Path = keyof typeof paths;
export async function libraryContext() {
  const [s, storage, status] = await Promise.all([
    api("settings") as Promise<Settings>,
    api("settings-storage").catch((e: Error) => ({ error: e.message })),
    api("status").catch((e: Error) => ({ error: e.message })),
  ]);
  function conditions(...required: Path[]) {
    const reasons: string[] = [];
    if (!s.enabled) reasons.push(t("The service is disabled in General."));
    if (!s.allowChanges)
      reasons.push(t("Experimental VM changes are disabled."));
    if (status.compatible === false)
      reasons.push(t("This host version does not support VM changes."));
    if (status.error || storage.error)
      reasons.push(
        t("Status unavailable") + " · " + (status.error || storage.error),
      );
    if (storage.revision && s.revision && storage.revision !== s.revision)
      reasons.push(t("Settings changed. Refresh this inventory."));
    for (const key of required) {
      if (!s[key]) reasons.push(t(paths[key]));
      else if (storage.failures?.[key])
        reasons.push(s[key] + " · " + storage.failures[key]);
    }
    return reasons;
  }
  return { s, conditions };
}
export type LibraryContext = Awaited<ReturnType<typeof libraryContext>>;
export function recordPanel(
  name: string,
  kind: string,
  rows: [string, string | undefined][],
  actions: HTMLElement[],
) {
  const root = el("article", "", "avm-library-record"),
    header = el("header"),
    cols = el("div", "", "avm-library-columns");
  header.append(el("h2", name), el("span", t(kind), "avm-badge"));
  const detail = el("section", "", "avm-card"),
    facts = el("dl", "", "avm-snapshot-meta");
  detail.append(el("h3", t("Details")), facts);
  for (const [key, value] of rows)
    if (value) facts.append(el("dt", t(key)), el("dd", value));
  const tools = el("div", "", "avm-library-actions");
  tools.append(...actions);
  cols.append(detail, tools);
  root.append(header, cols);
  return root;
}
export function emptyEntry(
  title: string,
  key: string,
  reason: string,
): Section {
  return {
    title: t(title),
    key,
    icon: "folder-open-o",
    open: () => blockedAction(title, reason),
  };
}
export function preserveMissing(items: Section[], key: string) {
  if (
    /^(template|backup|file|vm):/.test(key) &&
    !items.some((i) => i.key === key)
  )
    items.push(
      emptyEntry(
        "Selection unavailable",
        key,
        "The selected item is no longer in this inventory. Select another item.",
      ),
    );
  return items;
}
export function formatBytes(n?: number) {
  if (n === undefined || !Number.isFinite(n)) return undefined;
  const unit =
    n >= 2 ** 30 ? "GiB" : n >= 2 ** 20 ? "MiB" : n >= 1024 ? "KiB" : "B";
  return (
    (n / { GiB: 2 ** 30, MiB: 2 ** 20, KiB: 1024, B: 1 }[unit]).toLocaleString(
      undefined,
      { maximumFractionDigits: 2 },
    ) +
    " " +
    unit
  );
}
export function dateText(s?: string) {
  return s && Number.isFinite(Date.parse(s))
    ? new Date(s).toLocaleString()
    : undefined;
}
export function nameProblem(v: string) {
  if (!v) return t("Enter a name to review this operation.");
  return v !== v.trim() || !/^[a-z0-9][a-z0-9 ._-]{0,79}$/i.test(v)
    ? t(
        "Use up to 80 letters, digits, spaces, dots, underscores or hyphens. Start with a letter or digit.",
      )
    : "";
}
