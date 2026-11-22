// SPDX-License-Identifier: GPL-2.0-only
import { el, field, input, select } from "./dom";
import { t } from "./i18n";
import { reviewed } from "./provisioning";
import { comparison, operationNames } from "./operations";
import type { VM, HardwareGroup } from "./types";

export function hardwareEditors(
  vm: VM,
  match: (key: string) => boolean,
  allowed: boolean,
  done: (job: {id:string}) => Promise<void>,
) {
  const root = el("div", "", "avm-hardware avm-hardware-fields");
  for (const g of vm.saved.hardwareEditors || [])
    if (match(g.key)) root.append(hardwareEditor(vm, g, allowed, done));
  return root;
}
function hardwareEditor(
  vm: VM,
  g: HardwareGroup,
  allowed: boolean,
  done: (job: {id:string}) => Promise<void>,
) {
  const card = el("section", "", "avm-card");
  card.dataset.hardwareGroup = g.key;
  const suffix = g.key.includes(":")
    ? " · " + g.key.split(":").slice(1).join(":")
    : "";
  card.append(el("h3", t(g.title) + suffix), el("p", t(g.help)));
  if (g.key.startsWith("disk:"))
    card.append(
      el(
        "p",
        t(
          "For checksummed Btrfs disks, use writeback or writethrough cache with the threads I/O backend. Direct I/O requires a separately prepared and validated storage profile.",
        ),
        "avm-guidance",
      ),
    );
  const live = vm.active?.hardwareEditors?.find((x) => x.key === g.key);
  const details = el("details");
  details.append(
    el("summary", t("Active and saved configuration")),
    comparison(
      g.fields.map((f) => [
        f.label,
        live?.fields.find((x) => x.key === f.key)?.value || "—",
        f.value || t("Default"),
      ]),
    ),
  );
  card.append(details);
  const controls = new Map<string, HTMLInputElement | HTMLSelectElement>();
  for (const f of g.fields) {
    const choices = f.choices
      ? [...new Set([...(f.value ? [f.value] : [""]), ...f.choices])]
      : undefined;
    const control = choices
      ? select(choices, f.value, false)
      : input(f.value, f.maximum ? "number" : "text");
    if (control instanceof HTMLSelectElement)
      for (const o of control.options)
        if (!o.value) o.textContent = t("Default");
    if (control instanceof HTMLInputElement) {
      control.maxLength = 256;
      if (f.maximum) {
        control.min = String(f.minimum ?? 0);
        control.max = String(f.maximum);
        control.step = "1";
      }
    }
    control.disabled = !!g.reason;
    controls.set(f.key, control);
    card.append(field(f.label, control));
  }
  const changed = () =>
    Object.fromEntries(
      g.fields
        .filter((f) => controls.get(f.key)!.value !== f.value)
        .map((f) => [f.key, controls.get(f.key)!.value]),
    );
  const reasons = () => [
    ...(!allowed
      ? [t("Enable experimental VM changes in Settings first.")]
      : []),
    ...(g.reason ? [t(g.reason)] : []),
    ...(g.offline && vm.state !== "shut off"
      ? [t("Stop the VM before changing this hardware section.")]
      : []),
    ...(g.key.startsWith("nic:") &&
    controls.get("queues")?.value &&
    controls.get("model")?.value !== "virtio"
      ? [
          t(
            "Network queues require the virtio adapter model. Select virtio or clear the queue setting. Changes take effect after a full stop and start.",
          ),
        ]
      : []),
    ...(!Object.keys(changed()).length
      ? [t("Choose a hardware field to change.")]
      : []),
  ];
  card.append(el("p", t("Save for next full stop/start"), "avm-guidance"));
  reviewed(
    card,
    "Review hardware settings",
    "Save reviewed hardware settings",
    () => {
      for (const control of controls.values())
        if (!control.reportValidity())
          throw Error(t("Check the hardware field values."));
      return {
        kind: "hardware.edit",
        vmId: vm.uuid,
        mode: "config",
        target: g.key,
        value: JSON.stringify(changed()),
      };
    },
    () =>
      [
        vm.name,
        t(g.title),
        ...g.fields
          .filter((f) => controls.get(f.key)!.value !== f.value)
          .map(
            (f) =>
              t(f.label) +
              ": " +
              (f.value || t("Default")) +
              " → " +
              (controls.get(f.key)!.value || t("Default")),
          ),
        t("Save for next full stop/start"),
      ].join(" · "),
    reasons,
    done,
  );
  return card;
}
export function runtimeHardware(
  vm: VM,
  allowed: boolean,
  done: () => Promise<void>,
  part: "threads" | "lifecycle",
) {
  const root = el("section", "", "avm-card");
  root.append(
    el("h3", t(part === "threads" ? "I/O threads" : "Power event policies")),
  );
  root.append(
    el(
      "p",
      t(
        part === "threads"
          ? "Create a thread before assigning it to a disk. Remove it only after all disk and controller references are cleared. CPU pinning is available in Processor."
          : "These policies control the response to guest power events. Editing a policy does not issue a power command.",
      ),
    ),
  );
  const modes =
    vm.state === "running" ? ["both", "live", "config"] : ["config"];
  const scope = select(modes, undefined, false);
  for (const o of scope.options)
    o.textContent = t(
      o.value === "live"
        ? "Apply live"
        : o.value === "both"
          ? "Apply live and save"
          : "Save for next full stop/start",
    );
  const kind = select(
    part === "threads"
      ? ["iothread.add", "iothread.remove", "iothread.tune"]
      : ["lifecycle.set"],
    undefined,
    false,
  );
  for (const o of kind.options) o.textContent = t(operationNames[o.value]);
  const target =
    part === "threads"
      ? input(
          String(
            Math.max(
              0,
              ...(vm.saved.ioThreads || []),
              ...(vm.active?.ioThreads || []),
            ) + 1,
          ),
          "number",
        )
      : select(["poweroff", "reboot", "crash"], undefined, false);
  if (target instanceof HTMLInputElement) {
    target.min = "1";
    target.max = "65535";
    target.step = "1";
    target.required = true;
  }
  const parameter = select(
      [
        "poll-max-ns",
        "poll-grow",
        "poll-shrink",
        "thread-pool-min",
        "thread-pool-max",
      ],
      undefined,
      false,
    ),
    amount = input("0", "number");
  amount.min = "0";
  amount.max = "10000000";
  amount.step = "1";
  const tuning = el("div");
  tuning.append(
    field("Tuning parameter", parameter),
    field("Tuning value", amount),
  );
  tuning.hidden = true;
  kind.addEventListener("change", () => {
    tuning.hidden = kind.value !== "iothread.tune";
    if (part === "threads" && kind.value !== "iothread.add") {
      const d = scope.value === "live" ? vm.active : vm.saved;
      target.value = String(d?.ioThreads?.[0] || 1);
    }
  });
  parameter.addEventListener("change", () => {
    amount.min = parameter.value === "thread-pool-max" ? "1" : "0";
    amount.max =
      parameter.value === "poll-max-ns"
        ? "10000000"
        : parameter.value.startsWith("thread-pool")
          ? "64"
          : "1024";
    if (Number(amount.value) < Number(amount.min)) amount.value = amount.min;
  });
  const value = select(["destroy", "restart"], undefined, false);
  if (part === "threads")
    root.append(
      comparison([
        [
          "I/O threads",
          vm.active?.ioThreads?.join(", ") || "—",
          vm.saved.ioThreads?.join(", ") || "—",
        ],
      ]),
    );
  root.append(
    field("Operation", kind),
    field(part === "threads" ? "I/O thread ID" : "Guest power event", target),
  );
  if (part === "lifecycle") {
    root.append(field("Event policy", value));
    const refresh = () => {
      const choices = [
        "destroy",
        "restart",
        ...(target.value === "crash"
          ? ["preserve", "coredump-destroy", "coredump-restart"]
          : []),
      ];
      value.replaceChildren(
        ...choices.map((v) => {
          const o = el("option", v);
          o.value = v;
          return o;
        }),
      );
    };
    target.addEventListener("change", refresh);
    const current = vm.active?.hardwareEditors?.find(
        (g) => g.key === "lifecycle",
      ),
      saved = vm.saved.hardwareEditors?.find((g) => g.key === "lifecycle");
    root.append(
      comparison(
        (saved?.fields || []).map((f) => [
          f.label,
          current?.fields.find((x) => x.key === f.key)?.value || "—",
          f.value || t("Default"),
        ]),
      ),
    );
  }
  if (part === "threads") root.append(tuning);
  root.append(field("Application mode", scope));
  reviewed(
    root,
    "Review hardware policy",
    "Apply reviewed hardware policy",
    () => {
      if (
        !target.reportValidity() ||
        (kind.value === "iothread.tune" && !amount.reportValidity())
      )
        throw Error(t("Check the hardware field values."));
      return {
        kind: kind.value,
        vmId: vm.uuid,
        mode: scope.value,
        target: target.value,
        value:
          kind.value === "iothread.tune"
            ? amount.value
            : part === "threads"
              ? ""
              : value.value,
        extra: kind.value === "iothread.tune" ? parameter.value : "",
      };
    },
    (p) =>
      [
        vm.name,
        t(operationNames[kind.value]),
        p.before.change,
        scope.selectedOptions[0].textContent,
      ].join(" · "),
    () => {
      if (!allowed)
        return [t("Enable experimental VM changes in Settings first.")];
      const cap = vm.capabilities[kind.value];
      if (!cap?.available)
        return [t(cap?.reason || "This host does not offer this edit.")];
      const selected =
        scope.value === "both"
          ? [vm.active, vm.saved]
          : [scope.value === "live" ? vm.active : vm.saved];
      if (part === "threads") {
        const id = Number(target.value);
        if (
          kind.value === "iothread.add" &&
          selected.some((d) => d?.ioThreads?.includes(id))
        )
          return [t("No change to apply in the selected scope.")];
        if (
          kind.value !== "iothread.add" &&
          selected.some((d) => !d?.ioThreads?.includes(id))
        )
          return [t("The selected I/O thread does not exist.")];
        if (
          kind.value === "iothread.remove" &&
          selected.some((d) =>
            d?.hardwareEditors?.some(
              (g) =>
                g.key.startsWith("disk:") &&
                g.fields.some(
                  (f) => f.key === "iothread" && f.value === target.value,
                ),
            ),
          )
        )
          return [
            t("The I/O thread is still assigned to a disk or controller."),
          ];
      } else if (
        selected.some(
          (d) =>
            d?.hardwareEditors
              ?.find((g) => g.key === "lifecycle")
              ?.fields.find((f) => f.key === target.value)?.value ===
            value.value,
        )
      )
        return [t("No change to apply in the selected scope.")];
      return [];
    },
    done,
  );
  return root;
}

export function cpuFeatureEditor(
  vm: VM,
  allowed: boolean,
  done: () => Promise<void>,
) {
  const card = el("section", "", "avm-card"),
    name = input(),
    policy = select(
      ["require", "disable", "optional", "forbid"],
      undefined,
      false,
    );
  name.pattern = "[A-Za-z0-9_.+-]{1,80}";
  name.required = true;
  name.maxLength = 80;
  card.append(
    el("h3", t("Add CPU feature policy")),
    el(
      "p",
      t(
        "The host validates the requested CPU feature before saving. Changes apply at the next full start.",
      ),
    ),
    field("Feature name", name),
    field("Feature policy", policy),
  );
  reviewed(
    card,
    "Review CPU feature",
    "Save CPU feature",
    () => {
      if (!name.reportValidity())
        throw Error(t("Enter a valid CPU feature name."));
      return {
        kind: "cpu.feature",
        vmId: vm.uuid,
        mode: "config",
        target: name.value,
        value: policy.value,
      };
    },
    () =>
      [
        vm.name,
        name.value,
        policy.value,
        t("Save for next full stop/start"),
      ].join(" · "),
    allowed && !!vm.capabilities["cpu.feature"]?.available,
    done,
  );
  return card;
}
