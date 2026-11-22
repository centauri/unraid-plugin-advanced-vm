import {capacityField,capacityText} from "./capacity";
import { browseField } from "./path-picker";
// SPDX-License-Identifier: GPL-2.0-only
import { api } from "./api";
import { t } from "./i18n";
import { el, button, field, input, select } from "./dom";
import type { VM, Definition, Change, Plan } from "./types";
export const operationNames: Record<string, string> = {
  "hardware.edit": "Edit hardware settings",
  "pcie.prepare": "Reserve free PCIe ports",
  "cpu.feature": "Set CPU feature policy",
  "lifecycle.set": "Edit power event policy",
  "iothread.add": "Add I/O thread",
  "iothread.remove": "Remove I/O thread",
  "iothread.tune": "Tune I/O thread",
  "backup.live": "Live disk backup",
  "snapshot.create": "Create disk snapshot",
  "template.create": "Create template",
  "resource.prepare": "Reserve hotplug capacity",
  "cpu.hotplug": "Add live vCPUs",
  "cpu.assign": "Edit assigned processors",
  "memory.assign": "Edit startup memory",
  "nic.bridge": "Change bridge or access VLAN",
  "nic.source": "Edit network connection",
  "nic.reconnect": "Reconnect live network",
  "memory.hotplug": "Add a live memory module",
  "disk.relocate": "Live disk relocation",
  "vm.relocate": "Offline VM relocation",
  "vm.export": "Export VM",
  "vm.import": "Import VM",
  "template.deploy": "Deploy a VM from a template",
  "maintenance.run": "Run maintenance plan",
  "startup.start": "Startup dependencies",
  "snapshot.restore": "Restore disk snapshot",
  "snapshot.prune": "Remove disk snapshot",
  "media.mount": "Insert or replace ISO",
  "media.eject": "Eject ISO",
  "disk.attach": "Attach virtual disk",
  "disk.detach": "Detach virtual disk",
  "nic.attach": "Add network adapter",
  "nic.detach": "Remove network adapter",
  "disk.grow": "Grow disk",
  "disk.throttle": "Disk I/O limit",
  "cpu.pin": "CPU pinning",
  "cpu.emulatorpin": "Emulator CPU pinning",
  "cpu.iothreadpin": "I/O thread CPU pinning",
  "cpu.shares": "CPU scheduling weight",
  "cpu.quota": "CPU quota",
  "memory.balloon": "Memory balloon target",
  "nic.link": "Network link",
  "nic.bandwidth": "Network bandwidth",
};
const modeNames: Record<string, string> = {
  live: "Apply live",
  offline: "Grow while shut off",
  both: "Apply live and save",
  config: "Save for next full stop/start",
};
export function comparison(rows: [string, string, string][]) {
  const table = el("table", "", "avm-table"),
    head = el("thead"),
    body = el("tbody"),
    row = el("tr");
  for (const title of ["Setting", "Active", "Saved"])
    row.append(el("th", t(title)));
  head.append(row);
  table.append(head, body);
  for (const [name, active, saved] of rows) {
    const row = el("tr");
    row.append(el("th", t(name)), el("td", active), el("td", saved));
    body.append(row);
  }
  return table;
}
function targets(d: Definition | undefined, kind: string): string[] {
  if (!d) return [];
  if (kind.startsWith("media."))
    return (d.optical || [])
      .filter((x) => x.supported && (kind !== "media.eject" || x.source))
      .map((x) => x.target);
  if (kind.startsWith("disk.")) return d.disks.map((x) => x.target);
  if (kind.startsWith("nic.")) return d.nics.map((x) => x.mac);
  if (kind === "cpu.iothreadpin") return (d.ioThreads || []).map(String);
  if (kind === "cpu.pin")
    return d.vcpus > 0 && d.vcpus <= 4096
      ? Array.from({ length: d.vcpus }, (_, i) => String(i))
      : [];
  return [""];
}
export function configuredValue(
  d: Definition | undefined,
  kind: string,
  target: string,
  extra: string,
): string {
  if (!d) return "—";
  const unset = t("Not explicitly set"),
    missing = t("Target absent"),
    unit = (v: number | undefined, s: string) =>
      v == null ? unset : `${v} ${s}`;
  switch (kind) {
    case "media.mount":
    case "media.eject": {
      const drive = d.optical?.find((x) => x.target === target);
      return drive ? drive.source || t("Empty drive") : missing;
    }
    case "cpu.pin":
      return Number(target) < d.vcpus
        ? d.vcpuPins?.find((p) => String(p.id) === target)?.cpuSet ||
            d.cpuSet ||
            unset
        : missing;
    case "cpu.emulatorpin":
      return d.emulatorPin || d.cpuSet || unset;
    case "cpu.iothreadpin":
      return d.ioThreads?.includes(Number(target))
        ? d.ioThreadPins?.find((p) => String(p.id) === target)?.cpuSet || unset
        : missing;
    case "cpu.shares": return d.cpuShares?.toString() || unset;
    case "cpu.quota":
      return `${unit(d.cpuQuota, "µs")} / ${unit(d.cpuPeriod, "µs")}`;
    case "memory.balloon":
      return capacityText(d.memoryKiB*1024);
    case "disk.grow": {
      const x = d.disks.find((x) => x.target === target);
      return !x
        ? missing
        : x.capacity
          ? capacityText(x.capacity)
          : t("Capacity not available");
    }
    case "disk.throttle": {
      const x = d.disks.find((x) => x.target === target);
      return !x
        ? missing
        : unit(
            x.ioLimits?.[extra],
            extra === "total_iops_sec" ? "IOPS" : "B/s",
          );
    }
    case "nic.link":
      return d.nics.find((x) => x.mac === target)?.link || missing;
    case "nic.bandwidth": {
      const x = d.nics.find((x) => x.mac === target);
      return !x
        ? missing
        : unit(
            (extra === "inbound" ? x.inbound : x.outbound)?.average,
            "KiB/s",
          );
    }
    default:
      return t("unavailable");
  }
}
function growthReason(reason: string) {
  const messages: Record<string, string> = {
    "this hypervisor does not advertise guarded grow-only disk resizing":
      "The host cannot guarantee grow-only resizing while running. Fully shut down the VM to check offline growth.",
    "select an eligible disk on a fully stopped VM":
      "Select an independent writable RAW or QCOW2 disk on a fully stopped VM.",
    "Snapshot metadata is incomplete. Inspect the snapshot timeline before resizing.":
      "Open Snapshots and check the incomplete catalogue before resizing.",
    "This disk is read-only or shared. Growth requires exclusive write access.":
      "This disk is read-only or shared. Growth requires exclusive write access.",
    "This disk has backing layers. Growth requires an independent image.":
      "This disk has backing layers. Growth requires an independent image.",
    "The VM must be running or fully shut off.":
      "The VM must be running or fully shut off.",
    "Another image has internal snapshots. Exclusive ownership could not be verified.":
      "Another image has internal snapshots. Exclusive ownership could not be verified.",
    "Another disk check is in progress. Try again shortly.":
      "Another disk check is in progress. Try again shortly.",
    "the image is referenced by another disk or recovery point":
      "Another disk or recovery point references this file. Resizing requires exclusive ownership.",
    "hard-linked disks cannot be resized":
      "Another filename links to this disk. Resizing requires exclusive ownership.",
    "disk is busy or offline image inspection failed":
      "The disk is busy or its metadata could not be read.",
    "image format, backing chain, encryption or snapshot state is unsupported":
      "The image has unsupported metadata, encryption, backing layers or internal snapshots.",
    "resize requires an exclusive file-backed disk without backing layers":
      "Select an independent writable RAW or QCOW2 disk.",
  };
  return t(messages[reason] || reason);
}
export function operationEditor(
  vm: VM,
  kinds: string[],
  enabled: boolean,
  run: (f: () => Promise<void>) => Promise<void>,
  submitted: (job: {id:string}) => Promise<void>,
  showSnapshots?: () => void,
  device?: string,
) {
  const c = el("section", "", "avm-card");
  const title = t(
    device === undefined ? "Change configuration" : operationNames[kinds[0]],
  );
  c.setAttribute("aria-label", title);
  c.append(el("h3", title));
  const kind = select(kinds);
  for (const o of kind.options) o.textContent = t(operationNames[o.value]);
  const controls = el("div");
  if (device === undefined) c.append(field("Operation", kind));
  c.append(controls);
  let generation = 0;
  kind.onchange = fill;
  fill();
  return c;
  function fill() {
    generation++;
    controls.replaceChildren();
    const k = kind.value,
      cap = vm.capabilities[k];
    const inspectGrowth =
      k === "disk.grow" &&
      ["running", "shut off"].includes(vm.state) &&
      (vm.active || vm.saved).disks.length > 0;
    if ((!cap?.available || !cap.modes?.length) && !inspectGrowth) {
      const reason =
        cap?.reason ||
        (k === "media.mount"
          ? "An existing read-only file-backed SATA, IDE or SCSI CD-ROM drive is required"
          : k === "media.eject"
            ? "A supported CD-ROM drive with inserted media is required"
            : "Operation unavailable");
      controls.append(el("p", t(reason), "avm-guidance avm-blocked"));
      return;
    }
    const mode = select(
      cap?.modes?.length
        ? cap.modes
        : [vm.state === "shut off" ? "offline" : "live"],
    );
    for (const o of mode.options)
      o.textContent = t(modeNames[o.value] || o.value);
    if (
      device !== undefined &&
      !targets(
        mode.value === "live" || mode.value === "both" ? vm.active : vm.saved,
        k,
      ).includes(device) &&
      [...mode.options].some((o) => o.value === "config") &&
      targets(vm.saved, k).includes(device)
    )
      mode.value = "config";
    const target = select([], undefined, false),
      targetField = field("Target", target);
    const value =
      k === "nic.link"
        ? select(["up", "down"])
        : input(
            "",
            k.endsWith("pin") || k.startsWith("media.") ? "text" : "number",
          );
    const extra =
      k === "disk.throttle"
        ? select(["total_bytes_sec", "total_iops_sec"], undefined, false)
        : k === "nic.bandwidth"
          ? select(["inbound", "outbound"])
          : input(k === "cpu.quota" ? "100000" : "");
    if (k === "disk.throttle")
      for (const o of extra instanceof HTMLSelectElement ? extra.options : [])
        o.textContent = t(
          o.value === "total_bytes_sec"
            ? "Total bytes per second"
            : "Total IOPS",
        );
    if (value instanceof HTMLInputElement) {
      value.required = k !== "media.eject";
      value.maxLength = k === "media.mount" ? 4096 : 256;
      if (k === "media.mount")
        value.placeholder = "/mnt/pool/isos/installer.iso";
      if (value.type === "number")
        value.step =
          mode.value === "offline" && k === "disk.grow" ? "512" : "1";
    }
    const valueLabel =
      k === "cpu.shares" ? "CPU scheduling weight" : k === "media.mount"
        ? "ISO image path"
        : k === "media.eject"
          ? "Media after change"
          : k === "nic.link"
            ? "Link state"
            : k === "disk.grow"
              ? "New total capacity in bytes"
              : k === "memory.balloon"
                ? "Memory in KiB"
                : k === "nic.bandwidth"
                  ? "Bandwidth in KiB per second"
                  : k === "cpu.quota"
                    ? "CPU quota in microseconds"
                    : k.endsWith("pin")
                      ? "Host CPU set"
                      : "Value";
    const current = el("div", "", "avm-current-values"),
      preview = el("div", "", "avm-preview");
    preview.setAttribute("aria-live", "polite");
    const review = button("Review change", () =>
      run(async () => {
        if (
          review.disabled ||
          !enabled ||
          !target.options.length ||
          !value.reportValidity() ||
          !extra.reportValidity()
        )
          return;
        invalidate();
        const requestGeneration = generation;
        const change: Change = {
          vmId: vm.uuid,
          kind: k,
          mode: mode.value,
          target: target.value,
          value: value.value,
          extra: extra.value,
        };
        const plan: Plan = await api("", { action: "plan", change });
        if (generation !== requestGeneration || !c.isConnected) return;
        if (
          !plan.id ||
          !plan.beforeScopes ||
          !Number.isFinite(Date.parse(plan.expires)) ||
          !plan.change ||
          Object.entries(change).some(
            ([key, v]) =>
              (plan.change as any)[key] !== v &&
              !((plan.change as any)[key] == null && v === ""),
          )
        )
          throw Error(
            t("The reviewed response does not match the requested change."),
          );
        preview.replaceChildren(
          el("h4", t("Reviewed change")),
          el("p", t("Review the target and values before applying.")),
        );
        const table = el("table", "", "avm-table");
        const rows: [string, string][] = [
          ["Virtual machine", vm.name],
          ["Operation", t(operationNames[k])],
          ["Target", change.target || vm.name],
          ["Apply mode", t(modeNames[change.mode])],
          [valueLabel, k === "media.eject" ? t("Empty drive") : change.value],
        ];
        if (k === "cpu.quota")
          rows.push(["CPU period in microseconds", change.extra || ""]);
        if (k === "disk.throttle" || k === "nic.bandwidth")
          rows.push([
            "Limit type",
            t(
              change.extra === "total_bytes_sec"
                ? "Total bytes per second"
                : change.extra === "total_iops_sec"
                  ? "Total IOPS"
                  : change.extra || "",
            ),
          ]);
        for (const [name, text] of rows) {
          const row = el("tr");
          row.append(el("th", t(name)), el("td", text));
          table.append(row);
        }
        preview.append(table, el("h4", t("Values read during review")));
        const before = el("table", "", "avm-table");
        for (const [scope, observed] of Object.entries(plan.beforeScopes)) {
          const row = el("tr");
          row.append(
            el(
              "th",
              t(
                scope === "offline"
                  ? "Current disk capacity in bytes"
                  : scope === "live"
                    ? "Active"
                    : "Saved",
              ),
            ),
            el(
              "td",
              k.startsWith("media.")
                ? observed.value || t("Empty drive")
                : observed.value +
                    (observed.extra ? ` / ${observed.extra}` : ""),
            ),
          );
          before.append(row);
          if (observed.observed != null) {
            const row = el("tr");
            row.append(
              el("th", t("Observed balloon memory in KiB")),
              el("td", observed.observed),
            );
            before.append(row);
          }
        }
        preview.append(
          before,
          el(
            "p",
            t("Review expires at") +
              ": " +
              new Date(plan.expires).toLocaleTimeString(),
          ),
        );
        if (k === "disk.grow")
          preview.append(
            el(
              "p",
              t(
                "Guest partitions and filesystems must be expanded separately.",
              ),
            ),
          );
        const apply = button(
          "Apply reviewed change",
          () =>
            run(async () => {
              if (generation !== requestGeneration || !c.isConnected) return;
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
    const guidance = el("div", "", "avm-guidance");
    guidance.setAttribute("aria-live", "polite");
    controls.append(
      field("Apply mode", mode),
      targetField,
      guidance,
      current,
      ...(k === "media.eject" ? [] : [k === "media.mount" && value instanceof HTMLInputElement ? browseField(valueLabel, value, "iso") : value instanceof HTMLInputElement && k==="disk.grow" ? capacityField("New total capacity",value,"B") : value instanceof HTMLInputElement && k==="memory.balloon" ? capacityField("Balloon target",value,"KiB") : field(valueLabel, value)]),
    );
    if (device !== undefined) controls.prepend(guidance);
    if (["disk.throttle", "nic.bandwidth", "cpu.quota"].includes(k))
      controls.append(
        field(
          k === "cpu.quota"
            ? "CPU period in microseconds"
            : k === "nic.bandwidth"
              ? "Traffic direction"
              : "Limit type",
          extra,
        ),
      );

    if (k === "cpu.shares" && value instanceof HTMLInputElement) {
      value.min="2"; value.max="10000";
      controls.append(el("p",t("Choose a relative weight from 2 to 10000. A higher weight gives this VM more CPU time when guests compete.")));
    }
    if (k === "cpu.quota")
      controls.append(
        el(
          "p",
          t(
            "Quota applies per virtual CPU. Use -1 for unlimited. Period is in microseconds.",
          ),
        ),
      );
    if (k === "disk.throttle" || k === "nic.bandwidth")
      controls.append(
        el(
          "p",
          t(
            "Zero removes the selected limit. Advanced existing limits require a separate workflow.",
          ),
        ),
      );
    if (k === "media.mount")
      controls.append(
        el("p", t("Select an ISO 9660 image on a direct local pool path.")),
      );
    if (k === "media.eject")
      controls.append(
        el("p", t("Unmount the medium inside the guest before ejecting it.")),
      );
    if (k === "nic.link")
      controls.append(
        el("p", t("Changing link state can interrupt guest connectivity.")),
      );
    if (k === "memory.balloon")
      controls.append(
        el(
          "p",
          t(
            "Definition memory and observed balloon memory can differ while the guest responds.",
          ),
        ),
      );
    if (k === "disk.grow")
      controls.append(
        el(
          "p",
          t(
            "Review shows the proposed capacity. Applying it permanently grows the disk. Extend the partition and filesystem in the guest afterwards.",
          ),
        ),
      );
    if (!enabled)
      controls.append(el("p", t("VM changes are disabled in Settings")));
    controls.append(review, preview);
    function invalidate() {
      generation++;
      preview.replaceChildren();
    }
    function showCurrent() {
      current.replaceChildren(
        el("h4", t("Loaded configuration")),
        comparison([
          [
            operationNames[k],
            configuredValue(vm.active, k, target.value, extra.value),
            configuredValue(vm.saved, k, target.value, extra.value),
          ],
        ]),
      );
    }
    function chooseTargets() {
      const old = target.value;
      let allowed = targets(
        mode.value === "live" || mode.value === "both" ? vm.active : vm.saved,
        k,
      );

      if (mode.value === "both") {
        const saved = targets(vm.saved, k);
        allowed = allowed.filter((v) => saved.includes(v));
        if (k.startsWith("disk."))
          allowed = allowed.filter((id) => {
            const a = vm.active!.disks.find((x) => x.target === id)!,
              s = vm.saved.disks.find((x) => x.target === id)!;
            return a.source === s.source && a.format === s.format;
          });
      }
      if (device !== undefined) allowed = allowed.filter((id) => id === device);
      target.replaceChildren(
        ...allowed.map((v) => {
          const o = el("option", v || "—");
          o.value = v;
          return o;
        }),
      );
      if (allowed.includes(old)) target.value = old;
      targetField.hidden =
        device !== undefined || (allowed.length === 1 && allowed[0] === "");
      review.disabled = !enabled || !allowed.length;
      value.disabled = !enabled || !allowed.length;
      extra.disabled = !enabled || !allowed.length;
      showCurrent();
      checkTarget();
      if (!allowed.length)
        current.append(
          el(
            "p",
            t(
              device === undefined
                ? "No compatible target exists in every selected configuration."
                : mode.value === "both"
                  ? "The selected device must have a matching identity in both the active and saved configurations."
                  : k === "media.eject"
                    ? "The selected drive must contain removable media in this configuration."
                    : k === "media.mount"
                      ? "The selected drive must support file-backed optical media in this configuration."
                      : "The selected device is absent from this configuration. Choose another application mode.",
            ),
            "avm-error",
          ),
        );
    }
    let observation = 0;
    async function checkTarget() {
      const ticket = ++observation;
      const device = target.value;
      const defs =
        mode.value === "both"
          ? [vm.active, vm.saved]
          : [mode.value === "live" ? vm.active : vm.saved];
      const blocked = (reason: string) => {
        guidance.className = "avm-guidance avm-blocked";
        guidance.replaceChildren(
          el("strong", t("Change unavailable")),
          el("p", reason),
        );
        review.disabled = value.disabled = true;
      };
      guidance.replaceChildren();
      guidance.className = "avm-guidance";
      value.disabled = review.disabled = !enabled || !target.options.length;
      if (!target.options.length) return;
      if (
        k === "disk.throttle" &&
        defs.some((d) => d?.disks.find((x) => x.target === device)?.readOnly)
      ) {
        blocked(
          t(
            "This disk is read-only or shared. Select a writable disk to set I/O limits.",
          ),
        );
        return;
      }
      const disks = defs.map((d) => d?.disks.find((x) => x.target === device));
      if (
        k === "disk.throttle" &&
        disks.some(
          (d) =>
            d?.ioGroup ||
            Object.entries(d?.ioLimits || {}).some(
              ([key, amount]) =>
                amount !== 0 &&
                !["total_bytes_sec", "total_iops_sec"].includes(key),
            ),
        )
      ) {
        blocked(
          t(
            "This disk uses a shared throttle group or advanced I/O limits. Changing a single limit here could affect other settings.",
          ),
        );
        return;
      }
      if (k === "memory.balloon") {
        if (defs.some((d) => !d?.balloon)) {
          blocked(
            t("The selected configuration has no memory balloon device."),
          );
          return;
        }
        const amount = value as HTMLInputElement;
        amount.min = String(128 * 1024);
        amount.max = String(Math.min(...defs.map((d) => d!.maxMemoryKiB)));
      }
      if (
        k === "nic.bandwidth" &&
        defs.some(
          (d) => d?.nics.find((x) => x.mac === device)?.type !== "bridge",
        )
      ) {
        blocked(
          t(
            "Traffic limits require a bridge interface. Select a bridged adapter.",
          ),
        );
        return;
      }
      if (
        k === "nic.bandwidth" &&
        defs.some((d) => {
          const n = d?.nics.find((x) => x.mac === device);
          const limits = extra.value === "inbound" ? n?.inbound : n?.outbound;
          return limits && (limits.peak || limits.burst || limits.floor);
        })
      ) {
        blocked(
          t(
            "This direction already has peak, burst or floor limits. Editing only the average could overwrite them.",
          ),
        );
        return;
      }
      if (k !== "disk.grow") return;
      review.disabled = value.disabled = true;
      guidance.textContent = t("Checking disk and snapshot references…");
      const currentSelection = () =>
        c.isConnected &&
        ticket === observation &&
        kind.value === k &&
        controls.contains(guidance) &&
        target.value === device;
      try {
        const result = await api("disk-growth", undefined, {
          vmId: vm.uuid,
          target: device,
        });
        if (!currentSelection()) return;
        if (
          result.vmId !== vm.uuid ||
          result.revision !== vm.revision ||
          result.target !== device ||
          typeof result.available !== "boolean"
        )
          throw Error(t("Refresh VM inventory and check the disk again."));
        if (result.snapshots?.length) {
          blocked(
            t(
              "Growing this disk would change a file used by the following snapshots. They depend on its existing layout for recovery.",
            ),
          );
          const list = el("ul");
          for (const name of result.snapshots) list.append(el("li", name));
          guidance.append(list);
          if (showSnapshots)
            guidance.append(button("View snapshots", showSnapshots));
          return;
        }
        if (!result.available || !cap?.available) {
          blocked(
            growthReason(
              result.reason || cap?.reason || "Operation unavailable",
            ),
          );
          return;
        }
        if (!/^\d+$/.test(result.capacity))
          throw Error(t("Disk capacity could not be verified."));
        const size = BigInt(result.capacity);
        const input = value as HTMLInputElement;
        input.min = String(
          mode.value === "offline" ? (size / 512n + 1n) * 512n : size + 1n,
        );
        if (result.poolFreeBytes) input.max=String(size+BigInt(result.poolFreeBytes));
        guidance.textContent = t("Current capacity")+" · "+capacityText(Number(size));
        current.replaceChildren(
          el("h4", t("Loaded configuration")),
          comparison([
            [
              operationNames[k],
              mode.value === "offline" ? "—" : size.toLocaleString() + " B",
              mode.value === "offline"
                ? size.toLocaleString() + " B"
                : configuredValue(vm.saved, k, device, extra.value),
            ],
          ]),
        );
        review.disabled = value.disabled = !enabled;
      } catch (err) {
        if (!currentSelection()) return;
        blocked(
          t("Disk eligibility could not be verified.") +
            " " +
            growthReason((err as Error).message),
        );
        guidance.append(
          button("Check again", () => {
            void checkTarget();
          }),
        );
      }
    }
    mode.onchange = () => {
      invalidate();
      chooseTargets();
    };
    target.onchange = () => {
      invalidate();
      showCurrent();
      checkTarget();
    };
    extra.onchange = () => {
      invalidate();
      showCurrent();
      checkTarget();
    };
    value.oninput = invalidate;
    value.onchange = invalidate;
    extra.oninput = invalidate;
    chooseTargets();
  }
}
