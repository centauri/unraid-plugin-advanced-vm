// SPDX-License-Identifier: GPL-2.0-only
import { el, field, input } from "./dom";
import { t } from "./i18n";
import type { BackupTarget } from "./backup-targets";

type Window = {start:string; end:string; timezone:string; kibPerSecond:number};
export type BandwidthPolicy = {kibPerSecond:number; window?:Window};
export function bandwidthFields(target: BackupTarget, edited: () => void) {
  const root = el("fieldset"), windowFields = el("div");
  root.append(el("legend", t("Transfer bandwidth")));
  const rateInput = (value:number) => {
    const n = input(String(value), "number");
    n.min = "0"; n.max = "1048576"; n.step = "1";
    return n;
  };
  const policy = target.bandwidth;
  const base = rateInput(policy?.kibPerSecond ?? 0), timed = input("", "checkbox");
  timed.checked = !!policy?.window;
  const start = input(policy?.window?.start ?? "08:00", "time");
  const end = input(policy?.window?.end ?? "18:00", "time");
  const zone = input(policy?.window?.timezone ?? Intl.DateTimeFormat().resolvedOptions().timeZone ?? "UTC");
  const rate = rateInput(policy?.window?.kibPerSecond ?? 1024);
  const update = () => {
    const value = base.valueAsNumber;
    if (!timed.checked && value === 0) delete target.bandwidth;
    else target.bandwidth = {kibPerSecond:Number.isFinite(value) ? value : -1,
      ...(timed.checked && {window:{start:start.value, end:end.value, timezone:zone.value,
        kibPerSecond:Number.isFinite(rate.valueAsNumber) ? rate.valueAsNumber : -1}})};
    windowFields.hidden = !timed.checked;
    edited();
  };
  for (const n of [base, start, end, zone, rate]) n.oninput = update;
  timed.onchange = update;
  root.append(field("Bandwidth limit (KiB/s)", base),
    el("p", t("Use 0 for unlimited or 64 to 1048576 KiB/s. Uploads, downloads and verification share this destination limit.")),
    field("Use a daily bandwidth window", timed));
  windowFields.hidden = !timed.checked;
  windowFields.append(field("Window start",start),field("Window end",end),
    field("Window timezone",zone),field("Window limit (KiB/s)",rate));
  root.append(windowFields);
  return root;
}
