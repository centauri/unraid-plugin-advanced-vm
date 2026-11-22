// SPDX-License-Identifier: GPL-2.0-only
import { el, button } from "./dom";
import { t } from "./i18n";

export type Section = {
  title: string;
  child?: boolean;
  key?: string;
  detail?: string;
  describeDetail?: boolean;
  resolveKey?: () => string;
  icon: string;
  open: () => HTMLElement;
};
let sequence = 0;

// Section names in URLs use the English source labels independently of the UI locale.
export const sectionSlug = (label: string) => label.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "");

export function sectionMenu(
  label: string,
  sections: Section[],
  selected: string,
  remember: (title: string, initial: boolean) => void,
  matchSlug = false,
  navigationSlot?: HTMLElement,
) {
  const root = el("div", "", "avm-section-layout");
  const nav = el("nav", "", "avm-section-menu");
  nav.setAttribute("aria-label", t(label));
  const panel = el("div", "", "avm-section-body");
  panel.id = "avm-section-" + ++sequence;
  const picker = el("select", "", "avm-device-picker");
  picker.setAttribute("aria-label", t(label));
  picker.setAttribute("aria-controls", panel.id);
  picker.dataset.navFocus = label + "/picker";
  picker.onchange = () => display(picker.selectedIndex);
  nav.append(picker);
  const entries = sections.map((section, index) => {
    const b = button("", () => {
      if (!b.hasAttribute("aria-current")) display(index);
    }, "avm-section-choice");
    if(section.child)b.classList.add("avm-controller-child");
    const icon = el("i", "", "fa fa-" + section.icon);
    icon.setAttribute("aria-hidden", "true");
    const text = el("span");
    const title = el("strong", section.key ? section.title : t(section.title));
    text.append(title);
    if (section.detail) {
      const detail = el("small", section.detail);
      text.append(detail);
      if (section.describeDetail) {
        title.id = panel.id + "-title-" + index;
        detail.id = panel.id + "-detail-" + index;
        b.setAttribute("aria-labelledby", title.id);
        b.setAttribute("aria-describedby", detail.id);
      }
    }
    b.append(icon, text);
    const option = el("option", [title.textContent, section.detail].filter(Boolean).join(" · "));
    option.value = section.key ?? section.title;
    picker.append(option);
    b.dataset.sectionKey = section.key ?? section.title;
    b.dataset.navFocus = label + "/" + b.dataset.sectionKey;
    b.setAttribute("aria-controls", panel.id);
    nav.append(b);
    return b;
  });
  function display(index: number, initial = false) {
    const alias = sections[index].resolveKey?.();
    if (alias) {
      const target = sections.findIndex(section => section.key === alias);
      if (target >= 0) index = target;
    }
    picker.selectedIndex = index;
    entries.forEach((entry, n) => {
      if (index === n) entry.setAttribute("aria-current", "true");
      else entry.removeAttribute("aria-current");
    });
    try {
      panel.replaceChildren(sections[index].open());
    } catch (error) {
      console.error("Advanced VM panel render failed", error);
      const message = el(
        "p",
        t(
          "This panel could not be displayed. Try again or select another item.",
        ),
        "avm-guidance avm-blocked",
      );
      message.setAttribute("role", "alert");
      panel.replaceChildren(
        message,
        button("Retry", () => display(index)),
      );
    }
    remember(sections[index].key ?? sections[index].title, initial);
  }
  display(
    Math.max(
      0,
      sections.findIndex(s => (s.key ?? s.title) === selected || (matchSlug && sectionSlug(s.title) === selected)),
    ),
    true,
  );
  if (navigationSlot) {
    // When a newer job arrives above a scrolled list, keep the first visible
    // record at the same height, even if its row is only partly visible.
    const top = navigationSlot.getBoundingClientRect().top;
    const anchor = navigationSlot.scrollTop > 0
      ? Array.from(navigationSlot.querySelectorAll<HTMLElement>("[data-section-key]")).find(row => row.getBoundingClientRect().bottom > top)
      : undefined;
    const offset = anchor?.getBoundingClientRect().top;
    navigationSlot.replaceChildren(nav);
    if (anchor && offset !== undefined) {
      const row = entries.find(item => item.dataset.sectionKey === anchor.dataset.sectionKey);
      if (row) navigationSlot.scrollTop += row.getBoundingClientRect().top - offset;
    }
  } else root.append(nav);
  root.append(panel);
  return root;
}
