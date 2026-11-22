// SPDX-License-Identifier: GPL-2.0-only
import { capacityField } from "./capacity";
import {readWhileOpen} from "./live-read";
import type {Job} from "./types";
import { networkLabel } from "./network";
import { api } from "./api";
import { button, el, field, input } from "./dom";
import { t } from "./i18n";
import { reviewed } from "./provisioning";
import type { VM, Settings, Networks } from "./types";

function conditions(vm: VM, settings: Settings, kind: string) {
  const why: string[] = [];
  if (!settings.enabled) why.push(t("The service is disabled in General."));
  if (!settings.allowChanges)
    why.push(t("Experimental VM changes are disabled."));
  if (!settings.stateDirectory)
    why.push(t("Select an operation state directory in Storage settings."));
  const cap = vm.capabilities[kind];
  if (!cap?.available)
    why.push(t(cap?.reason || "This host does not offer this edit."));
  return why;
}

function savedPanel(title: string) {
  const panel = el("section", "", "avm-card");
  panel.append(
    el("h3", t(title)),
    el("p", t("Saved changes take effect at the next full VM start.")),
  );
  return panel;
}

export function assignmentEditor(
  vm: VM, settings: Settings, kind: "Processor" | "Memory",
  observed: (vm: VM) => void, openTask: (id: string) => void,
) {
  const root = el("div");
  const feedback = el("div", "", "avm-adapter-result");
  const build = kind === "Memory" ? savedMemoryEditor : savedCPUEditor;
  let editor = build(vm, settings, submitted);
  root.append(editor, feedback);
  async function submitted(task: {id: string}) {
    if (!root.isConnected || !task.id) return;
    const moveFocus = editor.contains(document.activeElement);
    editor.inert = true;
    const note = el("span", t("Task submitted"));
    note.setAttribute("role", "status");
    note.tabIndex = -1;
    const link = button("Open task", () => openTask(task.id));
    feedback.replaceChildren(note, link);
    if (moveFocus) note.focus({preventScroll:true});
    // Only this editor waits for its own job. Other hardware drafts stay editable.
    const stop = readWhileOpen(note, async () => {
      try {
        const page: {jobs: Job[]} = await api("task-history", undefined, {vmId:vm.uuid, taskId:task.id});
        if (!note.isConnected) return;
        const job = page.jobs?.find(j => j.id === task.id && j.plan?.change.vmId === vm.uuid);
        if (!job) throw Error();
        note.textContent = [t(job.state), job.message ? t(job.message) : ""].filter(Boolean).join(" · ");
        if (["queued", "running", "verifying"].includes(job.state)) return;
        const inventory: VM[] = await api("vms");
        if (!note.isConnected) return;
        const current = inventory.find(item => item.uuid === vm.uuid);
        if (!current || current.error) {
          note.textContent = current?.error || t("This VM is no longer available.");
          stop();
          return;
        }
        observed(current);
        const next = build(current, settings, submitted);
        editor.replaceWith(next);
        editor = next;
        stop();
      } catch {
        if (note.isConnected) note.textContent = t("Status could not be verified. Check the task before trying again.");
      }
    }, 3000);
  }
  return root;
}

export function savedMemoryEditor(
  vm: VM,
  settings: Settings,
  done: (job: {id: string}) => Promise<void>,
) {
  const panel = savedPanel("Edit assigned memory");
  const initial = input(String(vm.saved.memoryKiB / 1024), "number");
  const maximum = input(String(vm.saved.maxMemoryKiB / 1024), "number");
  const limit = Math.min(
    vm.saved.hotplug?.limitKiB ? vm.saved.hotplug.limitKiB / 1024 : 2 ** 30,
    vm.hostMemoryMiB
      ? Math.max(vm.hostMemoryMiB, vm.saved.maxMemoryKiB / 1024)
      : 2 ** 30,
  );
  const blocked = conditions(vm, settings, "memory.assign");
  for (const control of [initial, maximum]) {
    control.min = "1";
    control.max = String(limit);
    control.step = "1";
    control.disabled = !!blocked.length;
  }
  panel.append(
    capacityField("Startup memory", initial, "MiB"),
    capacityField("Maximum memory", maximum, "MiB"),
    el(
      "p",
      t(
        "A lower startup target requires a working guest balloon driver. Use equal values for fixed memory.",
      ),
    ),
  );
  reviewed(
    panel,
    "Review memory change",
    "Save memory settings",
    () => ({
      kind: "memory.assign",
      vmId: vm.uuid,
      mode: "config",
      target: "",
      value: String(initial.valueAsNumber),
      extra: String(maximum.valueAsNumber),
    }),
    (p) => p.before.change,
    () => {
      if (blocked.length) return blocked;
      const start = initial.valueAsNumber,
        max = maximum.valueAsNumber;
      if (
        !Number.isSafeInteger(start) ||
        !Number.isSafeInteger(max) ||
        start < 1 ||
        max < start
      )
        return [
          t(
            "Enter whole MiB values with maximum memory at least equal to startup memory.",
          ),
        ];
      if (max > limit) return [t("Maximum allowed") + " · " + limit + " MiB"];
      if (
        start * 1024 === vm.saved.memoryKiB &&
        max * 1024 === vm.saved.maxMemoryKiB
      )
        return [t("No change to save.")];
      return [];
    },
    done,
  );
  return panel;
}

export function networkSourceEditor(
  vm: VM,
  mac: string,
  settings: Settings,
  openTask: (id: string) => void,
  rememberVM: (vm: VM) => void,
) {
  const panel = el("section", "", "avm-card");
  const choice = el("select"),
    mode = el("select"),
    vlan = input("", "number");
  const help = el("p", "", "avm-guidance"),
    active = vm.active?.nics?.find((n) => n.mac === mac),
    saved = vm.saved.nics?.find((n) => n.mac === mac);
  const sourceKey = (n: typeof saved) =>
    n ? (n.type || "") + ":" + (n.bridge || n.hostDevice || "") : "";
  const current = sourceKey(saved || active);
  const cap = vm.capabilities["nic.bridge"],
    reconnectCap = vm.capabilities["nic.reconnect"];
  const blocked = conditions(
    vm,
    settings,
    cap?.available
      ? "nic.bridge"
      : reconnectCap?.available
        ? "nic.reconnect"
        : "nic.source",
  );
  let inventory: Networks["interfaces"] = [],
    inventoryReason = "",
    generation = 0,
    modeTouched = false;
  vlan.min = "1";
  vlan.max = "4094";
  vlan.step = "1";
  const vlanField = field("Access VLAN (optional)", vlan);
  vlanField.append(
    el(
      "small",
      t("Leave empty to use the bridge default VLAN."),
      "avm-field-help",
    ),
  );
  const defaultTag = () => {
    const port = (mode.value === "live" ? active : saved || active)?.bridgePort;
    vlan.value = port?.vlan ? String(port.vlan) : "";
  };
  const modeNames: Record<string, string> = {
    config: "Save for next full stop/start",
    live: "Apply live",
    both: "Apply live and save",
  };
  function destination() {
    return inventory.find((n) => n.name === choice.value.split(":")[1]);
  }
  function scopeControls() {
    const to = destination(),
      bridgeLive = !!(
        vm.state === "running" &&
        cap?.available &&
        cap.modes?.includes("live") &&
        active?.bridgePort?.tap &&
        to?.bridge &&
        inventory.some((n) => n.bridge && n.name === active.bridge) &&
        inventory.some(
          (n) =>
            n.name === active.bridgePort?.tap && n.master === active.bridge,
        )
      );
    const reconnectLive = !!(
      vm.state === "running" &&
      reconnectCap?.available &&
      active?.reconnectable &&
      (to?.bridge || to?.direct) &&
      (active.type === "direct" || to?.direct)
    );
    const liveOK = bridgeLive || reconnectLive;
    const reconnectSaved = !!(
      reconnectLive &&
      saved?.reconnectable &&
      saved.address === active?.address &&
      saved.model === active?.model
    );
    const savedBridge = !!(
      cap?.available &&
      saved?.bridgePort &&
      !saved.bridgePort.tap &&
      to?.bridge
    );
    const savedOK = !!(
      savedBridge ||
      (saved &&
        !saved.sourceEditReason &&
        ["bridge", "direct"].includes(saved.type || "") &&
        vm.capabilities["nic.source"]?.available)
    );
    const old = mode.value;
    mode.replaceChildren();
    const modes = [
      ...(liveOK ? ["live"] : []),
      ...((bridgeLive && savedBridge) || reconnectSaved ? ["both"] : []),
      ...(savedOK ? ["config"] : []),
    ];
    for (const v of modes) {
      const opt = el("option", t(modeNames[v]));
      opt.value = v;
      mode.append(opt);
    }
    if (modeTouched && modes.includes(old)) mode.value = old;
    else if (modes.includes("both")) mode.value = "both";
    mode.disabled = modes.length < 2;
    vlanField.hidden = !(
      to?.accessVLAN && (mode.value !== "config" ? liveOK : savedBridge)
    );
    help.textContent = t(
      vm.state === "shut off"
        ? "The VM is stopped. Saved network settings apply at its next start."
        : reconnectLive && mode.value !== "config"
          ? "The VM keeps running. The adapter is briefly disconnected and reattached with the same MAC and PCI address. The guest must accept unplug and may need to renew its IP address."
          : bridgeLive
            ? "A live switch can briefly interrupt traffic. Live-only changes last until the VM stops."
            : active?.type === "direct" || to?.direct
              ? active?.reconnectReason ||
                "This adapter cannot be safely reconnected live. Prepare a supported hotplug port during a full stop/start."
              : !active
                ? "This adapter is absent from the running VM. A full stop and start is required."
                : "This connection cannot be switched live. Use a full VM stop and start for a supported saved change.",
    );

    if (liveOK && mode.value === "config")
      help.textContent +=
        " " + t("Saved changes take effect at the next full VM start.");
  }
  function change() {
    const [type, name] = choice.value.split(":");
    if (
      mode.value !== "config" &&
      active?.reconnectable &&
      (active.type === "direct" || type === "direct")
    )
      return {
        kind: "nic.reconnect",
        vmId: vm.uuid,
        mode: mode.value,
        target: mac,
        value: name || "",
        extra: "",
        networkType: type as "direct" | "bridge",
        accessVLAN: !vlanField.hidden ? Number(vlan.value) : 0,
      };
    const bridge = !!(
      cap?.available &&
      type === "bridge" &&
      (mode.value === "live" || (saved?.bridgePort && !saved.bridgePort.tap))
    );
    return {
      kind: bridge ? "nic.bridge" : "nic.source",
      vmId: vm.uuid,
      mode: mode.value || "config",
      target: mac,
      value: name || "",
      extra: bridge ? (!vlanField.hidden ? vlan.value : "") : type || "",
    };
  }
  function reasons() {
    if (blocked.length) return blocked;
    if (inventoryReason) return [inventoryReason];
    if (!mode.value)
      return [
        t(saved?.sourceEditReason || "This host does not offer this edit."),
      ];
    if (!destination()) return [t("Select an available destination network.")];
    const ch = change();
    if (
      !vlanField.hidden &&
      (vlan.validity.badInput ||
        (vlan.value &&
          (!/^[1-9][0-9]*$/.test(vlan.value) || Number(vlan.value) > 4094)))
    )
      return [t("Enter an access VLAN from 1 to 4094.")];
    const matches = (n: typeof saved) =>
      sourceKey(n) === choice.value &&
      (!["nic.bridge", "nic.reconnect"].includes(ch.kind) ||
        (n?.bridgePort?.vlan || 0) ===
          (ch.kind === "nic.reconnect" ? ch.accessVLAN : Number(ch.extra)));
    if (
      (ch.mode === "live" || matches(saved)) &&
      (ch.mode === "config" || matches(active))
    )
      return [t("No change to save.")];
    return [];
  }
  function reset() {
    const n = saved || active,
      option = el(
        "option",
        (n?.bridge || n?.hostDevice || n?.network || t("Absent")) +
          " · " +
          t(saved ? "Saved" : "Active"),
      );
    option.value = current;
    choice.replaceChildren(option);
    choice.disabled = true;
    inventory = [];
    scopeControls();
    defaultTag();
  }
  async function load() {
    const attempt = ++generation;
    reset();
    inventoryReason = t("Loading host interfaces.");
    choice.dispatchEvent(new Event("change", { bubbles: true }));
    try {
      const networks: Networks = await api("networks");
      if (attempt !== generation || !panel.isConnected) return;
      inventory = networks.interfaces || [];
      for (const n of inventory) {
        if (!n.bridge && !n.direct) continue;
        const key = (n.bridge ? "bridge" : "direct") + ":" + n.name;
        const label = networkLabel(n);
        if (key === current) {
          choice.options[0].textContent =
            label + " · " + t(saved ? "Saved" : "Active");
        } else {
          const o = el("option", label);
          o.value = key;
          choice.append(o);
        }
      }
      choice.disabled = choice.options.length < 2;
      inventoryReason =
        choice.disabled &&
        !destination()?.accessVLAN &&
        sourceKey(active) === current
          ? t("No other eligible host bridge or VLAN interface was found.")
          : "";
    } catch (e) {
      if (attempt === generation) inventoryReason = (e as Error).message;
    } finally {
      if (attempt === generation) {
        choice.dispatchEvent(new Event("change", { bubbles: true }));
      }
    }
  }
  choice.addEventListener("change", () => {
    scopeControls();
    defaultTag();
  });
  mode.addEventListener("change", () => {
    modeTouched = true;
    scopeControls();
    defaultTag();
  });
  reset();
  panel.append(
    el("h3", t("Edit network connection")),
    field("Destination network", choice),
    field("Apply network change", mode),
    vlanField,
    help,
  );
  if (!blocked.length) panel.append(button("Refresh network choices", load));
  reviewed(
    panel,
    "Review network change",
    () =>
      change().kind === "nic.reconnect"
        ? mode.value === "both"
          ? "Reconnect live network and save"
          : "Reconnect live network"
        : mode.value === "live"
          ? "Switch live network"
          : mode.value === "both"
            ? "Switch live network and save"
            : "Save network connection",
    change,
    (p) => p.before.change,
    reasons,
    async ({id}) => {
      if (!panel.isConnected || !id) return;
      const submitted = el("span", t("Task submitted"));
      submitted.setAttribute("role", "status");
      const task = button("View task", () => openTask(id));
      const feedback = el("div", "", "avm-adapter-result");
      feedback.append(submitted, task);
      panel.append(feedback);
      for (const control of panel.querySelectorAll("input,select,button")) {
        if (control !== task) (control as HTMLInputElement).disabled = true;
      }
      task.focus({preventScroll:true});
      let finished = false;
      readWhileOpen(feedback, async () => {
        if (finished) return;
        try {
          const response: {jobs: Job[]} = await api("task-history", undefined, {vmId: vm.uuid, taskId:id});
          const job = response.jobs?.find(j => j.id === id);
          if (!job || !feedback.isConnected) return;
          submitted.textContent = t(job.state) + (job.message ? " · " + t(job.message) : "");
          if (["queued", "running", "verifying"].includes(job.state)) return;
          const inventory: VM[] = await api("vms");
          if (!feedback.isConnected) return;
          const fresh = inventory.find(item => item.uuid === vm.uuid);
          if (!fresh) { submitted.textContent = t("This VM is no longer available."); return; }
          rememberVM(fresh);
          stop();
          // Keep the task link and keyboard focus in place when the editor updates.
          const restoreFocus = document.activeElement === task;
          const updated = networkSourceEditor(fresh, mac, settings, openTask, rememberVM);
          const result = el("div", "", "avm-adapter-result");
          result.append(submitted, task);
          updated.append(result);
          panel.replaceWith(updated);
          if (restoreFocus) task.focus({preventScroll:true});
        } catch { submitted.textContent = t("Status could not be verified. Check the task before trying again."); }
      }, 2500);
    },
  );
  if (!blocked.length) void load();
  return panel;
}

export function savedCPUEditor(
  vm: VM,
  settings: Settings,
  done: (job: {id: string}) => Promise<void>,
) {
  const panel = savedPanel("Edit assigned processors");
  const count = input(String(vm.saved.vcpus), "number");
  const blocked = conditions(vm, settings, "cpu.assign");
  count.disabled = !!blocked.length;
  count.min = "1";
  count.max = "256";
  count.step = "1";
  panel.append(field("Assigned vCPUs", count));
  reviewed(
    panel,
    "Review processor change",
    "Save processor settings",
    () => ({
      kind: "cpu.assign",
      vmId: vm.uuid,
      mode: "config",
      target: "",
      value: String(count.valueAsNumber),
    }),
    (p) => p.before.change,
    () => {
      if (blocked.length) return blocked;
      const n = count.valueAsNumber,
        top = vm.saved.topology;
      if (!Number.isInteger(n) || n < 1 || n > 256)
        return [t("Choose a vCPU count from 1 to 256.")];
      if (n === vm.saved.vcpus) return [t("No change to save.")];
      if (vm.saved.vcpuPins?.some((p) => p.id >= n))
        return [
          t(
            "A removed vCPU still has a pinning assignment. Edit its mapping in Unraid.",
          ),
        ];
      if (
        top &&
        n %
          (top.sockets *
            (top.dies || 1) *
            (top.clusters || 1) *
            top.threads) !==
          0
      )
        return [
          t("The new vCPU count must fit the existing sockets and threads."),
        ];
      return [];
    },
    done,
  );
  return panel;
}
