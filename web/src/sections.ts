// SPDX-License-Identifier: GPL-2.0-only
import { el, button } from "./dom";
import { t } from "./i18n";

export type Section = {
  title: string;
  child?: boolean;
  key?: string;
  detail?: string;
  describeDetail?: boolean;
  icon: string;
  open: () => HTMLElement;
};
let sequence = 0;

export function sectionMenu(
  label: string,
  sections: Section[],
  selected: string,
  remember: (title: string) => void,
) {
  const root = el("div", "", "avm-section-layout");
  const nav = el("nav", "", "avm-section-menu");
  nav.setAttribute("aria-label", t(label));
  const panel = el("div", "", "avm-section-body");
  panel.id = "avm-section-" + ++sequence;
  const entries = sections.map((section, index) => {
    const b = button("", () => display(index), "avm-section-choice");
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
    b.dataset.sectionKey = section.key ?? section.title;
    b.setAttribute("aria-controls", panel.id);
    nav.append(b);
    return b;
  });
  function display(index: number) {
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
    remember(sections[index].key ?? sections[index].title);
  }
  display(
    Math.max(
      0,
      sections.findIndex((s) => (s.key ?? s.title) === selected),
    ),
  );
  root.append(nav, panel);
  return root;
}
