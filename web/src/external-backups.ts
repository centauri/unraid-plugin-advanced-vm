// SPDX-License-Identifier: GPL-2.0-only
import {retentionPreview} from "./cloud-retention";
import { watchTransfers } from './transfer-progress';
import { api } from "./api";
import { button, el, field } from "./dom";
import { readWhileOpen } from "./live-read";
import { reviewed } from "./provisioning";
import { t } from "./i18n";
import type { BackupSet } from "./backups";
import type { Settings } from "./types";
export function externalBackups(
  settings: Settings,
  vmId: string | undefined,
  done: () => Promise<void>,
  pinned?: {targetId:string; setId:string; chain:boolean},
) {
  const root = el("article", "", "avm-card"),
    target = el("select"),
    sets = el("select"),
    format = el("select"),
    retention = el("section"),
    details = el("section"),
    message = el("p");
  message.setAttribute("role", "status");
  root.append(
    el("h3", t("External backup copies")),
    el(
      "p",
      t(
        "Retrieve a completed external copy to the local backup pool. The existing restore workflow can then recover the VM.",
      ),
    ),
  );
  for (const t of settings.backupTargets || []) {
    const o = el("option", t.name);
    o.value = t.id;
    target.append(o);
  }
  for(const [value,label] of [["external-backups","Standalone backups"],["external-chains","Incremental recovery points"]]){
    const option=el("option",t(label));option.value=value;format.append(option);
  }
  if (pinned) {
    target.value = pinned.targetId;
    if (target.value !== pinned.targetId) {
      message.textContent = t("This external backup destination is no longer configured.");
      root.append(message);
      return root;
    }
    format.value = pinned.chain ? "external-chains" : "external-backups";
    format.disabled = target.disabled = sets.disabled = true;
  }
  let rows: BackupSet[] = [],
    next = "",
    generation = 0;
  const selected = () => {
    details.replaceChildren();
    const set = rows.find((s) => s.id === sets.value);
    if (!set) return;
    details.append(
      el("h4", set.vmName || set.id),
      el(
        "p",
        [
          set.id,
          set.created && new Date(set.created).toLocaleString(),
          t(set.status),
        ]
          .filter(Boolean)
          .join(" · "),
      ),
    );
    const destination = settings.backupTargets?.find(
      (entry) => entry.id === target.value,
    );
    const reason =
      set.status !== "completed" || !set.vmId
        ? "Only completed external backups can be retrieved."
        : !settings.enabled || !settings.allowChanges
          ? "Enable experimental changes in Settings to run this operation."
          : !settings.backupDirectory || !settings.stateDirectory
            ? "Select backup and operation state directories in Storage settings."
            : "";
    if (reason) details.append(el("p", t(reason), "avm-guidance avm-blocked"));
    if(format.value==="external-chains"){
      reviewed(details,"Review chain retrieval","Recover standalone disk backup",()=>({kind:"backup.retrieve-chain",mode:"external",target:set.id,vmId:set.vmId!,value:target.value}),
        p=>[p.before.externalName,p.before.points+" "+t("Required recovery points"),t("Required space including reserve")+" "+(Number(p.before.bytes)/2**30).toFixed(2)+" GiB"].join(" · "),!reason,done);
      return;
    }
    reviewed(
      details,
      "Review retrieval",
      "Retrieve backup",
      () => ({
        kind: "backup.retrieve",
        mode: "external",
        vmId: set.vmId!,
        target: set.id,
        value: target.value,
      }),
      () =>
        t(
          "Reconstruct and independently verify the complete set on the local backup pool. The VM is not changed.",
        ),
      !reason,
      done,
    );
    if (destination?.kind === "s3") {
      if (set.vmId) details.append(watchTransfers(set.vmId,set.id,destination.id));
      const test = el("section"),
        profile = el("select");
      for (const [value, label] of [
        ["", "Guest operating system"],
        ["windows-secure", "Windows with Secure Boot, TPM and BitLocker"],
      ]) {
        const option = el("option", t(label));
        option.value = value;
        profile.append(option);
      }
      test.append(
        field("Restore test checks", profile),
        el(
          "p",
          t(
            "Boot verification requires the QEMU guest agent inside the restored operating system.",
          ),
        ),
      );
      const blocked =
        !set.vmId || set.status !== "completed"
          ? "Select a completed external backup for this VM."
          : !settings.enabled || !settings.allowChanges
            ? "Enable experimental changes in Settings to run this operation."
            : !settings.restoreDirectory || !settings.stateDirectory
              ? "Select restore and operation state directories in Storage settings."
              : "";
      const upcloud =
        /^https:\/\/[^/]+\.upcloudobjects\.com(?::443)?\/?$/i.test(
          destination.endpoint || "",
        );
      reviewed(
        test,
        upcloud ? "Test restore from UpCloud" : "Test restore from S3",
        "Start isolated restore test",
        () => ({
          kind: "restore.external-test",
          mode: "external",
          vmId: set.vmId!,
          target: set.id,
          value: target.value,
          extra: profile.value,
        }),
        (p) =>
          [
            t(
              "A fresh cloud copy boots without network adapters and is removed after testing.",
            ),
            p.before.destination,
            t("Required space including reserve") +
              " " +
              (Number(p.before.requiredBytes) / 2 ** 30).toFixed(2) +
              " GiB",
            t("Available pool space") +
              " " +
              (Number(p.before.availableBytes) / 2 ** 30).toFixed(2) +
              " GiB",
            t("Guest memory") + " " + p.before.memoryMiB + " MiB",
          ].join(" · "),
        () => (blocked ? [t(blocked)] : []),
        done,
      );
      details.append(test);
    }
  };
  const load = async (more = false) => {
    const current = ++generation;
    if (!more && !pinned) {
      const dest=settings.backupTargets?.find(d=>d.id===target.value);
      retention.replaceChildren(...(dest?.kind==="s3" && format.value==="external-backups" ? [retentionPreview(dest,vmId).node] : []));
    }
    message.textContent = t("Reading external backup copies…");
    details.replaceChildren();
    moreButton.disabled = true;
  moreButton.hidden = !!pinned;
    if (!more) {
      rows = [];
      next = "";
      sets.replaceChildren();
    }
    try {
      const query: Record<string, string> = { targetId: target.value };
      if (vmId) query.vmId = vmId;
      if (pinned) query.setId = pinned.setId;
      if (more && next) query.after = next;
      const result: { sets: BackupSet[]; next?: string } = await api(
        format.value,
        undefined,
        query,
      );
      if (current !== generation || !root.isConnected) return;
      if (pinned && (result.sets.length !== 1 || result.sets[0].id !== pinned.setId ||
          result.sets[0].vmId?.toLowerCase() !== vmId?.toLowerCase())) {
        message.textContent = t("The recorded external copy is unavailable for this VM.");
        return;
      }
      rows.push(...result.sets);
      next = result.next || "";
      const value = sets.value;
      sets.replaceChildren();
      for (const s of rows) {
        const option = el(
          "option",
          [
            s.vmName || s.id,
            s.created && new Date(s.created).toLocaleString(),
            t(s.status),
          ]
            .filter(Boolean)
            .join(" · "),
        );
        option.value = s.id;
        sets.append(option);
      }
      if (rows.some((s) => s.id === value)) sets.value = value;
      message.textContent = rows.length
        ? t(
            "External backup metadata loaded. Integrity is checked during retrieval.",
          )
        : t("No matching external backups on this page.");
      moreButton.disabled = !next;
      selected();
    } catch (e) {
      if (current === generation) message.textContent = t((e as Error).message);
    }
  };
  const moreButton = button("Load more external backups", () => load(true));
  moreButton.disabled = true;
  format.onchange = target.onchange = () => void load();
  sets.onchange = selected;
  if (!target.options.length) {
    root.append(
      el(
        "p",
        t(
          "Configure NAS or S3 destinations in Settings → External backup destinations.",
        ),
      ),
    );
    return root;
  }
  root.append(
    field("Backup format", format),
    field("Backup destination", target),
    field("External backup set", sets),
    message,
    moreButton,
    retention,
    details,
  );
  readWhileOpen(root, () => load());
  return root;
}
