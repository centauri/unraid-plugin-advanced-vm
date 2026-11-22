// SPDX-License-Identifier: GPL-2.0-only
import {openedRecordSections, showRecordSections} from "./host-records";
import { button, el } from "./dom";
import { readWhileOpen } from "./live-read";
import { t } from "./i18n";
import { sectionMenu, type Section } from "./sections";

export type RecoverySelection = { key: string };
export type RecoveryList = {
  revision?: string;
  entries: Section[];
  notice: string;
  observedAt?: string;
  warnings?: string[];
};

// Manual refresh abandons old confirmations. A visible live menu keeps its panel
// and keyboard focus when the observation has the same revision.
export function recoveryMenu(
  label: string,
  refreshLabel: string,
  loading: string,
  selection: RecoverySelection,
  read: () => Promise<RecoveryList>,
  tools: () => Section[],
  toolbar?: (redraw: (replace?: boolean, keepDetail?: boolean) => void) => HTMLElement,
  selected?: (replace: boolean) => void,
  interval = 0,
  navigationSlot?: HTMLElement,
  onReady?: () => void,
) {
  const root = el("section", "", "avm-recovery");
  const bar = el("div", "", "avm-recovery-bar");
  const notice = el("span");
  const stamp = el("small");
  notice.setAttribute("role", "status");
  const warnings = el("div"),
    body = el("div");
  const refresh = button(refreshLabel, () => void load());
  let pending = false;
  let revision: string | undefined;
  const state = el("div");
  state.append(notice, stamp);
  bar.append(state, refresh);
  let entries: Section[] = [];
  function redraw(replace = true, keepDetail = false) {
    if (refresh.disabled) return;
    const readingY = window.scrollY;
    const choices = [...entries, ...tools()];
    if (!choices.length) { navigationSlot?.replaceChildren(); body.replaceChildren(); return; }
    const current = body.querySelector<HTMLElement>(".avm-section-body")?.firstElementChild;
    const activeKey = (navigationSlot || body).querySelector<HTMLElement>("[data-section-key][aria-current]")?.dataset.sectionKey;
    if (keepDetail && current instanceof HTMLElement && activeKey === selection.key) {
      const choice = choices.find(entry => entry.key === activeKey);
      if (choice) {
        const open = choice.open;
        choice.open = () => { choice.open = open; return current; };
      }
    }
    const menu = sectionMenu(label, choices, selection.key, (key, initial) => {
      selection.key = key;
      if (root.isConnected) selected?.(initial && replace);
    }, false, navigationSlot);
    menu.classList.add("avm-devices");
    body.replaceChildren(menu);
    if (onReady && window.scrollY !== readingY) window.scrollTo(0, readingY);
  }
  if (toolbar) root.append(toolbar(redraw));
  root.append(bar, warnings, body);
  async function load(background = false) {
    if (pending) return;
    pending = true;
    const focus = selected && !body.childElementCount ? history.state?.avm?.focus : undefined;
    const scroll = window.scrollY;
    const previous = onReady && body.childElementCount ? {key:selection.key, open:openedRecordSections(body)} : undefined;
    if (!background || !body.childElementCount) {
      refresh.disabled = true;
      notice.textContent = t(loading);
      stamp.textContent = "";
      body.inert = true;
      warnings.replaceChildren();
      entries = [];
      if (navigationSlot) navigationSlot.inert = true;
    }
    try {
      const result = await read();
      if (!root.isConnected) return;
      if (result.observedAt && Number.isFinite(Date.parse(result.observedAt)))
        stamp.textContent =
          " · " +
          t("Last observed") +
          " " +
          new Date(result.observedAt).toLocaleTimeString();
      if (background && result.revision !== undefined && result.revision === revision) return;
      revision = result.revision;
      entries = result.entries;
      notice.textContent = result.notice;
      warnings.replaceChildren();
      for (const message of result.warnings || [])
        warnings.append(el("p", message, "avm-warning"));
    } catch (error) {
      if (!root.isConnected) return;
      revision = undefined;
      entries = [];
      warnings.replaceChildren();
      stamp.textContent = "";
      notice.textContent = (error as Error).message;
    } finally {
      body.inert = false;
      refresh.disabled = false;
      pending = false;
      if (navigationSlot) navigationSlot.inert = false;
    }
    redraw();
    if (previous && previous.key === selection.key) showRecordSections(body, previous.open);
    onReady?.();
    if (typeof focus === "string" && document.activeElement === document.body && root.isConnected) {
      const selector = '[data-nav-focus="' + CSS.escape(focus) + '"]';
      const target = navigationSlot?.querySelector<HTMLElement>(selector) || root.querySelector<HTMLElement>(selector);
      target?.focus({preventScroll:true});
      if (target && window.scrollY === scroll && Number.isFinite(history.state?.avm?.y))
        window.scrollTo(0, history.state.avm.y);
    }
  }
  if (interval) readWhileOpen(root, () => load(true), interval);
  else void load();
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
