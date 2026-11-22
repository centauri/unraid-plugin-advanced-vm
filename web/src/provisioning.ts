// SPDX-License-Identifier: GPL-2.0-only
import { api } from "./api";
import { button, el, field, input } from "./dom";
import { t } from "./i18n";
import type { Change, Plan, VM, Settings } from "./types";

export function reviewed(
  panel: HTMLElement,
  title: string,
  confirm: string | (() => string),
  build: () => Change,
  describe: (p: Plan) => string,
  allowed: boolean | (() => string[]),
  done: (job: {id:string}) => Promise<void>,
) {
  const status = el("p"),
    actions = el("div");
  status.setAttribute("aria-live", "polite");
  let generation = 0;
  const reset = () => {
    generation++;
    actions.replaceChildren();
    status.textContent = "";
  };
  let pending = false;
  const guidance = el("div", "", "avm-guidance avm-blocked");
  guidance.setAttribute("aria-live", "polite");
  function update() {
    const reasons = typeof allowed === "function" ? allowed() : [];
    guidance.replaceChildren(...reasons.map((text) => el("p", text)));
    review.disabled = pending || allowed === false || reasons.length > 0;
  }
  const edit = () => {
    reset();
    update();
  };
  panel.addEventListener("input", edit);
  panel.addEventListener("change", edit);
  const review = button(title, async () => {
    update();
    if (review.disabled || !panel.isConnected) return;
    reset();
    const current = generation;
    pending = true;
    review.disabled = true;
    try {
      const ch = build();
      const p: Plan = await api("", { action: "plan", change: ch });
      if (current !== generation || !panel.isConnected) return;
      if (
        !p.id ||
        !Number.isFinite(Date.parse(p.expires)) ||
        p.change.kind !== ch.kind ||
        p.change.vmId !== ch.vmId ||
        p.change.mode !== ch.mode ||
        (p.change.target || "") !== (ch.target || "") ||
        (p.change.value || "") !== (ch.value || "") ||
        (p.change.extra || "") !== (ch.extra || "") ||
        (p.change.format || "") !== (ch.format || "") || (p.change.capacityMiB || 0) !== (ch.capacityMiB || 0)
      )
        throw Error(t("Review does not match this operation."));
      status.textContent = describe(p);
      const submit = button(
        typeof confirm === "function" ? confirm() : confirm,
        async () => {
          submit.disabled = true;
          try {
            if (
              !panel.isConnected ||
              current !== generation ||
              Date.now() >= Date.parse(p.expires)
            )
              throw Error(t("Review expired. Load a new review."));
            const job=await api("", { action: "submit", planId: p.id, key: p.id });
            await done(job);
          } catch (e) {
            status.textContent = t((e as Error).message);
            submit.disabled = false;
          }
        },
      );
      actions.append(submit);
    } catch (e) {
      if (current === generation) status.textContent = t((e as Error).message);
    } finally {
      pending = false;
      update();
    }
  });
  update();
  if (typeof allowed === "function") panel.append(guidance);
  panel.append(review, status, actions);
}

export function startupEditor(
  vm: VM,
  all: VM[],
  s: Settings,
  save: (s: Settings) => Promise<void>,
  done: () => Promise<void>,
  blocker: string,
) {
  const panel = el("section", "", "avm-card"),
    rules = s.startupRules || {},
    rule = rules[vm.uuid],
    active = input("", "checkbox"),
    automatic = input("", "checkbox"),
    kind = el("select"),
    address = input(rule?.address || ""),
    timeout = input(String(rule?.timeout || 60), "number"),
    feedback = el("p");
  active.checked = !!rule;
  automatic.checked = !!rule?.onArrayStart;
  timeout.min = "1";
  timeout.max = "300";
  for (const [v, label] of [
    ["running", "Running state"],
    ["agent", "Guest agent"],
    ["tcp", "TCP port"],
    ["http", "HTTP success response"],
  ]) {
    const opt = el("option", t(label));
    opt.value = v;
    opt.selected = v === (rule?.ready || "running");
    kind.append(opt);
  }
  panel.append(
    el("h3", t("Startup dependencies")),
    el(
      "p",
      t(
        "Disable native autostart on each managed VM. An array start runs once. A service restart does not restart guests.",
      ),
    ),
    field("Manage startup for this VM", active),
    field("Start this VM when the array starts", automatic),
    field("Readiness check", kind),
    field("Guest address", address),
    field("Readiness timeout in seconds", timeout),
  );
  const guidance = el("div");
  guidance.setAttribute("aria-live", "polite");
  const ownership = el(
    "p",
    t("Native autostart") +
      " · " +
      t(
        vm.nativeAutostart === undefined
          ? "unavailable"
          : vm.nativeAutostart
            ? "Enabled"
            : "Disabled",
      ),
  );
  panel.insertBefore(ownership, panel.children[2]);
  panel.insertBefore(guidance, ownership.nextSibling);
  const guidanceState = () => {
    guidance.replaceChildren();
    if (vm.nativeAutostart)
      guidance.append(
        el(
          "p",
          t(
            "Disable native autostart in VM Manager before using plugin startup.",
          ),
          "avm-guidance avm-blocked",
        ),
      );
    else if (blocker)
      guidance.append(el("p", blocker, "avm-guidance avm-blocked"));
    if (!s.enabled || !s.allowChanges || !s.stateDirectory)
      guidance.append(
        el(
          "p",
          t(
            !s.stateDirectory
              ? "Select an operation state directory in Storage settings."
              : "Enable the service and VM changes in Settings to run startup.",
          ),
          "avm-guidance avm-blocked",
        ),
      );
    if (!rule) guidance.append(el("p", t("No startup policy configured")));
    automatic.disabled = kind.disabled = timeout.disabled = !active.checked;
    addressState();
  };
  const help = el("small", "", "avm-field-help");
  kind.parentElement?.append(help);
  const meanings: Record<string,string> = {
    running: "The hypervisor reports that the VM is running.",
    agent: "The guest agent responds inside the operating system.",
    tcp: "The guest accepts a connection on the selected port.",
    http: "The guest URL returns HTTP 2xx. Use a health endpoint that checks the application and its dependencies."
  };
  const addressState = () => {
    help.textContent = t(meanings[kind.value]);
    address.disabled = !active.checked || !["tcp", "http"].includes(kind.value);
    address.placeholder =
      kind.value === "tcp" ? "192.0.2.10:443" : "https://192.0.2.10/health";
  };
  kind.onchange = addressState;
  guidanceState();
  const deps = el("fieldset");
  deps.append(el("legend", t("Start after these managed VMs")));
  const checks = new Map<string, HTMLInputElement>();
  for (const [id] of Object.entries(rules)) {
    if (id === vm.uuid) continue;
    const n = input("", "checkbox"),
      name = all.find((v) => v.uuid === id)?.name || id;
    n.checked = rule?.after?.includes(id) || false;
    // An existing edge stays removable even if an old policy is inconsistent.
    const queue = [id],
      visited = new Set<string>();
    while (queue.length) {
      const parent = queue.pop()!;
      if (visited.has(parent)) continue;
      visited.add(parent);
      queue.push(...(rules[parent]?.after || []));
    }
    const cycle = !n.checked && visited.has(vm.uuid);
    n.disabled = cycle;
    const l = el("label");
    l.append(n, document.createTextNode(name));
    if (cycle)
      l.append(
        el(
          "small",
          t("This VM already depends on the selected VM."),
          "avm-field-help",
        ),
      );
    deps.append(l);
    checks.set(id, n);
  }
  deps.disabled = !active.checked;
  if (!checks.size)
    deps.append(
      el(
        "p",
        t(
          "A prerequisite needs its own startup policy before you can select it here.",
        ),
      ),
    );
  active.onchange = () => {
    guidanceState();
    deps.disabled = !active.checked;
  };
  panel.append(deps);
  feedback.setAttribute("aria-live", "polite");
  panel.append(
    button("Save startup policy", async () => {
      try {
        if (!panel.isConnected) return;
        if (active.checked && vm.nativeAutostart)
          throw Error(
            t(
              "Disable native autostart in VM Manager before using plugin startup.",
            ),
          );
        if (active.checked && !timeout.reportValidity()) return;
        if (!active.checked) {
          const dependents = Object.entries(rules)
            .filter(([, r]) => r.after?.includes(vm.uuid))
            .map(([id]) => all.find((v) => v.uuid === id)?.name || id);
          if (dependents.length)
            throw Error(
              t("Remove this prerequisite from its dependents first.") +
                " " +
                dependents.join(", "),
            );
        }
        const next = structuredClone(s);
        next.startupRules = { ...rules };
        if (!active.checked) delete next.startupRules[vm.uuid];
        else
          next.startupRules[vm.uuid] = {
            after: [...checks].filter(([, n]) => n.checked).map(([id]) => id),
            ready: kind.value,
            address: address.disabled ? "" : address.value,
            timeout: Number(timeout.value),
            onArrayStart: automatic.checked,
          };
        await save(next);
      } catch (e) {
        feedback.textContent = (e as Error).message;
      }
    }),
    feedback,
  );
  if (rule) {
    const run = el("section");
    panel.append(run);
    panel.addEventListener("input", () => {
      run.replaceChildren(
        el(
          "p",
          t("Save the edited startup policy before reviewing the order."),
        ),
      );
    });
    reviewed(
      run,
      "Review dependency startup",
      "Start reviewed VMs",
      () => ({
        kind: "startup.start",
        mode: "dependencies",
        vmId: vm.uuid,
        target: "",
        value: "",
      }),
      (p) => {
        if (!p.before?.order)
          throw Error(t("Review does not match this operation."));
        return p.before.order
          .split(",")
          .map((id) => p.before["name-" + id] || id)
          .join(" → ");
      },
      s.enabled && s.allowChanges && !!s.stateDirectory && !blocker,
      done,
    );
  }
  return panel;
}
