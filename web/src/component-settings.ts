// SPDX-License-Identifier: GPL-2.0-only
import { button, el } from "./dom";
import { t } from "./i18n";

type Fact = [string, string | undefined];

export function componentFacts(rows: Fact[]) {
  const facts = el("dl", "", "avm-component-facts");
  for (const [label, value] of rows) {
    if (!value) continue;
    const pair = el("div");
    pair.append(el("dt",t(label)), el("dd",value));
    facts.append(pair);
  }
  return facts;
}

// Editor nodes stay mounted as folds open and close. In-flight jobs and drafts
// continue to belong to their original device and form.
export function componentSettings(items: HTMLElement[], primary?: HTMLElement, kind: "settings" | "actions" = "settings") {
  const root = el("div", "", "avm-hardware avm-component-settings");
  const groups = items.flatMap(item => item.classList.contains("avm-hardware-fields")
    ? Array.from(item.children) as HTMLElement[] : [item]).filter(item => item.hasChildNodes());
  const preferred = primary && groups.includes(primary) ? primary : groups[0];
  const folds: HTMLDetailsElement[] = [];
  const bar = el("div", "", "avm-component-tools");
  const expand = kind === "actions" ? "Expand all actions" : "Expand all settings";
  const collapse = kind === "actions" ? "Collapse all actions" : "Collapse all settings";
  const toggle = button(expand, () => {
    const open = !folds.every(f => f.open);
    for (const fold of folds) fold.open = open;
    update();
  });
  function update() {
    toggle.textContent = t(folds.every(f => f.open) ? collapse : expand);
  }
  bar.append(toggle);
  for (const group of groups) {
    const title = group.querySelector<HTMLElement>("h3,h4,h2");
    if (!title || group instanceof HTMLDetailsElement || groups.length === 1) {
      root.append(group);
      continue;
    }
    const fold = el("details", "", "avm-setting-fold");
    const summary = el("summary", title.textContent || t("Settings"));
    fold.open = group === preferred;
    title.classList.add("avm-setting-title");
    fold.append(summary, group);
    fold.addEventListener("toggle", update);
    folds.push(fold);
    root.append(fold);
  }
  if (folds.length > 1) {root.prepend(bar); update();}
  return root;
}
