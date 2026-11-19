// SPDX-License-Identifier: GPL-2.0-only
import { api } from "./api";
import { el, field, input } from "./dom";
import { t } from "./i18n";
import type { BackupSet, BackupInventory } from "./backups";
import { recoveryMenu, type RecoverySelection } from "./recovery-menu";
import { reviewed } from "./provisioning";
import {
  libraryContext,
  recordPanel,
  dateText,
  formatBytes,
  emptyEntry,
  nameProblem,
  preserveMissing,
  type LibraryContext,
} from "./library";
import type { Section } from "./sections";

function templateRecord(
  set: BackupSet,
  create: boolean,
  ctx: LibraryContext,
  done: () => Promise<void>,
) {
  const { s } = ctx,
    source = create ? s.backupDirectory : s.templateDirectory,
    destination = create ? s.templateDirectory : s.instanceDirectory;
  const box = el("section", "", "avm-card"),
    name = input(),
    general = input("", "checkbox"),
    seed = input("", "checkbox"),
    hostname = input(),
    user = input(),
    publicKey = input(),
    address = input(),
    gateway = input();
  const reasons = ctx.conditions(
    "stateDirectory",
    create ? "backupDirectory" : "templateDirectory",
    create ? "templateDirectory" : "instanceDirectory",
  );
  if (
    set.status !== "completed" ||
    !set.vmId ||
    set.mode !== (create ? "stopped-full" : "template")
  )
    reasons.push(
      t(
        create
          ? "Create a template from a completed stopped-VM backup."
          : "Deploy from a completed template set.",
      ),
    );
  const extra = (set.recoveryRoles || []).filter((r) => r !== "config");
  if (extra.length)
    reasons.push(
      t(
        "Templates require a generalized BIOS guest. This set contains additional recovery state.",
      ) +
        " " +
        extra.join(", "),
    );
  if (set.message) reasons.push(t(set.message));
  box.append(
    el("h3", t(create ? "Create a template" : "Deploy a VM from a template")),
  );
  name.maxLength = 80;
  if (!reasons.length) {
    box.append(field(create ? "Template name" : "New VM name", name));
    if (create)
      box.append(field("I prepared the guest image for reuse", general));
    else {
      const details = el("fieldset");
      details.hidden = true;
      details.append(
        el("legend", t("Cloud-init setup")),
        field("Guest hostname", hostname),
        field("Linux user", user),
        field("Ed25519 public SSH key", publicKey),
        field("IPv4 address and prefix (optional)", address),
        field("IPv4 gateway (static networking)", gateway),
      );
      seed.onchange = () => {
        details.hidden = !seed.checked;
      };
      box.append(
        el(
          "p",
          t(
            "Each VM gets independent disks, a fresh UUID and new MAC addresses. Network links start disconnected.",
          ),
        ),
        field("Add a NoCloud seed for first boot", seed),
        details,
      );
    }
  }
  reviewed(
    box,
    create ? "Review template creation" : "Review template deployment",
    create ? "Create template" : "Define new VM",
    () => ({
      kind: create ? "template.create" : "template.deploy",
      mode: create ? "generalized" : "offline-full",
      vmId: set.vmId!,
      target: set.id,
      value: name.value,
      extra: seed.checked
        ? JSON.stringify({
            hostname: hostname.value,
            user: user.value,
            publicKey: publicKey.value,
            address: address.value,
            gateway: gateway.value,
          })
        : "",
    }),
    (p) => {
      if (
        p.before?.repository !== source ||
        p.before?.destination !== destination ||
        !p.before.directory ||
        p.before.newName !== name.value ||
        !p.before.newVM
      )
        throw Error(t("Review does not match this operation."));
      return [
        p.before.newName,
        p.before.newVM,
        p.before.directory,
        t("Required free bytes") + " · " + p.before.bytes,
      ].join(" · ");
    },
    () => {
      if (reasons.length) return reasons;
      const why = [nameProblem(name.value)];
      if (create && !general.checked)
        why.push(t("Confirm that the source guest was generalized."));
      if (seed.checked) {
        if (
          !/^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(hostname.value) ||
          user.value === "root" ||
          !/^[a-z_][a-z0-9_-]{0,30}$/.test(user.value) ||
          !/^ssh-ed25519\s+\S+/.test(publicKey.value)
        )
          why.push(
            t(
              "Enter a hostname, a non-root Linux user and an Ed25519 public key.",
            ),
          );
        if (!!address.value !== !!gateway.value)
          why.push(
            t("Static networking needs both an IPv4 prefix and a gateway."),
          );
      }
      return why.filter(Boolean);
    },
    done,
  );
  return recordPanel(
    set.vmName || set.id,
    create ? "Source backup" : "Template",
    [
      ["Set ID", set.id],
      [
        "Status",
        set.status === "completed"
          ? t("Completed")
          : set.status === "incomplete"
            ? t("Incomplete")
            : t(set.status),
      ],
      ["Created", dateText(set.created)],
      ["VM UUID", set.vmId],
      ["Capture mode", set.mode],
      ["Disk targets", set.diskTargets?.join(", ")],
      ["Recovery state", set.recoveryRoles?.join(", ")],
      ["Declared size", formatBytes(set.storedBytes)],
      ["Source", source ? source + "/set-" + set.id : undefined],
      ["Destination", destination || t("Not configured")],
    ],
    [box],
  );
}
export function templatesView(
  selection: RecoverySelection,
  done: () => Promise<void>,
) {
  return recoveryMenu(
    "Template library",
    "Refresh template library",
    "Reading template library…",
    selection,
    async () => {
      const [ctx, results] = await Promise.all([
        libraryContext(),
        Promise.allSettled([api("templates"), api("backups")]),
      ]);
      const entries: Section[] = [],
        empty: Section[] = [],
        warnings: string[] = [];
      for (const [i, result] of results.entries()) {
        const create = i === 1,
          title = create ? "Source backups" : "Template library",
          dir = create ? ctx.s.backupDirectory : ctx.s.templateDirectory;
        const inv: BackupInventory | undefined =
          result.status === "fulfilled" ? result.value : undefined;
        const error =
          result.status === "rejected"
            ? String(result.reason.message)
            : inv?.directory !== (dir || "")
              ? t("Settings changed. Refresh this inventory.")
              : "";
        if (error) warnings.push(t(title) + " · " + error);
        if (error || !inv?.sets.length) {
          empty.push(
            emptyEntry(
              title,
              create ? "sources" : "library",
              error ||
                (!dir
                  ? create
                    ? "Select a backup directory in Storage settings."
                    : "Select a template directory in Templates & Provisioning settings."
                  : create
                    ? "No completed stopped backups available."
                    : "No published templates available."),
            ),
          );
          continue;
        }
        for (const set of inv.sets)
          entries.push({
            key: (create ? "backup:" : "template:") + set.id,
            title: set.vmName || set.id,
            icon: create ? "archive" : "clone",
            detail: [
              t(create ? "Source backup" : "Template"),
              dateText(set.created),
              set.id.slice(0, 8),
            ]
              .filter(Boolean)
              .join(" · "),
            open: () => templateRecord(set, create, ctx, done),
          });
      }
      return {
        entries: preserveMissing([...entries, ...empty], selection.key),
        notice: t("Templates"),
        warnings,
      };
    },
    () => [],
  );
}
