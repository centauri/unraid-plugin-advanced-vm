// SPDX-License-Identifier: GPL-2.0-only
import { api } from "./api";
import { t } from "./i18n";
import { el, button, field, input, select } from "./dom";
import { operationNames } from "./operations";
import type { VM, Definition, NIC, Networks, Change, Plan } from "./types";

export function networkLabel(n: Networks["interfaces"][number]) {
  return (
    n.name +
    " · " +
    (n.vlan
      ? "VLAN" + " " + n.vlan + " · " + n.parent
      : t(n.bridge ? "Bridge" : "Direct interface"))
  );
}

export function networkEditor(
  vm: VM,
  device: string | undefined,
  enabled: boolean,
  run: (f: () => Promise<void>) => Promise<void>,
  submitted: () => Promise<void>,
) {
  const card = el("section", "", "avm-card");
  const attach = device === undefined;
  const k = attach ? "nic.attach" : "nic.detach";
  const title = t(operationNames[k]);
  card.setAttribute("aria-label", title);
  card.append(el("h3", title));
  const controls = el("div");
  card.append(controls);
  let generation = 0;
  let networks: Networks | undefined;
  let inventoryGeneration = 0,
    inventoryError = "";
  const cap = vm.capabilities[k];
  const active = vm.active?.nics?.find((n) => n.mac === device),
    saved = vm.saved.nics?.find((n) => n.mac === device);
  const liveRemoval = vm.state === "running" && !!active?.detachable;
  const removalSource = (n?: NIC) =>
    n?.type === "direct" ? n.hostDevice || "" : n?.bridge || "";
  const sameAdapter = !!(
    active &&
    saved &&
    active.address === saved.address &&
    active.type === saved.type &&
    active.model === saved.model &&
    removalSource(active) === removalSource(saved) &&
    (active.bridgePort?.vlan || 0) === (saved.bridgePort?.vlan || 0)
  );
  function removalMode(m: string) {
    if (m === "config") return !!saved?.detachable;
    if (m === "live") return liveRemoval;
    return m === "both" && liveRemoval && saved?.detachable && sameAdapter;
  }
  const liveSlots = vm.active?.nicSlots || [],
    savedSlots = vm.saved.nicSlots || [];
  const slotsFor = (m: string) =>
    m === "config"
      ? savedSlots
      : m === "both"
        ? liveSlots.filter((s) => savedSlots.includes(s))
        : liveSlots;
  const modes = (cap?.available ? cap.modes || [] : []).filter((m) =>
    attach
      ? slotsFor(m).length > 0 && (m === "config" || vm.state === "running")
      : removalMode(m),
  );
  const mode = select(modes),
    mac = input(),
    bridge = select([]),
    slot = select([]);
  const modeLabels: Record<string, string> = {
    live: "Apply live",
    both: "Apply live and save",
    config: "Save for next full stop/start",
  };
  if (attach && modes.includes("both")) mode.value = "both";
  if (!attach) {
    modeLabels.live = "Remove from the running VM only";
    modeLabels.both = "Remove live and from the saved configuration";
    modeLabels.config = "Remove from the saved configuration";
    if (modes.includes("config")) mode.value = "config";
    mode.disabled = modes.length < 2;
  }
  for (const o of mode.options) o.textContent = t(modeLabels[o.value]);
  mac.required = true;
  mac.pattern = "[0-9a-f]{2}(:[0-9a-f]{2}){5}";
  mac.maxLength = 17;
  const vlan = input("", "number");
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
  const connected = el("input");
  connected.type = "checkbox";
  connected.checked = true;
  const connection = el("p"),
    impact = el("p", "", "avm-guidance avm-blocked");
  const hint = el("p"),
    preview = el("div", "", "avm-preview");
  preview.setAttribute("aria-live", "polite");
  hint.setAttribute("aria-live", "polite");
  const review = button("Review adapter change", () =>
    run(async () => {
      if (!enabled || review.disabled || (attach && !mac.reportValidity()))
        return;
      invalidate();
      const version = generation;
      const n = selectedNIC();
      const change: Change = {
        vmId: vm.uuid,
        kind: k,
        mode: mode.value,
        target: device ?? mac.value,
        value: attach ? bridge.value : removalSource(n),
        extra: attach ? slot.value : n?.address || "",
        ...(!attach && n
          ? {
              networkType:
                n.type === "direct" ? ("direct" as const) : ("bridge" as const),
              ...(n.bridgePort?.vlan ? { accessVLAN: n.bridgePort.vlan } : {}),
            }
          : {}),
        ...(attach
          ? {
              linkState: connected.checked
                ? ("up" as const)
                : ("down" as const),
            }
          : {}),
        ...(attach && destination()?.direct && !destination()?.bridge
          ? { networkType: "direct" as const }
          : {}),
        ...(attach && !vlanField.hidden && vlan.value
          ? { accessVLAN: vlan.valueAsNumber }
          : {}),
      };
      const plan: Plan = await api("", { action: "plan", change });
      if (version !== generation || !card.isConnected) return;
      if (
        !plan.id ||
        !plan.change ||
        !plan.beforeScopes ||
        (!attach &&
          (change.mode === "both" ? ["live", "config"] : [change.mode]).some(
            (scope) => plan.beforeScopes[scope]?.value !== "present",
          )) ||
        !Number.isFinite(Date.parse(plan.expires)) ||
        (plan.change.networkType || "bridge") !==
          (change.networkType || "bridge") ||
        (plan.change.accessVLAN || 0) !== (change.accessVLAN || 0) ||
        Object.entries(change).some(
          ([key, v]) => (plan.change as any)[key] !== v,
        )
      )
        throw Error(
          t("The reviewed response does not match the requested change."),
        );
      preview.append(el("h4", t("Reviewed change")));
      const table = el("table", "", "avm-table");
      const rows = [
        ["Virtual machine", vm.name],
        ["Operation", t(operationNames[k])],
        ["MAC address", change.target],
        [
          attach ? "Destination network" : "Connected network",
          attach ? networkLabel(destination()!) : removalNetwork(n),
        ],
        ["Guest PCI address", change.extra!],
        ["Apply mode", t(modeLabels[change.mode])],
      ];
      if (change.accessVLAN)
        rows.push(["Access VLAN", String(change.accessVLAN)]);
      if (attach)
        rows.push(["Link state", t(connected.checked ? "up" : "down")]);
      for (const [name, value] of rows) {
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
          attach
            ? t(
                connected.checked
                  ? "Connect the adapter when it is added. The guest needs the network driver and IP configuration for this network."
                  : "The adapter is added with its link disconnected. Connect it when the guest is ready.",
              )
            : t(
                "Removing this adapter can interrupt guest connectivity. Live removal requires guest cooperation.",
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
        "Apply reviewed adapter change",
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
              await api("", {
                action: "submit",
                planId: plan.id,
                key: plan.id,
              });
              await submitted();
            } finally {
              apply.disabled = false;
            }
          }),
        "avm-primary",
      );
      preview.append(apply);
    }),
  );
  if (!attach) controls.append(connection, field("Adapter apply mode", mode));
  if (attach) {
    function generateMAC() {
      const bytes = crypto.getRandomValues(new Uint8Array(6));
      bytes[0] = 2;
      mac.value = Array.from(bytes, (b) =>
        b.toString(16).padStart(2, "0"),
      ).join(":");
      invalidate();
      choose();
    }
    generateMAC();
    const generate = button("Generate MAC address", generateMAC);
    generate.disabled = !enabled;
    controls.append(
      field("Destination network", bridge),
      vlanField,
      field("Adapter apply mode", mode),
      hint,
      field("MAC address", mac),
      generate,
      field("Guest PCI address", slot),
      button("Refresh network choices", load),
      field("Connect adapter", connected),
      el(
        "p",
        t(
          "Connect the adapter when it is added. The guest needs the network driver and IP configuration for this network.",
        ),
      ),
    );
  } else {
    controls.append(hint, impact);
    if (active?.type === "direct" || saved?.type === "direct") {
      // A missing host VLAN must not prevent removing its saved VM adapter.
      void api("networks")
        .then((result: Networks) => {
          if (card.isConnected) {
            networks = result;
            choose();
          }
        })
        .catch(() => {
          /* The XML source remains visible. */
        });
    }
  }
  if (!enabled)
    controls.append(el("p", t("VM changes are disabled in Settings")));
  controls.append(review, preview);
  connected.addEventListener("change", () => {
    invalidate();
    choose();
  });
  function invalidate() {
    generation++;
    preview.replaceChildren();
  }
  function definition(): Definition | undefined {
    return mode.value === "config" ? vm.saved : vm.active;
  }
  function selectedNIC(): NIC | undefined {
    return definition()?.nics?.find((n) => n.mac === device);
  }
  function options(s: HTMLSelectElement, values: string[]) {
    const previous = s.value;
    s.replaceChildren(
      ...values.map((v) => {
        const o = el("option", v);
        o.value = v;
        return o;
      }),
    );
    if (values.includes(previous)) s.value = previous;
  }
  function destination() {
    return networks?.interfaces?.find((n) => n.name === bridge.value);
  }
  async function load() {
    invalidate();
    const request = ++inventoryGeneration,
      old = bridge.value;
    networks = undefined;
    inventoryError = "";
    bridge.replaceChildren();
    choose();
    try {
      const result: Networks = await api("networks");
      if (request !== inventoryGeneration || !card.isConnected) return;
      networks = result;
      const available = (result.interfaces || []).filter(
        (n) => n.bridge || n.direct,
      );
      options(bridge, ["", ...available.map((n) => n.name)]);
      bridge.options[0].textContent = t("Select a destination network");
      for (const [i, n] of available.entries())
        bridge.options[i + 1].textContent = networkLabel(n);
      if (available.some((n) => n.name === old)) bridge.value = old;
    } catch (error) {
      if (request !== inventoryGeneration || !card.isConnected) return;
      inventoryError = t(
        "Host networks could not be loaded. Refresh network choices to retry.",
      );
    }
    choose();
  }
  function attachmentProblem(): string {
    if (inventoryError) return inventoryError;
    if (!networks) return t("Loading host interfaces.");
    if (bridge.options.length <= 1)
      return t("No eligible bridge or direct interface is available.");
    if (!modes.length)
      return t(
        vm.active?.nicTopologyReason ||
          vm.saved.nicTopologyReason ||
          cap?.reason ||
          "A supported PCI topology and a free prepared slot are required",
      );
    if (!destination()) return t("Select an available destination network.");
    if (
      !vlanField.hidden &&
      (vlan.validity.badInput ||
        (vlan.value &&
          (!/^[1-9][0-9]*$/.test(vlan.value) || vlan.valueAsNumber > 4094)))
    )
      return t("Enter an access VLAN from 1 to 4094.");
    if (
      !mac.validity.valid ||
      (parseInt(mac.value.slice(0, 2), 16) & 1) !== 0 ||
      mac.value === "00:00:00:00:00:00"
    )
      return t("Enter a valid unicast MAC address or generate one.");
    return "";
  }
  function availabilityHint(): string {
    if (!modes.length)
      return t(
        "Prepare a free guest PCI slot in Unraid before adding an adapter.",
      );
    if (vm.state === "shut off")
      return t(
        "The VM is stopped. The new adapter will be available at its next start.",
      );
    if (modes.some((m) => m !== "config"))
      return t(
        "This VM has a prepared slot for live attachment. The guest needs a VirtIO network driver.",
      );
    return t(
      "Live attachment requires a free prepared PCI slot. Saved changes take effect after a full stop and start.",
    );
  }
  function removalNetwork(n?: NIC) {
    const name = removalSource(n),
      host = networks?.interfaces?.find((item) => item.name === name);
    if (n?.type === "direct" && host?.direct) return networkLabel(host);
    if (n?.bridgePort?.vlan) return name + " · VLAN " + n.bridgePort.vlan;
    return name || n?.network || t("Unavailable");
  }
  function removalGuidance() {
    if (!modes.length)
      return t(
        active?.detachReason ||
          saved?.detachReason ||
          cap?.reason ||
          "Select a removable network adapter.",
      );
    if (vm.state === "shut off")
      return t(
        "The VM is stopped. The adapter will be absent at its next start.",
      );
    const lines: string[] = [];
    if (modes.includes("live"))
      lines.push(
        t("Live removal is available if the guest accepts PCI unplug."),
      );
    else if (!active)
      lines.push(t("This adapter is only in the saved configuration."));
    else
      lines.push(
        t(
          active.detachReason ||
            "Live removal is unavailable for this adapter.",
        ),
      );
    if (mode.value === "live")
      lines.push(
        t(
          saved
            ? "The saved adapter returns at the next full start."
            : "This adapter is only in the running VM.",
        ),
      );
    if (mode.value === "both")
      lines.push(
        t(
          "The guest loses this connection now and the adapter stays removed at future starts.",
        ),
      );
    if (mode.value === "config" && active)
      lines.push(
        t("The running VM keeps its connection until a full stop and start."),
      );
    if (active?.detachable && saved?.detachable && !sameAdapter)
      lines.push(
        t(
          "The active and saved adapters differ. Review each configuration separately.",
        ),
      );
    return lines.join(" ");
  }
  function choose() {
    const slots = slotsFor(mode.value);
    options(slot, slots);
    if (attach) {
      const to = destination();
      vlanField.hidden = !to?.accessVLAN || !to.bridge;
      const reason = attachmentProblem(),
        guidance = availabilityHint();
      const nextStart =
        mode.value === "config" &&
        vm.state === "running" &&
        (modes.includes("live") || modes.includes("both"))
          ? t("Saved changes take effect at the next full VM start.")
          : "";
      hint.textContent = [guidance, nextStart, reason]
        .filter(Boolean)
        .join(" ");
      hint.className = "avm-guidance" + (reason ? " avm-blocked" : "");
      bridge.disabled = !networks || bridge.options.length <= 1;
      mode.disabled = modes.length < 2;
      slot.disabled = !enabled || !slots.length;
      mac.disabled = !enabled;
      vlan.disabled = !enabled;
      review.disabled = !enabled || !!reason || !to || !mac.validity.valid;
      return;
    }
    const n = selectedNIC() || active || saved;
    connection.textContent = t("Connected network") + " · " + removalNetwork(n);
    hint.textContent = removalGuidance();
    hint.className = modes.length ? "avm-guidance" : "avm-guidance avm-blocked";
    const lastLive = mode.value !== "config" && vm.active?.nics?.length === 1;
    const lastSaved = mode.value !== "live" && vm.saved.nics?.length === 1;
    impact.hidden = !mode.value;
    impact.textContent = t(
      lastLive || lastSaved
        ? "This is the last network adapter in a selected configuration. Removing it can disconnect the guest."
        : "Removing this adapter can interrupt guest connectivity. Live removal requires guest cooperation.",
    );
    review.disabled = !enabled || !mode.value;
  }
  mode.onchange = () => {
    invalidate();
    choose();
  };
  for (const control of [mac, vlan, slot, bridge]) {
    const changed = () => {
      invalidate();
      if (control === bridge) vlan.value = "";
      choose();
    };
    control.oninput = changed;
    control.onchange = changed;
  }
  if (attach) {
    if (modes.includes("both")) mode.value = "both";
    void load();
  }
  choose();
  return card;
}
