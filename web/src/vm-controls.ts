// SPDX-License-Identifier: GPL-2.0-only
import { el, field, input } from "./dom";
import { reviewed } from "./provisioning";
import { t, boot } from "./i18n";
import type { VM, Settings } from "./types";

document.addEventListener("pointerdown",event=>{
  for(const menu of document.querySelectorAll<HTMLDetailsElement>(".avm-power-menu[open],.avm-console-menu[open]")){
    if(event.target instanceof Node && !menu.contains(event.target))menu.open=false;
  }
});

function controlReasons(s: Settings) {
  if (!s.enabled) return [t("Enable the service in General settings.")];
  if (!s.allowChanges)
    return [t("Enable experimental VM changes in Settings.")];
  if (!s.stateDirectory)
    return [t("Select an operation state directory in Storage settings.")];
  return [];
}
const power: Record<string, [string, string, string, string][]> = {
  "shut off": [
    ["vm.start", "Start VM", "Confirm start", "Start this virtual machine?"],
  ],
  running: [
    [
      "vm.shutdown",
      "Shut down",
      "Confirm shutdown",
      "Ask the guest to shut down gracefully?",
    ],
    [
      "vm.restart",
      "Restart VM",
      "Confirm restart",
      "Shut down the guest gracefully and start it again?",
    ],
    [
      "vm.pause",
      "Pause",
      "Confirm pause",
      "Pause guest execution and keep memory allocated?",
    ],
  ],
  paused: [
    ["vm.resume", "Resume", "Confirm resume", "Resume guest execution?"],
  ],
};
export function powerControls(
  vm: VM,
  s: Settings,
  done: (job: { id: string }) => Promise<void>,
) {
  const root = el("div", "", "avm-power-controls");
  const choices = power[vm.state] || [];
  if (vm.error || !choices.length) return root;
  const blocked = controlReasons(s);
  const menu=el("details","","avm-power-menu"),trigger=el("summary",t("Power")),options=el("div","","avm-console-options");
  menu.append(trigger,options);root.append(menu);
  menu.addEventListener("keydown",e=>{if(e.key==="Escape"){menu.open=false;trigger.focus();}});
  menu.addEventListener("focusout",e=>{if(e.relatedTarget instanceof Node && !menu.contains(e.relatedTarget))menu.open=false;});
  for (const [kind, label, confirm, question] of choices) {
    const box = el("div");
    const dependencies = kind === "vm.start" && !!s.startupRules?.[vm.uuid];
    reviewed(
      box,
      label,
      confirm,
      () => ({
        kind: dependencies ? "startup.start" : kind,
        vmId: vm.uuid,
        mode: dependencies ? "dependencies" : "power",
        target: "",
        value: "",
      }),
      (p) =>
        dependencies
          ? t("Start with dependencies") + " · " + p.before.order
          : vm.name + " · " + t(question),
      !blocked.length,
      done,
    );
    options.append(box);
  }
  if (blocked.length) options.append(el("small", blocked.join(" ")));
  return root;
}
export function identityEditor(
  vm: VM,
  s: Settings,
  done: (job: { id: string }) => Promise<void>,
) {
  const fold = el("details");
  fold.append(el("summary", t("Edit VM information")));
  for (const [kind, label, value] of [
    ["vm.title", "Display title", vm.title || ""],
    ["vm.description", "VM description", vm.description || ""],
  ]) {
    const area = el("div", "", "avm-edit-info");
    const control = kind === "vm.title" ? input(value) : el("textarea");
    control.value = value;
    if (control instanceof HTMLTextAreaElement) control.rows = 3;
    control.maxLength = kind === "vm.title" ? 128 : 2048;
    area.append(field(label, control));
    reviewed(
      area,
      "Review change",
      "Save",
      () => ({
        kind,
        vmId: vm.uuid,
        mode: "config",
        target: "",
        value: control.value,
      }),
      (p) =>
        t("Saved value") +
        " · " +
        (p.before.from || "—") +
        " → " +
        (p.before.to || "—"),
      () => {
        const blocked = controlReasons(s);
        return blocked.length
          ? blocked
          : control.value === value
            ? [t("No change to save.")]
            : [];
      },
      done,
    );
    fold.append(area);
  }
  const block = el("div", "", "avm-edit-info"),
    native = el("input");
  native.type = "checkbox";
  native.checked = !!vm.nativeAutostart;
  block.append(field("Start automatically with Unraid", native));
  reviewed(
    block,
    "Review autostart",
    "Save autostart",
    () => ({
      kind: "vm.autostart",
      vmId: vm.uuid,
      mode: "config",
      target: "",
      value: String(native.checked),
    }),
    () =>
      t(
        native.checked
          ? "Start this VM when Unraid starts its VMs."
          : "Unraid will leave this VM stopped at startup.",
      ),
    () => {
      const blocked = controlReasons(s);
      if (vm.nativeAutostart === undefined)
        return [...blocked, t("Native autostart state is unavailable.")];
      const owned = Object.entries(s.startupRules || {}).some(
        ([id, rule]) => id === vm.uuid || rule.after.includes(vm.uuid),
      );
      if (native.checked && owned)
        return [...blocked, t("Startup dependencies already manage this VM.")];
      if (native.checked === vm.nativeAutostart)
        return [...blocked, t("No change to save.")];
      return blocked;
    },
    done,
  );
  fold.append(block);
  return fold;
}

const viewerLink = (vm: VM, view: string) =>
  "/plugins/unraid-advanced-vm/api.php?" +
  new URLSearchParams({ resource: "console", vmId: vm.uuid, view });
export function consoleMenu(vm: VM, inline: () => void) {
  const menu = el("details", "", "avm-console-menu"),
    trigger = el("summary", t("Console"));
  const options = el("div", "", "avm-console-options");
  menu.append(trigger, options);
  const pref = boot.consoles || { browser: true, remote: false, rdp: false };
  const display = vm.active?.consoleProtocol?.toUpperCase(),
    remote = vm.active?.remoteProtocol?.toUpperCase() || display;
  const note = el("p", "", "avm-error");
  note.setAttribute("role", "status");
  let downloading = false;
  function link(label: string, view: string, download = false) {
    const a = el("a", label);
    a.href = viewerLink(vm, view);
    a.rel = "noopener noreferrer";
    if (download) {
      a.download = "";
      a.addEventListener("click", async (event) => {
        event.preventDefault();
        if (downloading) return;
        downloading = true;
        note.textContent = "";
        try {
          const response = await fetch(a.href, {
            credentials: "same-origin",
            cache: "no-store",
          });
          if (
            !response.ok ||
            response.headers.get("content-type")?.split(";")[0] !==
              "application/octet-stream"
          ) {
            const body = await response.json().catch(() => ({}));
            throw Error(
              body.error || t("The console connection file is unavailable."),
            );
          }
          if (!menu.isConnected) return;
          const url = URL.createObjectURL(await response.blob());
          const file = el("a");
          file.href = url;
          file.download = vm.uuid + (view === "rdp" ? ".rdp" : ".vv");
          file.click();
          setTimeout(() => URL.revokeObjectURL(url), 1000);
          menu.open = false;
        } catch (error) {
          note.textContent = t((error as Error).message);
        } finally {
          downloading = false;
        }
      });
    } else {
      a.target = "_blank";
      a.addEventListener("click", () => (menu.open = false));
    }
    options.append(a);
  }
  if (vm.state === "running") {
    if (display && pref.browser) {
      const open = el("button", display + " · " + t("In this page"));
      open.type = "button";
      open.onclick = () => {
        menu.open = false;
        inline();
      };
      options.append(open);
      link(display + " · " + t("New window"), "browser");
    }
    if (remote && pref.remote)
      link(t("Remote Viewer") + " (" + remote + ")", "remote", true);
    if (pref.rdp) link(t("Remote Desktop (RDP)"), "rdp", true);
    if (vm.hasWebUI) link(t("Guest WebUI"), "webui");
  }
  if (!options.childElementCount)
    options.append(
      el(
        "p",
        t(
          vm.state === "running"
            ? "No console viewer is configured for this VM."
            : "Start or resume the VM to open a console.",
        ),
      ),
    );
  options.append(note);
  menu.addEventListener("keydown", (e) => {
    if (e.key === "Escape") {
      menu.open = false;
      trigger.focus();
    }
  });
  menu.addEventListener("focusout", (e) => {
    if (e.relatedTarget instanceof Node && !menu.contains(e.relatedTarget))
      menu.open = false;
  });
  return menu;
}
export function inlineConsole(vm: VM, close: () => void) {
  const section = el("section", "", "avm-inline-console"),
    header = el("div", "", "avm-toolbar");
  const type = vm.active?.consoleProtocol?.toUpperCase() || "";
  header.append(el("h3", type + " · " + vm.name));
  const external = el("a", t("Open in new window"));
  external.href = viewerLink(vm, "browser");
  external.target = "_blank";
  external.rel = "noopener noreferrer";
  const dismiss = el("button", t("Close console"));
  dismiss.type = "button";
  dismiss.onclick = close;
  header.append(external, dismiss);
  const frame = el("iframe");
  frame.title = vm.name + " · " + type;
  frame.allowFullscreen = true;
  frame.src = viewerLink(vm, "browser");
  section.append(header, frame);
  return section;
}
