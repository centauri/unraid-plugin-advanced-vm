// SPDX-License-Identifier: GPL-2.0-only
import { button, el } from "./dom";
import { t } from "./i18n";
import { sectionMenu, type Section } from "./sections";

export type RecoverySelection = { key: string };
export type RecoveryList = {
  entries: Section[];
  notice: string;
  observedAt?: string;
  warnings?: string[];
};

// Load once when the user opens the tab. Selection and redraws within the menu use
// the same observation. Refresh removes every old confirmation before reading again.
export function recoveryMenu(
  label: string,
  refreshLabel: string,
  loading: string,
  selection: RecoverySelection,
  read: () => Promise<RecoveryList>,
  tools: () => Section[],
  toolbar?: (redraw: () => void) => HTMLElement,
) {
  const root = el("section", "", "avm-recovery");
  const bar = el("div", "", "avm-recovery-bar");
  const notice = el("span");
  const stamp = el("small");
  notice.setAttribute("role", "status");
  const warnings = el("div"),
    body = el("div");
  const refresh = button(refreshLabel, load);
  const state = el("div");
  state.append(notice, stamp);
  bar.append(state, refresh);
  let entries: Section[] = [];
  function redraw() {
    if (refresh.disabled) return;
    body.replaceChildren();
    const choices = [...entries, ...tools()];
    if (!choices.length) return;
    const menu = sectionMenu(label, choices, selection.key, (key) => (selection.key = key));
    menu.classList.add("avm-devices");
    body.append(menu);
  }
  if (toolbar) root.append(toolbar(redraw));
  root.append(bar, warnings, body);
  async function load() {
    refresh.disabled = true;
    notice.textContent = t(loading);
    stamp.textContent = "";
    body.replaceChildren();
    warnings.replaceChildren();
    entries = [];
    try {
      const result = await read();
      if (!root.isConnected) return;
      entries = result.entries;
      notice.textContent = result.notice;
      if (result.observedAt && Number.isFinite(Date.parse(result.observedAt)))
        stamp.textContent =
          " · " +
          t("Last observed") +
          " " +
          new Date(result.observedAt).toLocaleTimeString();
      for (const message of result.warnings || [])
        warnings.append(el("p", message, "avm-warning"));
    } catch (error) {
      if (!root.isConnected) return;
      notice.textContent = (error as Error).message;
    } finally {
      refresh.disabled = false;
    }
    redraw();
  }
  void load();
  return root;
}

export function blockedAction(heading: string, reason: string) {
  const panel = el("section", "", "avm-card");
  panel.append(
    el("h4", t(heading)),
    el("p", t(reason), "avm-guidance avm-blocked"),
  );
  return panel;
}
