// SPDX-License-Identifier: GPL-2.0-only
import { button, el } from "./dom";
import { t } from "./i18n";
import type { Settings, VM } from "./types";

export type RecoveryMember = { label: string; vm?: VM };

export function scheduleRecovery(
  members: RecoveryMember[],
  capture: string | undefined,
  settings: Settings,
  selectFull?: () => void,
) {
  const panel = el("section", "", "avm-recovery-plan");
  panel.setAttribute("aria-label", t("Planned recovery options"));
  panel.append(el("h4", t("Planned recovery options")));
  if (!members.length) {
    panel.append(el("p", t("Select a VM to see its recovery options.")));
    return panel;
  }
  const full = !capture;
  const incremental = !!capture?.startsWith("incremental-");
  const rows = el("div", "", "avm-recovery-rows");
  let wouldBenefit = false;
  let allPermitFull = true;
  for (const { label, vm } of members) {
    const item = el("div");
    item.append(el("strong", label));
    rows.append(item);
    const profile = vm?.backupProfile;
    if (!vm || vm.error || !profile) {
      item.append(el("p", t("Recovery options are unknown until VM inventory is available.")));
      allPermitFull = false;
      continue;
    }
    const declared = !!settings.bitLockerVMs?.[vm.uuid];
    const firmware = !!(vm.saved.tpm || vm.saved.nvram || vm.saved.firmware === "efi");
    const consent = (settings.backupShutdownSeconds?.[vm.uuid] ?? 0) > 0;
    const supported = full ? profile.full : incremental ? profile.incremental : profile.live;
    wouldBenefit ||= declared || firmware;
    allPermitFull &&= profile.full && consent;
    const list = el("dl");
    const entry = (title: string, value: string) => list.append(el("dt", t(title)), el("dd", t(value)));
    const blocked = "Unavailable for this capture";
    entry("Files", !supported ? blocked : declared
      ? "Export a VHDX and unlock it read-only in Windows."
      : "Browse clean ext4 or NTFS. For BitLocker, unlock an exported VHDX in Windows.");
    entry("Virtual disk", !supported ? blocked : incremental
      ? "Reconstruct the selected point with its full chain."
      : "Restore the complete disk image.");
    entry("Whole VM", !supported ? blocked : full
      ? "Includes VM configuration and supported firmware and TPM state. Original UUID recovery requires registration checks."
      : firmware ? "Requires a stopped full backup for UEFI or TPM state."
      : !profile.liveVM ? "The saved devices prevent isolated disk-only restore."
      : declared ? "Isolated restore only. Windows may require the BitLocker recovery key."
      : "Isolated restore only, with a new UUID.");
    item.append(list);
    if (!supported)
      item.append(el("small", t(incremental && profile.live
        ? "Incremental capture requires standalone QCOW2 disks."
        : "The saved VM configuration contains unsupported backup dependencies.")));
    else if (full && !consent)
      item.append(el("small", t("This VM must already be shut down when the schedule runs.")));
    else if (!full && (declared || firmware) && !consent)
      item.append(el("small", t("A scheduled full backup can shut down this VM only with permission in Backup downtime.")));
  }
  panel.append(rows);
  if (!full && wouldBenefit && allPermitFull && selectFull)
    panel.append(button(members.length > 1 ? "Use stopped full backup for all selected VMs" : "Use stopped full backup", selectFull));
  else if (!full && wouldBenefit && !allPermitFull && members.length > 1)
    panel.append(el("p", t("For a shared full backup, group VMs that permit shutdown and support the capture.")));
  panel.append(el("small", t("Expected after a successful capture. Storage and guest readiness are checked at run time. Boot is confirmed by a restore test.")));
  return panel;
}
