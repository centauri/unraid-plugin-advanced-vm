// SPDX-License-Identifier: GPL-2.0-only
import { el, field, input } from "./dom";
import { t } from "./i18n";

const units = { TiB: 2 ** 40, GiB: 2 ** 30, MiB: 2 ** 20, KiB: 1024, B: 1 };
type Unit = keyof typeof units;
export function capacityText(bytes: number) {
  for (const [unit, scale] of Object.entries(units))
    if (bytes >= scale && bytes % scale === 0)
      return (bytes / scale).toLocaleString() + " " + unit;
  return bytes.toLocaleString() + " B";
}

// The original operation input remains the source of truth for previews and
// validation. Convert custom decimal units exactly before emitting any value.
export function capacityField(name: string, raw: HTMLInputElement, base: Unit) {
  const root = el("div", "", "avm-capacity");
  const choice = el("select"),
    amount = input("", "number"),
    unit = el("select");
  const custom = el("div", "", "avm-capacity-custom"),
    feedback = el("small");
  feedback.setAttribute("aria-live", "polite");
  amount.min = "0";
  amount.step = "any";
  for (const u of Object.keys(units)) {
    const opt = el("option", u);
    opt.value = u;
    unit.append(opt);
  }
  const initial = Number(raw.value) * units[base];
  function chooseUnit(bytes: number) {
    return (
      (Object.keys(units) as Unit[]).find(
        (u) => bytes >= units[u] && bytes % units[u] === 0,
      ) || "GiB"
    );
  }
  unit.value = initial > 0 ? chooseUnit(initial) : "GiB";
  amount.value = raw.value ? String(initial / units[unit.value as Unit]) : "";
  raw.hidden = true;
  raw.tabIndex = -1;
  function limits() {
    const range = [
      raw.min ? capacityText(Number(raw.min) * units[base]) : "",
      raw.max ? capacityText(Number(raw.max) * units[base]) : "",
    ].filter(Boolean);
    feedback.textContent = raw.disabled
      ? ""
      : range.length === 2
        ? range.join(" – ")
        : raw.max
          ? t("Maximum allowed") + " · " + range[0]
          : "";
    if (!custom.hidden && amount.value && (!raw.value || !raw.validity.valid))
      feedback.textContent = [t("Enter a valid size."), feedback.textContent]
        .filter(Boolean)
        .join(" ");
  }
  function rebuild() {
    const selected = choice.value;
    choice.replaceChildren();
    const presets = [
      0, 1, 4, 16, 64, 128, 256, 512, 1024, 2048, 4096, 6144, 8192, 12288,
      16384, 24576, 32768, 65536, 131072, 262144, 524288, 1048576, 2097152,
      4194304, 8388608, 16777216, 33554432, 67108864,
    ];
    for (const mib of presets) {
      const v = (mib * 2 ** 20) / units[base];
      if (
        (!mib && raw.min !== "0") ||
        (raw.min && v < Number(raw.min)) ||
        (raw.max && v > Number(raw.max)) ||
        (raw.step &&
          raw.step !== "any" &&
          (v - Number(raw.min || 0)) % Number(raw.step) !== 0)
      )
        continue;
      const opt = el(
        "option",
        mib ? capacityText(mib * 2 ** 20) : t("Keep existing reservation"),
      );
      opt.value = String(v);
      choice.append(opt);
    }
    const other = el("option", t("Custom size"));
    other.value = "custom";
    choice.append(other);
    choice.value =
      selected === "custom" ||
      !raw.value ||
      !Array.from(choice.options).some((o) => o.value === raw.value)
        ? "custom"
        : raw.value;
    custom.hidden = choice.value !== "custom";
    choice.disabled = amount.disabled = unit.disabled = raw.disabled;
    limits();
  }
  function manual() {
    const parts = /^(\d+)(?:\.(\d+))?$/.exec(amount.value);
    raw.value = "";
    if (parts) {
      const digits = parts[2] || "",
        den = 10n ** BigInt(digits.length) * BigInt(units[base]);
      const num = BigInt(parts[1] + digits) * BigInt(units[unit.value as Unit]);
      if (num % den === 0n && num / den <= BigInt(Number.MAX_SAFE_INTEGER))
        raw.value = String(num / den);
    }
    raw.dispatchEvent(new Event("input", { bubbles: true }));
  }
  choice.onchange = () => {
    custom.hidden = choice.value !== "custom";
    if (custom.hidden) {
      raw.value = choice.value;
      const bytes = Number(raw.value) * units[base];
      unit.value = chooseUnit(bytes);
      amount.value = String(bytes / units[unit.value as Unit]);
    } else manual();
    limits();
    raw.dispatchEvent(new Event("input", { bubbles: true }));
  };
  raw.addEventListener("input", limits);
  amount.oninput = manual;
  unit.onchange = manual;
  custom.append(
    field(name + " · " + t("Custom size"), amount),
    field(name + " · " + t("Unit"), unit),
  );
  root.append(field(name, choice), custom, raw, feedback);
  rebuild();
  new MutationObserver(rebuild).observe(raw, {
    attributes: true,
    attributeFilter: ["disabled", "min", "max", "step"],
  });
  return root;
}
