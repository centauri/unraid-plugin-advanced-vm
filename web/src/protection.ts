// SPDX-License-Identifier: GPL-2.0-only
import { api } from "./api";
import { button, el, field, input } from "./dom";
import { t } from "./i18n";
import type { VM, Change, Plan } from "./types";

export function protectionForm(
  vm: VM,
  kind:
    | "backup.live"
    | "snapshot.create"
    | "snapshot.prune"
    | "snapshot.restore",
  allowed: boolean,
  submitted?: () => Promise<void>,
  ownedName = "",
) {
  const live = kind === "backup.live",
    create = kind === "snapshot.create",
    restore = kind === "snapshot.restore";
  const panel = el("section", "", "avm-card");
  const heading = live
    ? "Live disk backup"
    : create
      ? "Create disk snapshot"
      : restore
        ? "Restore disk snapshot"
        : "Remove disk snapshot";
  panel.append(
    el("h4", t(heading)),
    el(
      "p",
      t(
        live
          ? "Copy all writable disks from one point in time. Guest memory, firmware and TPM state are excluded."
          : create
            ? "Create one crash-consistent checkpoint for all writable disks on direct pool paths."
            : restore
              ? "Restore all writable disks to this point. The VM must be fully shut down. Its current disks are retained as a new recovery point. Firmware and guest memory are outside this snapshot."
              : "Merge the oldest layer into its base and permanently remove that restore point. Younger points and current guest data are preserved.",
      ),
    ),
  );
  const consistency = el("select");
  for (const [v, k] of [
    ["filesystem", "Freeze guest filesystems"],
    ["crash", "Crash-consistent disk copy"],
  ]) {
    const opt = el("option", t(k));
    opt.value = v;
    consistency.append(opt);
  }
  const name = input(ownedName);
  name.maxLength = 48;
  const description = input();
  description.maxLength = 256;
  if (live) panel.append(field("Consistency", consistency));
  if (create)
    panel.append(
      field("Snapshot name", name),
      field("Description", description),
    );
  if (!live && !create) panel.append(el("code", ownedName));
  const status = el("p");
  status.setAttribute("role", "status");
  const confirmation = el("div");
  let generation = 0;
  const invalidate = () => {
    generation++;
    confirmation.replaceChildren();
    status.textContent = "";
  };
  for (const control of [consistency, name, description])
    control.addEventListener("input", invalidate);
  const requested = (): Change => ({
    vmId: vm.uuid,
    kind,
    mode: live
      ? "live-disks"
      : create
        ? "external"
        : restore
          ? "stopped-disks"
          : "commit",
    target: live ? "" : name.value,
    value: live ? consistency.value : create ? description.value : "",
  });
  const review = button(
    live
      ? "Review live backup"
      : create
        ? "Review snapshot creation"
        : restore
          ? "Review snapshot restore"
          : "Review snapshot removal",
    async () => {
      invalidate();
      const current = generation,
        change = requested();
      review.disabled = true;
      try {
        const plan: Plan = await api("", { action: "plan", change });
        if (current !== generation || !panel.isConnected) return;
        if (
          plan.change.vmId !== vm.uuid ||
          plan.change.kind !== kind ||
          plan.change.target !== change.target ||
          plan.change.value !== change.value ||
          plan.change.mode !== change.mode ||
          plan.change.extra ||
          plan.change.format ||
          !plan.id ||
          !Number.isFinite(Date.parse(plan.expires)) ||
          !/^\d+$/.test(plan.before?.disks || "")
        )
          throw new Error(t("Review does not match this operation."));
        status.textContent =
          t("Disks") +
          " · " +
          plan.before.disks +
          (live
            ? " · " +
              t("Destination") +
              " · " +
              plan.before.repository +
              " · " +
              t("Required free bytes") +
              " · " +
              plan.before.bytes
            : " · " + plan.before.name);
        if (restore) {
          if (
            plan.before.name !== ownedName ||
            !/^BeforeRestore-[0-9a-f]{12}$/.test(plan.before.safetyPoint) ||
            !/^\d+$/.test(plan.before.bytes)
          )
            throw Error(t("Review does not match this operation."));
          status.textContent +=
            " · " +
            t("Pre-restore recovery point") +
            " · " +
            plan.before.safetyPoint +
            " · " +
            t("Required free bytes") +
            " · " +
            plan.before.bytes;
        }
        if (create && Number(plan.before.keep) > 0) {
          status.textContent +=
            " · " + t("Managed snapshots to keep") + " · " + plan.before.keep;
          const retire = Math.max(
            0,
            Number(plan.before.snapshotCount) + 1 - Number(plan.before.keep),
          );
          if (retire > 0)
            status.textContent +=
              " · " + t("Oldest snapshots to remove") + " · " + retire;
        }
        const apply = button(
          live
            ? "Start live backup"
            : create
              ? "Create disk snapshot"
              : restore
                ? "Restore selected snapshot"
                : "Merge and remove snapshot",
          async () => {
            apply.disabled = true;
            try {
              if (
                !panel.isConnected ||
                !confirmation.contains(apply) ||
                current !== generation ||
                JSON.stringify(change) !== JSON.stringify(requested()) ||
                Date.now() >= Date.parse(plan.expires)
              )
                throw new Error(t("Review expired. Load a new review."));
              const job = await api("", {
                action: "submit",
                planId: plan.id,
                key: plan.id,
              });
              confirmation.replaceChildren();
              status.textContent = t("Task submitted") + " · " + job.id;
              if (submitted) await submitted();
            } catch (err) {
              status.textContent = (err as Error).message;
              apply.disabled = false;
            }
          },
        );
        confirmation.append(apply);
      } catch (err) {
        if (current === generation) status.textContent = (err as Error).message;
      } finally {
        review.disabled = false;
      }
    },
  );
  review.disabled =
    !allowed || (restore ? vm.state !== "shut off" : vm.state !== "running");
  if (review.disabled)
    status.textContent = t(
      !allowed
        ? "Enable experimental changes in Settings to run this operation."
        : restore
          ? "Shut down the VM before restoring a snapshot."
          : "This operation requires a running VM.",
    );
  panel.append(review, status, confirmation);
  return panel;
}
