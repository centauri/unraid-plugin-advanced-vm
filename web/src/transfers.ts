// SPDX-License-Identifier: GPL-2.0-only
import {capacityField} from "./capacity";
import { api } from "./api";
import { button, el, field, input } from "./dom";
import { t } from "./i18n";
import { reviewed } from "./provisioning";
import { type RecoverySelection } from "./recovery-menu";
import {
  libraryContext,
  recordPanel,
  dateText,
  formatBytes,
  nameProblem,
  type LibraryContext,
} from "./library";
import { routeHash } from "./navigation";
import type { VM } from "./types";
import type { BackupSet } from "./backups";

type Entry = {
  name: string;
  format: string;
  label: string;
  fileBytes?: number;
  modified?: string;
  set?: BackupSet;
  blocked?: string;
};
type Inventory = { directory: string; entries: Entry[]; unavailable?: Entry[] };
function importRecord(
  file: Entry,
  ctx: LibraryContext,
  done: () => Promise<void>,
  hostMemoryMiB?:number,
) {
  const s = ctx.s,
    portable = file.format === "avm",
    ovf = file.format === "ovf",
    image = !portable && !ovf;
  const box = el("section", "", "avm-card"),
    name = input(),
    bridge = input(),
    cpus = input("2", "number"),
    memory = input("2048", "number");
  const reasons = ctx.conditions(
    "stateDirectory",
    "transferDirectory",
    "instanceDirectory",
  );
  if (file.blocked) reasons.unshift(t(file.blocked));
  const firmware = file.set?.recoveryRoles?.includes("nvram");
  box.append(el("h3", t("Import a VM")));
  name.maxLength = 80;
  cpus.min = "1";
  cpus.max = "256";
  memory.min = "32";
  memory.max = String(Math.min(1048576,hostMemoryMiB||1048576));
  cpus.required = memory.required = true;
  if (!reasons.length) {
    box.append(field("New VM name", name));
    if (image)
      box.append(field("Virtual CPUs", cpus), capacityField("Startup memory",memory,"MiB"));
    else
      box.append(el("p", t("CPU and memory come from the selected package.")));
    bridge.disabled = !!firmware;
    box.append(
      field("Destination bridge (optional)", bridge),
      el(
        "p",
        t(
          firmware
            ? "UEFI imports use isolated networking."
            : "Leave the bridge empty for an isolated VM. Mapped network links start disconnected.",
        ),
      ),
    );
  }
  reviewed(
    box,
    "Review import",
    "Import VM",
    () => ({
      kind: "vm.import",
      vmId: "",
      mode: "offline",
      format: file.format,
      target: file.name,
      value: name.value.trim(),
      extra: JSON.stringify({
        ...(bridge.value.trim() && { bridge: bridge.value.trim() }),
        ...(image && {
          cpus: cpus.valueAsNumber,
          memoryMiB: memory.valueAsNumber,
        }),
      }),
    }),
    (p) => {
      const b = p.before;
      if (
        !b?.directory ||
        b.destination !== s.instanceDirectory ||
        b.newName !== name.value.trim() ||
        !b.newVM
      )
        throw Error(t("Review does not match this operation."));
      return [
        b.newName,
        b.newVM,
        b.directory,
        b.hardware,
        b.network,
        b.notes,
        b.tpm,
        t("Required free bytes") + " · " + b.bytes,
      ]
        .filter(Boolean)
        .join(" · ");
    },
    () =>
      reasons.length
        ? reasons
        : [
            nameProblem(name.value.trim()),
            image && (!cpus.validity.valid || !memory.validity.valid)
              ? t("Enter valid CPU and memory values.")
              : "",
          ].filter(Boolean),
    done,
  );
  return recordPanel(
    file.name,
    file.format.toUpperCase(),
    [
      ["Source", s.transferDirectory + "/" + file.name],
      ["File size", formatBytes(file.fileBytes)],
      ["Modified", dateText(file.modified)],
      ["Set ID", file.set?.id],
      ["Virtual machine", file.set?.vmName],
      ["Disk targets", file.set?.diskTargets?.join(", ")],
      ["Recovery state", file.set?.recoveryRoles?.join(", ")],
      ["Declared size", formatBytes(file.set?.storedBytes)],
      ["Destination", s.instanceDirectory || t("Not configured")],
    ],
    [box],
  );
}
function exportRecord(vm: VM, ctx: LibraryContext, done: () => Promise<void>) {
  const { s } = ctx,
    common = ctx.conditions("stateDirectory", "transferDirectory");
  if (vm.error || !vm.saved) common.push(vm.error || t("VM unavailable"));
  if (vm.state !== "shut off" || vm.active)
    common.push(t("Shut down this VM before exporting or moving it."));
  if (vm.saved?.hostDevices)
    common.push(t("Host passthrough devices are unsupported for export."));
  if (vm.saved?.optical?.some((d) => d.source))
    common.push(t("Eject mounted media before exporting this VM."));
  const send = el("section", "", "avm-card");
  send.append(el("h3", t("Export a stopped VM")));
  reviewed(
    send,
    "Review export",
    "Export VM",
    () => ({
      kind: "vm.export",
      mode: "stopped-full",
      vmId: vm.uuid,
      target: "",
      value: "",
    }),
    (p) => {
      if (p.before?.repository !== s.transferDirectory || !p.before.bytes)
        throw Error(t("Review does not match this operation."));
      return [
        vm.name,
        p.before.repository + "/set-" + p.id,
        t("Required free bytes") + " · " + p.before.bytes,
      ].join(" · ");
    },
    () => common,
    done,
  );
  const move = el("section", "", "avm-card"),
    peer = el("select"),
    bridge = input();
  move.append(el("h3", t("Move a stopped VM to another host")));
  for (const h of s.hosts || []) {
    const opt = el("option", h.label);
    opt.value = h.label;
    peer.append(opt);
  }
  if (peer.options.length)
    move.append(
      field("Destination host", peer),
      field("Destination bridge override", bridge),
      el(
        "p",
        t(
          "Leave the bridge blank to keep each adapter on its original bridge.",
        ),
      ),
      el(
        "p",
        t(
          "The source registration is removed after verification. Its files are retained. The destination stays stopped with autostart off.",
        ),
      ),
    );
  reviewed(
    move,
    "Review offline move",
    "Move VM",
    () => ({
      kind: "vm.relocate",
      mode: "offline",
      vmId: vm.uuid,
      target: peer.value,
      value: bridge.value.trim(),
    }),
    (p) => {
      if (
        !p.before?.destinationHost ||
        !p.before.destinationDirectory ||
        p.before.name !== vm.name
      )
        throw Error(t("Review does not match this operation."));
      return [
        vm.name,
        peer.value,
        p.before.destinationDirectory,
        t("Required free bytes") + " · " + p.before.bytes,
        t("Source autostart") +
          " · " +
          t(p.before.sourceAutostart === "true" ? "Enabled" : "Disabled"),
      ].join(" · ");
    },
    () =>
      peer.options.length
        ? common
        : [
            ...common,
            t("Pair a destination under Hosts & Connections to move a VM."),
          ],
    done,
  );
  return recordPanel(
    vm.name,
    "Source VM",
    [
      ["VM UUID", vm.uuid],
      ["Status", t(vm.state)],
      ["Disk targets", vm.saved?.disks.map((d) => d.target).join(", ")],
      ["Destination", s.transferDirectory || t("Not configured")],
    ],
    [send, move],
  );
}

export function transferView(
  selection: RecoverySelection,
  done: () => Promise<void>,
  knownVMs: VM[],
  initialDirectory: string,
  changed: () => void,
) {
  const root = el("section", "", "avm-transfers");
  const header = el("header", "", "avm-transfer-heading");
  const status = el("span");
  status.setAttribute("role", "status");
  const refresh = button("Refresh transfer inventory", () => void load());
  header.append(el("h2", t("Import / Export")), status, refresh);
  const layout = el("div", "", "avm-section-layout");
  const nav = el("nav", "", "avm-section-menu");
  const picker = el("select", "", "avm-device-picker");
  nav.setAttribute("aria-label", t("Transfer sources"));
  picker.setAttribute("aria-label", t("Transfer sources"));
  picker.onchange = () => choose(picker.value);
  const panel = el("div", "", "avm-section-body");
  panel.id = "avm-transfer-detail";
  picker.setAttribute("aria-controls", panel.id);
  const warnings = el("div");
  nav.append(picker);
  layout.append(nav, panel);
  root.append(header, warnings, layout);

  let machines = knownVMs, inventory: Inventory | undefined, ctx: LibraryContext | undefined;
  let fileError = "", hostError = "", contextError = "";
  let hostsReady = false, filesReady = false;
  let viewStamp = "";
  const controls = new Map<string, {row:HTMLButtonElement; title:HTMLElement; hint:HTMLElement; option:HTMLOptionElement}>();
  selection.key ||= "files";

  function choose(key: string) {
    if (key === selection.key) return;
    selection.key = key;
    draw();
    changed();
  }

  function draw() {
    const key = selection.key;
    const directory = ctx ? (ctx.s.transferDirectory || "") : initialDirectory;
    const mismatch = !!ctx && !!inventory && inventory.directory !== directory;
    const issue = fileError || (mismatch ? t("Settings changed. Refresh this inventory.") : "");
    const files = inventory && !issue ? [...(inventory.entries || []), ...(inventory.unavailable || [])] : [];
    const sources = [
      {id:"files", name:t("Import files"), hint:filesReady && !issue ? String(files.length) : ""},
      ...machines.map(vm => ({id:"vm:"+vm.uuid, name:vm.name || vm.uuid, hint:t("Source VM")+" · "+t(vm.state)})),
      ...files.map(f => ({id:"file:"+f.name, name:f.name, hint:[f.format.toUpperCase(),f.set?.vmName || formatBytes(f.fileBytes),f.blocked && t("Unavailable")].filter(Boolean).join(" · ")})),
    ];
    if (!sources.some(item => item.id === key))
      sources.push({id:key, name:key.slice(key.indexOf(":")+1), hint:t("Selected source")});
    const keep = new Set(sources.map(item => item.id));
    for (const [id, control] of controls) if (!keep.has(id)) {
      control.row.remove(); control.option.remove(); controls.delete(id);
    }
    // Keep existing controls in place when the other inventory finishes. A focused
    // VM button or an open mobile picker must survive the directory scan.
    for (const {id,name,hint} of sources) {
      let control = controls.get(id);
      if (!control) {
        const row = button("", () => choose(id), "avm-section-choice");
        const text = el("span"), title = el("strong"), note = el("small");
        const icon = el("i", "", "fa fa-"+(id === "files" ? "folder-open-o" : id.startsWith("vm:") ? "desktop" : "file-o"));
        icon.setAttribute("aria-hidden","true");
        text.append(title,note); row.append(icon,text);
        row.dataset.navFocus = "transfer/"+id;
        row.dataset.sectionKey = id;
        row.setAttribute("aria-controls",panel.id);
        const option = el("option"); option.value = id;
        nav.append(row); picker.append(option);
        control = {row,title,hint:note,option}; controls.set(id,control);
      }
      if (control.title.textContent !== name) control.title.textContent = name;
      if (control.hint.textContent !== hint) control.hint.textContent = hint;
      const label = [name,hint].filter(Boolean).join(" · ");
      if (control.option.textContent !== label) control.option.textContent = label;
      if (id === key) control.row.setAttribute("aria-current","true");
      else control.row.removeAttribute("aria-current");
    }
    picker.value = key;

    const isVM = key.startsWith("vm:");
    const list = key === "files";
    const vm = isVM ? machines.find(v => "vm:"+v.uuid === key) : undefined;
    const file = files.find(f => "file:"+f.name === key);
    const scanError = isVM ? hostError : issue || (!list && hostError);
    const ready = isVM ? hostsReady : filesReady && (list || hostsReady);
    const stamp = JSON.stringify(list
      ? [key,ready,issue,directory,files.map(f=>[f.name,f.format,f.fileBytes])]
      : [key,ready,scanError,!!ctx,contextError,directory,isVM ? vm?.revision : file?.modified]);
    if (stamp === viewStamp) return;
    viewStamp = stamp;
    if (list) {
      const section = el("section", "", "avm-transfer-files");
      section.append(el("h3",t("Import files")));
      if (directory) section.append(el("p",directory,"avm-transfer-directory"));
      if (!ready || issue || !files.length) section.append(el("p",issue || t(!ready
        ? "Reading transfer inventory…" : !directory ? "Select a transfer directory in Storage settings." : "No supported import sources found.")));
      else for (const f of files) {
        const id = "file:"+f.name, link = el("a",f.name);
        link.href = routeHash({view:"Import / Export",item:id});
        link.onclick = event => {
          if (!event.ctrlKey && !event.metaKey && !event.shiftKey && !event.altKey) {
            event.preventDefault(); choose(id);
            panel.querySelector<HTMLElement>("h2, h3")?.focus({preventScroll:true});
          }
        };
        const row = el("div", "", "avm-transfer-file");
        row.append(link, el("small",[f.format.toUpperCase(),formatBytes(f.fileBytes)].filter(Boolean).join(" · ")));
        section.append(row);
      }
      panel.replaceChildren(section);
    } else if (ctx && ready && !scanError && (vm || file)) {
      panel.replaceChildren(vm ? exportRecord(vm,ctx,done) : importRecord(file!,ctx,done, machines.find(v=>v.hostMemoryMiB)?.hostMemoryMiB));
    } else {
      const heading = vm?.name || file?.name || key.slice(key.indexOf(":")+1);
      panel.replaceChildren(el("h3",heading),el("p",scanError || contextError || t(!ready || !ctx
        ? "Reading transfer inventory…" : "The selected item is no longer in this inventory. Select another item.")));
    }
    const heading = panel.querySelector<HTMLElement>("h2, h3");
    if (heading) heading.tabIndex = -1;
  }

  async function load() {
    if (refresh.disabled) return;
    refresh.disabled = true;
    filesReady = hostsReady = false;
    fileError = hostError = contextError = "";
    ctx = undefined;
    viewStamp = "";
    status.textContent = t("Reading transfer inventory…");
    warnings.replaceChildren();
    draw();
    const update = () => { if (root.isConnected) draw(); };
    await Promise.all([
      libraryContext().then(value => {ctx = value;}, e => {contextError = String(e.message);}).then(update),
      api("vms").then((rows:VM[]) => {machines = rows;}, e => {hostError = String(e.message);}).then(() => {hostsReady = true; update();}),
      api("transfers").then((value:Inventory) => {inventory = value;}, e => {inventory = undefined; fileError = String(e.message);}).then(() => {filesReady = true; update();}),
    ]);
    if (!root.isConnected) return;
    for (const reason of [contextError,hostError,fileError].filter(Boolean)) warnings.append(el("p",reason,"avm-guidance avm-blocked"));
    status.textContent = "";
    refresh.disabled = false;
  }
  void load();
  return root;
}
