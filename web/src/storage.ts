import { browseField } from "./path-picker";
// SPDX-License-Identifier: GPL-2.0-only
import { api } from "./api";
import { t } from "./i18n";
import { el, button, field, input, select } from "./dom";
import { operationNames } from "./operations";
import type { VM, Disk, Change, Plan } from "./types";

export function diskEditor(
  vm: VM,
  device: string | undefined,
  enabled: boolean,
  run: (f: () => Promise<void>) => Promise<void>,
  submitted: (job: {id:string}) => Promise<void>,
) {
  const card = el("section", "", "avm-card");
  const attach = device === undefined;
  const k = attach ? "disk.attach" : "disk.detach";
  const title = t(operationNames[k]);
  card.setAttribute("aria-label", title);
  card.append(el("h3", title));
  const controls = el("div");
  card.append(controls);
  let generation = 0;
  const cap = vm.capabilities[k];
  const selected =
    vm.active?.disks.find((item) => item.target === device) ||
    vm.saved.disks.find((item) => item.target === device);
  if (!cap?.available || !cap.modes?.length) {
    controls.append(
      el(
        "p",
        t(
          (!attach && selected?.detachReason) ||
            cap?.reason ||
            "This action is unavailable here.",
        ),
      ),
    );
    return card;
  }
  const mode = select([]),
    target = select([]),
    path = input(),
    format = select(["raw", "qcow2"]),
    slot = select([]),
    preview = el("div", "", "avm-preview"),
    hint = el("p", "", "avm-guidance"),
    status = el("div", "", "avm-guidance");
  status.setAttribute("aria-live", "polite");
  const modeLabels: Record<string, string> = {
    live: "Apply live",
    both: "Apply live and save",
    config: "Save for next full stop/start",
  };
  path.required = true;
  path.maxLength = 4096;
  path.placeholder = "/mnt/pool/domains/data.img";
  preview.setAttribute("aria-live", "polite");
  function invalidate() {
    generation++;
    preview.replaceChildren();
  }
  const active = vm.state === "running" ? vm.active : undefined;
  const liveDisk = active?.disks.find((d) => d.target === device);
  const savedDisk = vm.saved.disks.find((d) => d.target === device);
  const available = cap.modes;
  const sameDisk = (a?: Disk, b?: Disk) =>
    !!a &&
    !!b &&
    a.source === b.source &&
    a.format === b.format &&
    a.address === b.address &&
    a.bus === b.bus;
  function selection(): Change {
    const disk = mode.value === "config" ? savedDisk : liveDisk;
    return {
      vmId: vm.uuid,
      kind: k,
      mode: mode.value,
      target: device ?? target.value,
      value: attach ? path.value : disk?.source || "",
      format: attach ? format.value : disk?.format || "",
      extra: attach ? slot.value : disk?.address || "",
    };
  }
  const review = button("Review disk change", () =>
    run(async () => {
      if (!enabled || review.disabled || (attach && !path.reportValidity()))
        return;
      invalidate();
      const version = generation,
        change = selection();
      const plan: Plan = await api("", { action: "plan", change });
      if (version !== generation || !card.isConnected) return;
      if (
        !plan.id ||
        !plan.change ||
        !plan.beforeScopes ||
        !Number.isFinite(Date.parse(plan.expires)) ||
        Object.entries(change).some(
          ([key, v]) => (plan.change as any)[key] !== v,
        )
      )
        throw Error(
          t("The reviewed response does not match the requested change."),
        );
      preview.append(el("h4", t("Reviewed change")));
      const table = el("table", "", "avm-table");
      for (const [name, value] of [
        ["Virtual machine", vm.name],
        ["Operation", t(operationNames[k])],
        ["Disk target", change.target],
        ["Image path", change.value],
        ["Image format", change.format!],
        ["Guest PCI address", change.extra!],
        ["Apply mode", t(modeLabels[change.mode])],
      ]) {
        const row = el("tr");
        row.append(el("th", t(name)), el("td", value));
        table.append(row);
      }
      for (const [scope, value] of Object.entries(plan.beforeScopes)) {
        const row = el("tr");
        row.append(
          el("th", t(scope === "live" ? "Active" : "Saved")),
          el("td", t(value.value === "present" ? "Present" : "Absent")),
        );
        table.append(row);
      }
      preview.append(
        table,
        el(
          "p",
          t(
            attach
              ? "An existing image is attached without formatting it. Partitioning and mounting inside the guest are separate steps."
              : "Unmount the disk and stop guest applications using it before live removal. The image file is retained.",
          ),
        ),
        el(
          "p",
          t("Review expires at") +
            ": " +
            new Date(plan.expires).toLocaleTimeString(),
        ),
      );
      const apply = button(
        "Apply reviewed disk change",
        () =>
          run(async () => {
            if (version !== generation || !card.isConnected) return;
            if (Date.now() >= Date.parse(plan.expires)) {
              invalidate();
              preview.append(
                el("p", t("Review expired. Review the change again.")),
              );
              return;
            }
            apply.disabled = true;
            try {
              const job = await api("", {
                action: "submit",
                planId: plan.id,
                key: plan.id,
              });
              await submitted(job);
              invalidate();
            } finally {
              apply.disabled = false;
            }
          }),
        "avm-primary",
      );
      preview.append(apply);
    }),
  );
  if (attach) {
    const picker = browseField("Image path", path, "disk", file => {
      if (/\.qcow2$/i.test(file)) format.value = "qcow2";
      if (/\.raw$/i.test(file)) format.value = "raw";
    });
    controls.append(picker);
    controls.append(
      field("Image format", format),
      field("Disk target", target),
      field("Disk PCI address", slot),
    );
  }
  controls.append(
    field("Disk apply mode", mode),
    hint,
    el(
      "p",
      t(
        attach
          ? "Choose an existing independent RAW or QCOW2 image on a direct pool path."
          : "Unmount the disk and stop guest applications using it before live removal. The image file is retained.",
      ),
    ),
  );
  if (!enabled)
    controls.append(el("p", t("VM changes are disabled in Settings")));
  const retry = button("Check again", update);
  controls.append(status, retry, review, preview);
  function options(
    s: HTMLSelectElement,
    values: string[],
    labels?: Record<string, string>,
  ) {
    const old = s.value;
    s.replaceChildren(
      ...values.map((v) => {
        const o = el("option", labels ? t(labels[v]) : v);
        o.value = v;
        return o;
      }),
    );
    if (values.includes(old)) s.value = old;
  }
  function orderedOptions(live: string[] = [], saved: string[] = []) {
    return [
      ...new Set([...live.filter((v) => saved.includes(v)), ...saved, ...live]),
    ];
  }
  if (attach) {
    options(target, orderedOptions(active?.diskTargets, vm.saved.diskTargets));
    options(slot, orderedOptions(active?.diskSlots, vm.saved.diskSlots));
  }
  let timer: ReturnType<typeof setTimeout>;
  function update() {
    invalidate();
    clearTimeout(timer);
    retry.hidden = true;
    review.disabled = true;
    const version = generation;
    const live =
      available.includes("live") &&
      (attach
        ? active?.diskSlots?.includes(slot.value) &&
          active.diskTargets?.includes(target.value)
        : liveDisk?.detachable);
    const saved =
      available.includes("config") &&
      (attach
        ? vm.saved.diskSlots?.includes(slot.value) &&
          vm.saved.diskTargets?.includes(target.value)
        : savedDisk?.detachable);
    const conflict =
      !attach && !!liveDisk && !!savedDisk && !sameDisk(liveDisk, savedDisk);
    const modes = [];
    if (!conflict) {
      if (attach && live && saved && available.includes("both"))
        modes.push("both");
      if (saved) modes.push("config");
      if (live) modes.push("live");
      if (!attach && live && saved && available.includes("both"))
        modes.push("both");
    }
    options(mode, modes, modeLabels);
    for (const c of [target, path, format, slot]) c.disabled = !enabled;
    mode.disabled = !enabled || modes.length < 2;
    const reason = conflict
      ? "The active and saved targets refer to different disks."
      : live
        ? attach
          ? "This target and slot support live attachment."
          : "This disk supports live removal if the guest releases it."
        : !active
          ? "The VM is stopped. Saved changes take effect at its next start."
          : attach
            ? "This target or PCI slot is unavailable for live attachment."
            : liveDisk?.detachReason ||
              "This disk is absent from the running VM.";
    const timing =
      mode.value === "config" && active
        ? "The running VM keeps its current disks until a full stop and start."
        : mode.value === "live"
          ? "This change lasts until the VM stops."
          : mode.value === "both"
            ? "The change applies now and is kept for the next start."
            : "";
    const nextBoot =
      !vm.active && saved
        ? (
            attach
              ? vm.saved.diskHotplugSlots?.includes(slot.value)
              : savedDisk?.hotplugSlot
          )
          ? "At the next start this PCI slot supports guest hotplug."
          : "This fixed PCI slot requires a full stop and start for disk changes."
        : "";
    hint.textContent = [t(reason), nextBoot && t(nextBoot), timing && t(timing)]
      .filter(Boolean)
      .join(" ");
    status.replaceChildren();
    if (!modes.length) {
      status.textContent = t(
        conflict
          ? "The active and saved targets refer to different disks."
          : savedDisk?.detachReason ||
              "There is no applicable mode for this selection.",
      );
      return;
    }
    if (!enabled) return;
    if (attach && !path.value.startsWith("/")) {
      status.textContent = t(
        "Enter the absolute path of the disk image to check its availability.",
      );
      return;
    }
    const change = selection();
    status.textContent = t("Checking the image and its storage references…");
    const current = () => version === generation && card.isConnected;
    timer = setTimeout(async () => {
      if (!current()) return;
      try {
        const result = await api("disk-device", change);
        if (!current()) return;
        if (
          !result.change ||
          typeof result.available !== "boolean" ||
          Object.entries(change).some(
            ([key, value]) => result.change[key] !== value,
          ) ||
          (result.available && result.revision !== (vm.diskDeviceRevision || vm.revision))
        )
          throw Error(t("Refresh VM inventory and check the disk again."));
        if (!result.available)
          throw Error(
            result.reason || t("Disk eligibility could not be verified."),
          );
        status.textContent = t("Image and storage references checked.");
        review.disabled = false;
      } catch (error) {
        if (!current()) return;
        status.textContent = t((error as Error).message);
        retry.hidden = false;
      }
    }, 300);
  }
  for (const control of [target, slot, format, mode]) control.onchange = update;
  path.oninput = update;
  update();
  return card;
}
