import {hardwareEditors, runtimeHardware, cpuFeatureEditor} from "./hardware-editor";
import { powerControls } from "./power";
import {installationWizard} from "./wizard";
import {usbEditor} from "./usb";
import {bootEditor} from "./boot-order";
import {cloneEditor} from "./clone";
import { identityEditor, consoleMenu, inlineConsole } from "./vm-controls";
import { readWhileOpen } from "./live-read";
import { vmSummary } from "./vm-summary";
import { performance, type Sample } from "./performance";
import { sectionMenu } from "./sections";
import { hostsView } from "./hosts";
import { settingsView } from "./settings";
import { expansionView } from "./expansion";
import { transferView } from "./transfers";
import { activityView } from "./activity";
import { automationView } from "./automation";
import { templatesView } from "./templates";
import { downtimeEditor, retentionEditor } from "./retention";
import { scheduleEditor } from "./schedules";
import { resourceOverview } from "./resource-overview";
import { backupScheduler } from "./backup-scheduler";
import { backupView } from "./backups";
import { snapshotView } from "./snapshots";
import { numaLayout, preparePlatform, gpuGroups, hardwareView } from "./hardware";
import { comparison, operationEditor } from "./operations";
import { savedCPUEditor, savedMemoryEditor } from "./saved-hardware";
import { deviceWorkspace } from "./devices";
// SPDX-License-Identifier: GPL-2.0-only
import type { Plan, VM, Settings, Job, HostHardware } from "./types";
import { boot, t } from "./i18n";
import { el, label, button, field, input, select } from "./dom";
import { api } from "./api";
async function saveSettings(next: Settings) {
  const { revision, ...value } = next;
  historyPage = undefined;
  return api("", {
    action: "settings.apply",
    settings: value,
    revision,
  });
}
const root = document.getElementById("avm-root")!;
let vms: VM[] = [];
let hardware: HostHardware | undefined;
let hardwareRead: Promise<HostHardware> | undefined;
let hardwareAt = 0;
function liveCadence() {
  return settings.enabled && settings.monitoring ? Math.max(60, settings.sampleSeconds) * 1000 : 0;
}
let settings: Settings;
let selected: VM | undefined;
let view = boot.view || "Overview";
let tab = "Overview";
let hardwareSection = "Processor";
const resourceSelection = { key: "" };
let deviceSelection = { vm: "", Storage: "", Network: "" };
const templateSelection = { key: "" },
  transferSelection = { key: "" };
let showScheduler = false;
const schedulerSelection = {key:"new"};
const hostBackupSelection = { key: "" };
const backupFilter = { vmId: "", query: "" };
let recoverySelection = {
  vm: "",
  Snapshots: { key: "" },
  Backups: { key: "" },
};
let automationSelection = { vm: "", key: "backup" };
let settingsSection = "General";
let tasks: Job[] = [];
let taskError = "";
let pendingControl: {vm:string; job:string} | undefined;
let hostTaskSelection = { key: "" },
  vmTaskSelection = { vm: "", key: "" };
let taskView: ReturnType<typeof activityView> | undefined;
const refreshingTasks = new WeakSet<ReturnType<typeof activityView>>();
let query = "";
let stateFilter = "All states";
let groupFilter = "All groups";
let busy = false;
let metricPanel: HTMLElement | undefined;
let metricWindow = "1h";
let historyPage:
  | { vmId: string; samples: Sample[]; nextBefore?: string }
  | undefined;
const favorites = new Set<string>();
try {
  const saved = JSON.parse(localStorage.getItem("avm.favorites") || "[]");
  if (Array.isArray(saved))
    for (const id of saved) if (typeof id === "string") favorites.add(id);
} catch {}
const message = el("div", "", "avm-message");
message.setAttribute("role", "status");
function notify(text: string, error = false) {
  message.textContent = t(text);
  message.className = "avm-message " + (error ? "avm-error" : "");
}
async function action(fn: () => Promise<void>) {
  if (busy) return;
  busy = true;
  try {
    await fn();
  } catch (e) {
    notify((e as Error).message, true);
  } finally {
    busy = false;
  }
}
const header = el("header", "", "avm-header");
const title = el("div");
title.append(el("h1", "Advanced VM"));
header.append(title, el("span", t("Beta"), "avm-badge"));
const nav = el("nav", "", "avm-nav");
nav.setAttribute("aria-label", t("Advanced VM navigation"));
const content = el("main");
root.append(header, nav, message, content);
function renderNav() {
  nav.replaceChildren();
  for (const name of [
    "Overview",
    "Storage and network",
    "Templates",
    "Import / Export",
    "Backups",
    "Tasks",
    "Hosts",
    "Settings",
  ]) {
    const b = button(
      name,
      () => {
        selected = undefined;
        view = name;
        showScheduler = false;
        render();
      },
      view === name ? "active" : "",
    );
    b.setAttribute("aria-current", view === name ? "page" : "false");
    nav.append(b);
  }
}
function card(title: string, text: string, translate = true) {
  const c = el("section", "", "avm-card");
  c.append(
    el("h2", translate ? t(title) : title),
    el("p", translate ? t(text) : text),
  );
  return c;
}
function render() {
  taskView = undefined;
  metricPanel = undefined;
  renderNav();
  content.replaceChildren();
  if (!settings) {
    content.append(card("Loading", "Reading the local service."));
    return;
  }
  if (selected) {
    renderVM(selected);
    return;
  }
  switch (view) {
    case "Overview":
      renderOverview();
      break;
    case "Storage and network":
      content.append(resourceOverview(resourceSelection, (id, area, key) => void action(async () => {
        const current: VM[] = await api("vms");
        if (selected || view !== "Storage and network") return;
        const vm = current.find(x => x.uuid.toLowerCase() === id);
        if (!vm || vm.error) throw Error(t("VM unavailable"));
        const deviceKeys = [vm.active, vm.saved].flatMap(d => d ? [
          ...(d.disks || []).map(x => "disk:" + x.target),
          ...(d.optical || []).map(x => "optical:" + x.target),
          ...(d.otherStorage || []).map(x => "other:" + x.target),
          ...(d.nics || []).map(x => "nic:" + x.mac),
        ] : []);
        const match = deviceKeys.find(k => (area === "Network" ? k.toLowerCase() : k) === key);
        if (!match) throw Error(t("The device has changed. Refresh the resource overview."));
        vms = current;
        selected = vm;
        tab = area;
        deviceSelection = { vm: vm.uuid, Storage: "", Network: "" };
        deviceSelection[area] = match;
        render();
      })));
      break;
    case "Settings":
      renderSettings();
      break;
    case "Tasks":
      renderTasks();
      break;
    case "Backups":
      if (showScheduler)
        content.append(backupScheduler(vms, settings, schedulerSelection, saveVMPolicy, action,
          vm => openVMBackup(vm, "schedule"), () => { showScheduler = false; render(); }));
      else content.append(backupWorkspace());
      break;
    case "Import / Export":
      content.append(transferView(transferSelection, showSubmittedTask));
      break;
    case "Templates":
      content.append(templatesView(templateSelection, showSubmittedTask));
      break;
    case "Hosts":
      content.append(hostsView(liveCadence()));
      break;
    default:
      content.append(
        card(
          view,
          "This view is unavailable.",
        ),
      );
  }
}
function renderOverview() {
  const running = vms.filter((v) => v.state === "running").length;
  const stats = el("div", "", "avm-stats");
  for (const [n, s] of [
    [String(vms.length), "Virtual machines"],
    [String(running), "Running"],
    [
      String(
        tasks.filter(
          (j) => !["succeeded", "failed", "cancelled"].includes(j.state),
        ).length,
      ),
      "Tasks needing attention",
    ],
  ]) {
    const c = el("div", "", "avm-stat");
    c.append(el("strong", n), label(s));
    stats.append(c);
  }
  content.append(stats);
  const filters = el("div", "", "avm-toolbar");
  const search = input(query, "search");
  search.placeholder = t("Search VMs or tags");
  search.setAttribute("aria-label", t("Search VMs or tags"));
  search.oninput = () => {
    query = search.value;
    renderRows();
  };
  const states = select(
    ["All states", "running", "shut off", "paused"],
    stateFilter,
  );
  states.onchange = () => {
    stateFilter = states.value;
    renderRows();
  };
  const groups = select(
    [
      "All groups",
      ...new Set(
        Object.values(settings.organization)
          .map((o) => o.group)
          .filter(Boolean),
      ),
    ],
    groupFilter,
    false,
  );
  groups.options[0].textContent = t("All groups");
  groups.onchange = () => {
    groupFilter = groups.value;
    renderRows();
  };
  filters.append(
    search,
    states,
    groups,
    button("Refresh", () => action(load)),
  );
  const wizard=el("div");
  filters.append(button("Create VM from installation media",()=>{if(wizard.childElementCount)wizard.replaceChildren();else wizard.append(installationWizard(settings,vms,showSubmittedTask));}));
  content.append(filters,wizard);
  const table = el("table", "", "avm-table");
  const head = el("thead");
  const tr = el("tr");
  for (const s of [
    "Favorite",
    "Virtual machine",
    "Status",
    "Group",
    "CPU",
    "Memory",
    "Actions",
  ])
    tr.append(el("th", t(s)));
  head.append(tr);
  table.append(head);
  const body = el("tbody");
  table.append(body);
  content.append(table);
  function renderRows() {
    body.replaceChildren();
    const filtered = vms
      .filter((v) => {
        const org = settings.organization[v.uuid];
        return (
          (v.name + " " + (org?.tags || []).join(" "))
            .toLowerCase()
            .includes(query.toLowerCase()) &&
          (stateFilter === "All states" || v.state === stateFilter) &&
          (groupFilter === "All groups" || org?.group === groupFilter)
        );
      })
      .sort(
        (a, b) =>
          Number(favorites.has(b.uuid)) - Number(favorites.has(a.uuid)) ||
          a.name.localeCompare(b.name),
      );
    for (const vm of filtered) {
      const tr = el("tr");
      const star = button(favorites.has(vm.uuid) ? "★" : "☆", () => {
        if (favorites.has(vm.uuid)) favorites.delete(vm.uuid);
        else favorites.add(vm.uuid);
        localStorage.setItem("avm.favorites", JSON.stringify([...favorites]));
        renderRows();
      });
      star.setAttribute("aria-label", t("Toggle favorite"));
      const cell = el("td");
      cell.append(star);
      tr.append(cell);
      const name = el("td");
      name.append(
        button(
          vm.name,
          () => {
            hardwareSection = "Processor";
            selected = vm;
            tab = "Overview";
            render();
          },
          "avm-link",
          false,
        ),
      );
      tr.append(
        name,
        el("td", t(vm.state)),
        el("td", settings.organization[vm.uuid]?.group || "—"),
        el("td", String((vm.active || vm.saved).vcpus)),
        el(
          "td",
          `${((vm.active || vm.saved).memoryKiB / 1048576).toFixed(1)} GiB`,
        ),
      );
      const actions = el("td");
      actions.append(
        button("Open", () => {
          hardwareSection = "Processor";
          selected = vm;
          tab = "Overview";
          render();
        }),
      );
      tr.append(actions);
      body.append(tr);
    }
    if (!filtered.length) {
      const tr = el("tr");
      const td = el("td", t("No matching virtual machines"));
      td.colSpan = 7;
      tr.append(td);
      body.append(tr);
    }
  }
  renderRows();
  if (!settings.monitoring)
    content.append(
      card(
        "Monitoring disabled",
        "Background statistics collection is stopped. Use Refresh for current VM state.",
      ),
    );
}
function selectRecoveryVM(vm: VM) {
  if (recoverySelection.vm !== vm.uuid)
    recoverySelection = { vm: vm.uuid, Snapshots: {key: ""}, Backups: {key: ""} };
}

async function saveVMPolicy(next: Settings) {
  const result = await saveSettings(next);
  settings = await api("settings");
  notify(result.changed ? "Settings saved" : "No changes to save");
  render();
}

function openVMBackup(vm: VM, key: string) {
  selected = vm;
  view = "Overview";
  tab = "Backups";
  selectRecoveryVM(vm);
  recoverySelection.Backups.key = key;
  render();
}

function openScheduler(group?: string) {
  selected = undefined;
  view = "Backups";
  showScheduler = true;
  schedulerSelection.key = group ? "group:" + group : "new";
  render();
}

function openBackupManagement(vm: VM, key: string) {
  showScheduler = false;
  selected = undefined;
  view = "Backups";
  backupFilter.vmId = vm.uuid.toLowerCase();
  backupFilter.query = "";
  hostBackupSelection.key = key;
  render();
}

function backupWorkspace(vm?: VM) {
  return backupView(settings, vms, showSubmittedTask, vm ? recoverySelection.Backups : hostBackupSelection, {
    policy: target => {
      const pane = el("div", "", "avm-hardware");
      pane.append(downtimeEditor(target, settings, saveVMPolicy, action),
        retentionEditor(target, settings, saveVMPolicy, action));
      return pane;
    },
    schedule: target => scheduleEditor(target, settings, saveVMPolicy, action, false, id => {
      selected = target;
      view = "Overview";
      tab = "Activity";
      vmTaskSelection = { vm: target.uuid, key: id };
      render();
    }, openScheduler, vms),
    switchView: (target, key) => vm ? openBackupManagement(target, key) : openVMBackup(target, key),
    openScheduler,
    openTask:(target,id)=>{
      selected=target;view="Overview";tab="Activity";
      vmTaskSelection={vm:target.uuid,key:id};render();
    },
  }, tasks, backupFilter, vm);
}

function renderVM(vm: VM) {
  const top = el("div", "", "avm-toolbar");
  top.append(
    button(view==="Storage and network" ? "Back to storage and network" : "Back to overview", () => {
      selected = undefined;
      render();
    }),
    el("h2", vm.name),
    el("span", t(vm.state), "avm-badge"),
  );
  const console = el("a", t("Native VM Manager"));
  console.href = "/VMs";
  const nativeEditor = (label: string) => {
    const link = el("a", t(label));
    link.href = "/VMs/UpdateVM?uuid=" + encodeURIComponent(vm.uuid);
    return link;
  };
  top.append(nativeEditor("Edit full VM configuration in Unraid"), console);
  async function controlSubmitted(job:{id:string}) {
    if(!selected || selected.uuid!==vm.uuid) return;
    vmTaskSelection={vm:vm.uuid,key:job.id};
    tab="Activity";
    pendingControl={vm:vm.uuid,job:job.id};
    await load();
  }
  top.append(powerControls(vm,settings,vms,tasks,async () => {
    const fresh: VM[] = await api("vms");
    vms=fresh;
    if(selected?.uuid===vm.uuid){selected=fresh.find(v=>v.uuid===vm.uuid);render();}
  },id=>{
    if(selected?.uuid!==vm.uuid)return;
    vmTaskSelection={vm:vm.uuid,key:id};tab="Activity";render();
  }),consoleMenu(vm,()=>{tab="Console";render();}));
  content.append(top);
  if (vm.error) {
    content.append(card("VM unavailable", vm.error));
    return;
  }
  const tabs = el("nav", "", "avm-tabs");
  tabs.setAttribute("aria-label", t("VM sections"));
  for (const s of [
    "Overview",
    "Hardware",
    "Storage",
    "Network",
    "Snapshots",
    "Backups",
    "Automation",
    "Activity",
    ...(tab==="Console"?["Console"]:[]),
  ]) {
    const item = button(
      s,
      () => {
        tab = s;
        render();
      },
      tab === s ? "active" : "",
    );
    if (tab === s) item.setAttribute("aria-current", "page");
    tabs.append(item);
  }
  content.append(tabs);
  if (tab==="Console") {
    content.append(inlineConsole(vm,()=>{tab="Overview";render();}));
  } else if (tab === "Overview") {
    content.append(vmSummary(vm, organization(vm), liveCadence(), identityEditor(vm,settings,controlSubmitted),(area,part)=>{
      tab=area;if(part)hardwareSection=part;render();
    },tasks));
    metricsCard(vm);
    const metadata = hardwareEditors(vm,k=>k==="metadata",settings.allowChanges,showSubmittedTask);
    if (metadata.childElementCount) {
      const fold = el("details", "", "avm-card avm-summary-fold");
      fold.append(el("summary", t("Unraid VM metadata")), metadata);
      content.append(fold);
    }
    content.append(cloneEditor(vm,settings,controlSubmitted));
  } else if (tab === "Hardware") {
    const d = vm.active || vm.saved;
    const parts = hardwareView(vm, vms, hardware);
    function hostPanel(pci: boolean) {
      const box = el("div", "", "avm-hardware");
      box.append(el("p", t("Reading host inventory…")));
      readWhileOpen(box, async () => {
        if (!hardware || Date.now() - hardwareAt >= 60000) {
          hardwareRead ??= api("hardware").then((value: HostHardware) => {
            hardware = value; hardwareAt = Date.now(); return value;
          }).finally(() => { hardwareRead = undefined; });
          await hardwareRead;
        }
        if (!box.isConnected) return;
        const observed = hardwareView(vm, vms, hardware);
        box.replaceChildren(...(pci ? [observed.pci, gpuGroups(vm,vms,hardware!,settings.allowChanges,showSubmittedTask), nativeEditor("Edit PCI assignments in Unraid")] : []), observed.local);
      }, liveCadence() ? Math.max(300000, liveCadence()) : 0);
      return box;
    }
    function panel(...items: HTMLElement[]) {
      const node = el("div", "", "avm-hardware");
      node.append(...items);
      return node;
    }
    const expansion = (part: "cpu" | "memory" | "preparation") =>
      expansionView(vm, settings.allowChanges, showSubmittedTask, part, liveCadence());
    const editor = (kinds: string[]) =>
      operationEditor(
        vm,
        kinds,
        settings.allowChanges,
        action,
        showSubmittedTask,
      );
    content.append(
      sectionMenu(
        "Hardware sections",
        [
          {
            title: "Processor",
            icon: "microchip",
            detail: d.vcpus + " vCPU",
            open: () =>
              panel(
                savedCPUEditor(vm, settings, showSubmittedTask),
                hardwareEditors(vm,k=>k==="cpu"||k.startsWith("feature:"),settings.allowChanges,showSubmittedTask),
                cpuFeatureEditor(vm,settings.allowChanges,showSubmittedTask),
                parts.cpu,
                editor([
                  "cpu.pin",
                  "cpu.emulatorpin",
                  "cpu.iothreadpin",
                  "cpu.quota",
                  "cpu.shares",
                ]),
                expansion("cpu"),
              ),
          },
          {
            title: "Memory",
            icon: "tasks",
            detail: (d.memoryKiB / 1024).toLocaleString() + " MiB",
            open: () =>
              panel(
                savedMemoryEditor(vm, settings, showSubmittedTask),
                numaLayout(vm,settings.allowChanges,showSubmittedTask),
                hardwareEditors(vm,k=>k==="memory-backing"||k==="numa-placement"||k.startsWith("numa-cell:"),settings.allowChanges,showSubmittedTask),
                expansion("memory"),
                editor(["memory.balloon"]),
              ),
          },
          {
            title: "I/O threads", icon:"sliders",
            open:()=>panel(runtimeHardware(vm,settings.allowChanges,showSubmittedTask,"threads"),hardwareEditors(vm,k=>k.startsWith("iothread:"),settings.allowChanges,showSubmittedTask)),
          },
          {title:"Power event policies",icon:"power-off",open:()=>runtimeHardware(vm,settings.allowChanges,showSubmittedTask,"lifecycle")},
          {title:"Display and input",icon:"desktop",open:()=>hardwareEditors(vm,k=>["graphics","video","sound"].includes(k)||k.startsWith("input:"),settings.allowChanges,showSubmittedTask)},
          {title:"Clock and watchdog",icon:"clock-o",open:()=>hardwareEditors(vm,k=>k==="clock"||k==="watchdog"||k.startsWith("timer:"),settings.allowChanges,showSubmittedTask)},
          {
            title: "Hotplug preparation",
            icon: "sliders",
            open: () => panel(expansion("preparation")),
          },
          {
            title:"USB devices",icon:"usb",open:()=>panel(usbEditor(vm,settings,vms,showSubmittedTask),hardwareEditors(vm,k=>k.startsWith("usb-controller:"),settings.allowChanges,showSubmittedTask)),
          },
          {
            title: "PCI devices",
            icon: "plug",
            detail: String(d.pciDevices?.length || 0) + " " + t("Assigned"),
            open: () => panel(hostPanel(true),hardwareEditors(vm,k=>k.startsWith("pci-rom:"),settings.allowChanges,showSubmittedTask)),
          },
          {
            title: "Host hardware",
            icon: "server",
            open: () => hostPanel(false),
          },
          {
            title: "Machine and firmware",
            icon: "desktop",
            detail: d.machine,
            open: () => {
              const card = el("section", "", "avm-card");
              card.append(
                el("h3", t("Machine and firmware")),
                bootEditor(vm,settings,showSubmittedTask),
                preparePlatform(vm,settings.allowChanges,showSubmittedTask),
                hardwareEditors(vm,k=>["platform","firmware-boot","tpm-interface"].includes(k),settings.allowChanges,showSubmittedTask),
                comparison([
                  ["Machine", vm.active?.machine || "—", vm.saved.machine],
                  [
                    "TPM",
                    vm.active ? t(vm.active.tpm ? "Present" : "Absent") : "—",
                    t(vm.saved.tpm ? "Present" : "Absent"),
                  ],
                  ["NVRAM", vm.active?.nvram || "—", vm.saved.nvram || "—"],
                ]),
                el(
                  "p",
                  t(
                    "Use the native editor for custom firmware images and existing NVRAM conversions.",
                  ),
                ),
              );
              card.append(nativeEditor("Edit machine and firmware in Unraid"));
              return card;
            },
          },
        ],
        hardwareSection,
        (name) => {
          hardwareSection = name;
        },
      ),
    );
  } else if (tab === "Storage" || tab === "Network") {
    const area = tab;
    if (deviceSelection.vm !== vm.uuid)
      deviceSelection = { vm: vm.uuid, Storage: "", Network: "" };
    content.append(
      deviceWorkspace(
        vm,
        area,
        settings,
        action,
        showSubmittedTask,
        () => {
          tab = "Snapshots";
          render();
        },
        deviceSelection[area],
        (key) => {
          deviceSelection[area] = key;
        },
        async () => {
          const inventory: VM[] = await api("vms");
          if (selected?.uuid !== vm.uuid || tab !== "Storage") return;
          vms = inventory;
          selected = vms.find(item => item.uuid === vm.uuid);
          render();
          notify("Optical media refreshed");
        },
        (id) => {
          if (selected?.uuid !== vm.uuid) return;
          vmTaskSelection = {vm: vm.uuid, key: id};
          tab = "Activity";
          render();
        },
      ),
    );
  } else if (tab === "Snapshots" || tab === "Backups") {
    selectRecoveryVM(vm);
    if (tab === "Snapshots")
      content.append(
        snapshotView(
          vm,
          settings.enabled && settings.allowChanges,
          showSubmittedTask,
          recoverySelection.Snapshots,
          () => scheduleEditor(vm, settings, saveVMPolicy, action, true),
          {configured:!!settings.stateDirectory&&!!settings.backupDirectory,open:()=>{tab="Backups";render();}},
        ),
      );
    else content.append(backupWorkspace(vm));
  } else if (tab === "Automation") {
    if (automationSelection.vm !== vm.uuid)
      automationSelection = { vm: vm.uuid, key: "backup" };
    content.append(
      automationView(
        vm,
        vms,
        settings,
        automationSelection,
        saveVMPolicy,
        action,
        showSubmittedTask,
        (id) => {
          tab = "Activity";
          vmTaskSelection = { vm: vm.uuid, key: id };
          render();
        },
        (parent) => {
          selected = parent;
          tab = "Automation";
          automationSelection = { vm: parent.uuid, key: "startup" };
          render();
        },
        () => openBackupManagement(vm, "schedule"),
        openScheduler,
      ),
    );
  } else if (tab === "Activity") {
    renderTasks(vm.uuid);
  } else
    content.append(
      card(
        tab,
        "This view is unavailable.",
      ),
    );
}
function organization(vm: VM) {
  const c = el("details", "", "avm-card avm-summary-fold");
  c.append(el("summary", t("Organization")));
  const org = settings.organization[vm.uuid] || { group: "", tags: [] };
  const group = input(org.group);
  const tags = input((org.tags || []).join(", "));
  const notes = el("textarea");
  notes.value = org.notes || "";
  notes.maxLength = 2048;
  notes.rows = 3;
  const summaryText = [org.group, ...(org.tags || []), org.notes?.trim()].filter(Boolean).join(" · ");
  if(summaryText) c.querySelector("summary")!.append(el("span",summaryText,"avm-org-preview"));
  c.append(
    field("Group", group),
    field("Tags separated by commas", tags),
    field("VM notes", notes),
    button("Save organization", () =>
      action(async () => {
        const next = structuredClone(settings);
        next.organization[vm.uuid] = {
          group: group.value.trim(),
          ...(notes.value.trim() ? { notes: notes.value.trim() } : {}),
          tags: tags.value
            .split(",")
            .map((s) => s.trim())
            .filter(Boolean),
        };
        await saveSettings(next);
        settings = await api("settings");
        notify("Settings saved");
      }),
    ),
  );
  return c;
}
async function showSubmittedTask() {
  selected = undefined;
  hostTaskSelection.key = "";
  view = "Tasks";
  await load();
  notify("Task submitted");
}
function renderTasks(vmID?: string) {
  if (vmID && vmID !== vmTaskSelection.vm)
    vmTaskSelection = { vm: vmID, key: "" };
  const selection = vmID ? vmTaskSelection : hostTaskSelection;
  const panel = activityView(
    vmID,
    vms,
    settings,
    selection,
    action,
    async (next) => {
      if (next) selection.key = next;
      await load();
    },
  );
  taskView = panel;
  content.append(panel.root);
  panel.update(tasks, taskError);
  void refreshTasks(panel);
}
async function refreshTasks(panel: ReturnType<typeof activityView>) {
  if (refreshingTasks.has(panel)) return;
  refreshingTasks.add(panel);
  try {
    const latest = await panel.readRecent();
    if (!latest || panel !== taskView) return;
    if (!panel.vmID) { tasks = latest; taskError = ""; }
    panel.update(latest);
    const control=pendingControl;
    if(control && selected?.uuid===control.vm && tab==="Activity"){
      const job=latest.find(item=>item.id===control.job);
      if(job && !["queued","running","verifying"].includes(job.state)){
        const inventory: VM[]=await api("vms");
        if(panel!==taskView || pendingControl!==control) return;
        pendingControl=undefined;
        vms=inventory;selected=vms.find(vm=>vm.uuid===control.vm);
        render();
      }
    }
  } catch (error) {
    if (panel !== taskView) return;
    const message = (error as Error).message;
    if (!panel.vmID) taskError = message;
    panel.update([], message);
  } finally {
    refreshingTasks.delete(panel);
  }
}
function renderSettings() {
  const mount = el("div");
  content.append(mount);
  async function read() {
    const latest: Settings = await api("settings");
    if (!mount.isConnected) return;
    settings = latest;
    mount.replaceChildren(
      settingsView(
        latest,
        settingsSection,
        (name) => {
          settingsSection = name;
        },
        action,
        async (next) => {
          const result = await saveSettings(next);
          await read();
          notify(result.changed ? "Settings saved" : "No changes to save");
        },
        async () => {
          await read();
          notify("");
        },
        download,
      ),
    );
  }
  mount.append(el("p", t("Reading the local service.")));
  void read().catch((e) => {
    if (mount.isConnected)
      mount.replaceChildren(
        el("p", e.message, "avm-error"),
        button("Retry", render),
      );
  });
}
async function load() {
  const results = await Promise.allSettled([
    api("settings"),
    api("vms"),
    api("tasks"),
  ]);
  if (results[0].status === "fulfilled") settings = results[0].value;
  if (results[1].status === "fulfilled") vms = results[1].value;
  if (results[2].status === "fulfilled") {
    tasks = results[2].value;
    taskError = "";
  } else {
    tasks = [];
    taskError = results[2].reason.message;
  }
  for (const r of results)
    if (r.status === "rejected") notify(r.reason.message, true);
  if (selected) selected = vms.find((v) => v.uuid === selected!.uuid);
  render();
}

function download(name: string, data: unknown) {
  const url = URL.createObjectURL(
    new Blob([JSON.stringify(data, null, 2) + "\n"], {
      type: "application/json",
    }),
  );
  const link = el("a");
  link.href = url;
  link.download = name;
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}
function metricsCard(vm: VM, previous?:HTMLElement) {
  const savedPage = historyPage?.vmId === vm.uuid ? historyPage : undefined;
  const c = card(
    "Resource history",
    savedPage
      ? "Showing saved pool history. Reading history does not enable monitoring."
      : settings.monitoring
        ? "Recent RAM samples and available pool history are shown together."
        : "Monitoring is disabled.",
  );
  if(previous?.parentNode) previous.replaceWith(c); else content.append(c);
  const controls = el("div", "", "avm-actions");
  function redraw() {
    metricsCard(vm,c);
  }
  const periods = [["1h", "Last hour"], ["24h", "Last 24 hours"], ["7d", "Last 7 days"]];
  const ranges = el("div", "", "avm-actions");
  ranges.setAttribute("role", "group");
  ranges.setAttribute("aria-label", t("Chart period"));
  for (const [value, label] of periods) {
    const choice = button(label, () => {
      metricWindow = value;
      historyPage = undefined;
      redraw();
      metricPanel?.parentElement?.querySelector<HTMLButtonElement>('[aria-pressed="true"]')?.focus();
    }, !savedPage && metricWindow === value ? "active" : "");
    choice.setAttribute("aria-pressed", String(!savedPage && metricWindow === value));
    ranges.append(choice);
  }
  c.append(ranges);
  if (settings.historyDirectory || settings.stateDirectory) {
    const loadSaved = (before = "") =>
      action(async () => {
        const result = await api("history", undefined, {
          vmId: vm.uuid,
          before,
        });
        historyPage = { vmId: vm.uuid, ...result };
        redraw();
      });
    controls.append(button("Browse saved samples", () => loadSaved()));
    if (savedPage?.nextBefore)
      controls.append(
        button("Older samples", () => loadSaved(savedPage.nextBefore)),
      );
  }
  if (savedPage) {
    controls.append(
      button("Back to chart period", () => {
        historyPage = undefined;
        redraw();
      }),
    );
  }
  c.append(controls);
  metricPanel = el("div");
  c.append(metricPanel);
  const inspection: { at?: string } = {};
  function draw(target: HTMLElement, data: Sample[], bounds?: {start: string; end: string}) {
    const points = data.filter((s) => s.data[vm.uuid]);
    target.replaceChildren();
    if (points.some((p) => p.data[vm.uuid]["state.state"] !== 5)) {
      target.append(
        performance(points, vm.uuid, settings.sampleSeconds, inspection, bounds),
      );
    } else {
      target.append(
        el(
          "p",
          t(
            savedPage
              ? "Not enough samples for this VM in this page"
              : vm.state === "shut off"
                ? "No measurements for this stopped VM."
                : "No measurements in this period.",
          ),
        ),
      );
    }
  }
  const panel = metricPanel;
  refreshOverview = async () => {};
  if (savedPage) {
    draw(panel, savedPage.samples);
    return;
  }
  const window = metricWindow;
  let complete = false, loading = false, lastRead = 0, lastSuccess = 0, poolUnavailable = false;
  let points: Sample[] = [];
  async function readRange() {
    if (loading || !panel.isConnected) return;
    loading = true;
    lastRead = Date.now();
    const full = !complete || lastRead - lastSuccess > settings.sampleSeconds * 2500;
    try {
      const result = await api("metric-range", undefined, {
        vmId: vm.uuid, window, source: full ? "all" : "tail",
      });
      if (!panel.isConnected) return;
      const incoming: Sample[] = result.samples || [];
      if (!full) {
        const width = result.bucketSeconds * 1000;
        const bins = new Map<number, Sample>();
        for (const p of [...points, ...incoming]) {
          const at = Date.parse(p.at);
          if (at < Date.parse(result.start)) continue;
          const key = Math.floor(at / width);
          const old = bins.get(key);
          if (!old || at > Date.parse(old.at))
            bins.set(key, p);
        }
        points = [...bins.values()].sort((a, b) => Date.parse(a.at) - Date.parse(b.at));
      } else {
        points = incoming;
        poolUnavailable = !!result.poolUnavailable;
      }
      complete = true;
      lastSuccess = lastRead;
      draw(panel, points, result.start && result.end ? result : undefined);
      if (poolUnavailable)
        panel.append(el("small", t("Pool history is unavailable. Showing RAM measurements.")), button("Retry", () => {complete = false; void readRange();}));
    } catch {
      if (panel.isConnected && !panel.querySelector(".avm-metric-error")) {
        if (!complete) panel.replaceChildren();
        panel.append(el("p", t("Could not refresh measurements."), "avm-metric-error"),
          button("Retry", () => void readRange()));
      }
    } finally {
      loading = false;
    }
  }
  panel.append(el("p", t("Loading measurements.")));
  void readRange();
  refreshOverview = async () => {
    if (!settings.enabled || !settings.monitoring || document.hidden ||
        panel.contains(document.activeElement) || Date.now() - lastRead < settings.sampleSeconds * 1000) return;
    await readRange();
  };
}
let refreshOverview: () => Promise<void>;
setInterval(() => {
  if (!busy && metricPanel && refreshOverview) void refreshOverview();
  if (!document.hidden && !busy && taskView) void refreshTasks(taskView);
}, 3000);
void action(load);
export {};
