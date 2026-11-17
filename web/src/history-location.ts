import { browseField } from "./path-picker";
// SPDX-License-Identifier: GPL-2.0-only
import { el, field, input } from "./dom";
import { t } from "./i18n";

export function historyLocation(saved: string, change: (path: string) => void) {
  const root = el("div");
  const list = el("select");
  const custom = input(saved);
  const customField = browseField("Custom telemetry directory", custom);
  root.append(field("Telemetry storage", list), customField);

  let selected = saved;
  let edited = false;
  const option = (name: string, value: string) => {
    const item = el("option", name);
    item.value = value;
    return item;
  };

  function setPools(pools: string[]) {
    const oldChoice = list.value;
    list.replaceChildren(option(t("Use state directory"), ""));
    for (const pool of pools)
      list.append(option(pool, pool + "/unraid-advanced-vm-history"));
    list.append(option(t("Custom directory"), "custom"));
    const known = Array.from(list.options).some(o => o.value === selected);
    list.value = edited && oldChoice === "custom" ? "custom" : known ? selected : "custom";
    customField.hidden = list.value !== "custom";
  }

  list.onchange = () => {
    edited = true;
    customField.hidden = list.value !== "custom";
    selected = list.value === "custom" ? custom.value.trim() : list.value;
    change(selected);
  };
  custom.oninput = () => {
    selected = custom.value.trim();
    change(selected);
  };
  setPools([]);
  return {root, setPools, missing: () => list.value === "custom" && !selected};
}
