// SPDX-License-Identifier: GPL-2.0-only
import { t } from "./i18n";
import { fieldGuidance } from "./guidance";
export function el<K extends keyof HTMLElementTagNameMap>(
  tag: K,
  text = "",
  cls = "",
): HTMLElementTagNameMap[K] {
  const n = document.createElement(tag);
  if (text) n.textContent = text;
  if (cls) n.className = cls;
  return n;
}
export function label(s: string) {
  return el("span", t(s));
}
export function button(
  s: string,
  action: () => void,
  cls = "",
  translate = true,
) {
  const b = el("button", translate ? t(s) : s, cls);
  b.type = "button";
  b.addEventListener("click", action);
  return b;
}
export function field(name: string, input: HTMLElement) {
  const l = el("label", "", "avm-field");
  if (input instanceof HTMLInputElement && input.type === "checkbox")
    l.classList.add("avm-toggle");
  input.setAttribute("aria-label", t(name));
  l.append(label(name), input);
  fieldGuidance(l, input, name);
  return l;
}
export function input(value = "", type = "text") {
  const n = el("input");
  n.type = type;
  n.value = value;
  return n;
}
export function select(options: string[], value?: string, translate = true) {
  const s = el("select");
  for (const v of options) {
    const o = el("option", translate ? t(v) : v);
    o.value = v;
    s.append(o);
  }
  if (value) s.value = value;
  return s;
}
