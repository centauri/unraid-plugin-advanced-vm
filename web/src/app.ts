import {recordWorkspace, rememberRecordPosition, persistRecordPosition, savedRecordPosition, restoreRecordPosition} from "./host-records";
import {componentFacts, componentSettings} from "./component-settings";
import {capacityText} from "./capacity";
import {hostViews, vmViews, readRoute, routeHash, type Location} from "./navigation";
import {hardwareEditors, runtimeHardware, cpuFeatureEditor} from "./hardware-editor";
import { powerControls } from "./power";
import {installationWizard} from "./wizard";
import {usbEditor} from "./usb";
import {bootEditor} from "./boot-order";
import {cloneEditor} from "./clone";
import { identityEditor, consoleMenu, inlineConsole } from "./vm-controls";
import { readWhileOpen } from "./live-read";
import { memoryReporting } from "./memory-reporting";
import { inventoryRow } from "./inventory-row";
import { overviewTelemetry, type VMUsage } from "./overview-telemetry";
import { vmSummary } from "./vm-summary";
import { performance, type Sample } from "./performance";
import { sectionMenu, sectionSlug } from "./sections";
import { maintenanceView } from "./maintenance";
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
import { centralScheduleLink, vmSchedulerItem, vmSchedules, isVMScheduleKind, selectedSchedulerItem, selectSchedulerItem, vmScheduleItem, type SchedulerSelection } from "./schedule-selection";
import { backupScheduler } from "./backup-scheduler";
import { backupView } from "./backups";
import { snapshotView } from "./snapshots";
import { numaLayout, preparePlatform, gpuGroups, hardwareView } from "./hardware";
import { comparison, operationEditor } from "./operations";
import { assignmentEditor } from "./saved-hardware";
import {diskSources, type DiskSelection} from "./disk-workspace";
import type { TaskProtection } from "./task-protection";
import { currentDeviceKey, type TaskDevice } from "./task-device";
import { deviceWorkspace } from "./devices";
// SPDX-License-Identifier: GPL-2.0-only
import type { Plan, VM, Settings, Job, HostHardware } from "./types";
import { boot, t } from "./i18n";
import { el, button, field, input, select } from "./dom";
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
function openLinkedNativeTab() {
  if (boot.view || !readRoute(location.hash)) return;
  const panel = root.closest("#displaybox > [role=tabpanel]");
  const host = panel?.parentElement;
  if (!panel || !host) return;
  // Unraid pairs these controls by position. Native panel IDs can repeat
  // when the VMs page also includes an untitled section.
  const panels = Array.from(host.querySelectorAll(":scope > [role=tabpanel]"));
  const tabs = host.querySelectorAll<HTMLButtonElement>(":scope > .tabs button[role=tab]");
  const control = tabs[panels.indexOf(panel)];
  if (tabs.length === panels.length && control?.getAttribute("aria-selected") === "false") control.click();
}
// The deferred bundle runs after Unraid has applied its remembered tab.
openLinkedNativeTab();
let vms: VM[] = [];
let hardware: HostHardware | undefined;
let hardwareRead: Promise<HostHardware> | undefined;
let hardwareAt = 0;
function liveCadence() {
  return settings.enabled && settings.monitoring ? Math.max(60, settings.sampleSeconds) * 1000 : 0;
}
let settings: Settings;
let selected: VM | undefined;
let missingSnapshotRoute: Location | undefined;
let inventoryLoaded = false;
let view = boot.view || "Overview";
let tab = "Overview";
let hardwareSection = "Processor";
const maintenanceSelection = new Set<string>();
const resourceSelection = { key: "" };
let deviceSelection = { vm: "", Storage: "", Network: "" };
let diskEntry: DiskSelection | undefined;
let taskReturn: {id: string; vm: string; activity: boolean; device?: TaskDevice; protection?: TaskProtection; key: string} | undefined;
function sameDisk(vm: VM, key: string) {
  const sources = diskSources(vm, key.slice(5));
  if (!diskEntry || diskEntry.vm !== vm.uuid || diskEntry.key !== key)
    diskEntry = {vm:vm.uuid, key, sources};
  return sources.length > 0 && JSON.stringify(sources) === JSON.stringify(diskEntry.sources);
}
const templateSelection = { key: "" },
  transferSelection = { key: "" };
let showScheduler = false;
const schedulerSelection: SchedulerSelection = {key:"new", owners:{}};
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
const main = el("main");
let content: HTMLElement = main;
root.append(header, nav, message, main);

function currentRoute(): Location {
  if (missingSnapshotRoute) return missingSnapshotRoute;
  if (!selected) {
    if (view === "Backups") return {view, item:showScheduler ? "scheduler:" + selectedSchedulerItem(schedulerSelection) : hostBackupSelection.key};
    if (view === "Settings") return {view, item:sectionSlug(settingsSection)};
    if (view === "Import / Export") return {view, item:transferSelection.key || "files"};
    if (view === "Tasks") return {view, item:hostTaskSelection.key};
    return {view, item:view === "Storage and network" ? resourceSelection.key : undefined};
  }
  let item: string | undefined;
  if (tab === "Hardware") item = sectionSlug(hardwareSection);
  if ((tab === "Network" || tab === "Storage") && deviceSelection.vm === selected.uuid)
    item = deviceSelection[tab];
  if (tab === "Backups" && recoverySelection.vm === selected.uuid) item = recoverySelection.Backups.key;
  if (tab === "Snapshots" && recoverySelection.vm === selected.uuid) item = recoverySelection.Snapshots.key;
  if (tab === "Automation" && automationSelection.vm === selected.uuid) item = automationSelection.key;
  if (tab === "Activity" && vmTaskSelection.vm === selected.uuid) item = vmTaskSelection.key;
  return {view, vm:selected.uuid, tab, item};
}
let initialized = false, drawing = false, restoring = false;
const visitPrefix = Date.now().toString(36) + "-";
let visitNumber = 0;
function rememberEntry(event?: Event) {
  if (!initialized || restoring) return;
  history.replaceState({...history.state, avm:{recordPosition:rememberRecordPosition(), backupFilter:{...backupFilter}, disk:diskEntry, taskReturn, view, query, stateFilter, groupFilter, resource:resourceSelection.key, focus:(event?.target as HTMLElement)?.closest("[data-nav-focus]")?.getAttribute("data-nav-focus"), y:window.scrollY}}, "");
}
function taskOrigin() {
  if (!taskReturn) return;
  const route = currentRoute();
  const area = taskReturn.protection?.area || taskReturn.device?.area;
  if (route.item !== taskReturn.key) return;
  if (route.vm === taskReturn.vm && route.tab === area) return taskReturn;
  if (!selected && area === "Backups" && view === "Backups" && backupFilter.vmId === taskReturn.vm) return taskReturn;
}
function syncRoute(replace = false) {
  if (!initialized || drawing || (restoring && !location.hash.startsWith("#avm/"))) return;
  taskReturn = taskOrigin();
  const hash = routeHash(currentRoute());
  const workspace = recordWorkspace(main);
  const records = !!workspace;
  if (hash !== location.hash) {
    const entry = records ? ((replace || restoring) && history.state?.avmRecord || visitPrefix + ++visitNumber) : undefined;
    const state = {...history.state, avmRecord:entry, avm:{backupFilter:{...backupFilter}, disk:diskEntry, taskReturn, view, query, stateFilter, groupFilter, resource:resourceSelection.key, y:records ? window.scrollY : 0}};
    if (replace || restoring) history.replaceState(state, "", hash);
    else history.pushState(state, "", hash);
  } else if (records && !history.state?.avmRecord) {
    history.replaceState({...history.state, avmRecord:visitPrefix + ++visitNumber}, "");
  } else if (!selected && view === "Backups" &&
             (history.state?.avm?.backupFilter?.vmId !== backupFilter.vmId ||
              history.state?.avm?.backupFilter?.query !== backupFilter.query)) {
    history.replaceState({...history.state, avm:{...history.state?.avm, backupFilter:{...backupFilter}}}, "");
  } else if (diskEntry && selected?.uuid === diskEntry.vm && currentRoute().item === diskEntry.key &&
             JSON.stringify(history.state?.avm?.disk) !== JSON.stringify(diskEntry)) {
    history.replaceState({...history.state, avm:{...history.state?.avm, disk:diskEntry}}, "");
  }
  if (workspace) workspace.dataset.visit = history.state?.avmRecord || "";
}
function restoreRoute() {
  const route = readRoute(location.hash);
  const saved = history.state?.avm;
  const position = savedRecordPosition();
  missingSnapshotRoute = undefined;
  diskEntry = saved?.disk;
  taskReturn = saved?.taskReturn;
  query = saved?.query || "";
  stateFilter = saved?.stateFilter || "All states";
  groupFilter = saved?.groupFilter || "All groups";
  resourceSelection.key = saved?.resource || "";
  backupFilter.vmId = saved?.backupFilter?.vmId || "";
  backupFilter.query = saved?.backupFilter?.query || "";
  showScheduler = !route?.vm && route?.view === "Backups" && (route.item === "scheduler" || !!route.item?.startsWith("scheduler:"));
  if (showScheduler) selectSchedulerItem(schedulerSelection, route?.item?.slice("scheduler:".length) || "new");
  selected = route?.vm ? vms.find(v => v.uuid.toLowerCase() === route.vm) : undefined;
  view = route?.vm && ["Storage and network", "Backups", "Tasks"].includes(saved?.view) ? saved.view : route?.view || boot.view || "Overview";
  tab = route?.tab || "Overview";
  if (selected && tab === "Hardware") hardwareSection = route?.item || "Processor";
  if (!selected && view === "Settings") settingsSection = route?.item || "General";
  if (route?.vm && !selected) {
    if (route.tab === "Snapshots" && route.item !== "policy") {
      missingSnapshotRoute = route;
    } else if (route.tab === "Activity" && route.item) {
      // The per-VM view is gone. The exact journal entry still lives in Tasks.
      view = "Tasks";
    } else {
      notify("This VM is no longer available.", true);
    }
    const kind = route.tab === "Snapshots" && route.item === "policy" ? "snapshot" : route.tab === "Automation" ? route.item : undefined;
    if (isVMScheduleKind(kind)) {
      view = "Backups";
      showScheduler = true;
      selectSchedulerItem(schedulerSelection, vmSchedules[kind].section + ":" + route.vm);
    } else if (route.tab === "Backups" && route.item?.startsWith("set:")) {
      view = "Backups";
      backupFilter.vmId = route.vm;
      backupFilter.query = "";
    }
  }
  if (selected && (tab === "Network" || tab === "Storage")) {
    deviceSelection = {vm:selected.uuid, Network:"", Storage:"", [tab]:tab === "Network" && route?.item?.startsWith("nic:") ? route.item.toLowerCase() : route?.item || ""};
  } else if (selected && tab === "Snapshots") {
    selectRecoveryVM(selected);
    recoverySelection.Snapshots.key = route?.item || "";
  } else if (selected && tab === "Backups") {
    selectRecoveryVM(selected);
    recoverySelection.Backups.key = route?.item || "";
  } else if (!selected && view === "Backups" && !showScheduler) {
    hostBackupSelection.key = route?.item || "";
  } else if (selected && tab === "Automation") {
    automationSelection = {vm:selected.uuid, key:route?.item || "backup"};
  } else if (!selected && view === "Import / Export") {
    transferSelection.key = route?.item || "files";
  } else if (!selected && view === "Tasks") {
    hostTaskSelection.key = route?.item || "";
  } else if (selected && tab === "Activity") {
    vmTaskSelection = {vm:selected.uuid, key:route?.item || ""};
  } else if (!selected && view === "Storage and network") resourceSelection.key = route?.item || "";
  restoring = true;
  try {
    // A settings form owns the drafts across all of its categories.
    const form = !selected && view === "Settings" ? main.querySelector(".avm-settings") : null;
    const choices = Array.from(form?.querySelectorAll<HTMLButtonElement>("[data-section-key]") || []);
    const choice = choices.find(b => sectionSlug(b.dataset.sectionKey!) === sectionSlug(settingsSection)) || choices[0];
    if (choice) {
      if (!choice.hasAttribute("aria-current")) choice.click();
      settingsSection = choice.dataset.sectionKey!;
      syncRoute(true);
    } else render();
  } finally { restoring = false; }
  const workspace = recordWorkspace(main);
  if (workspace && position) { restoreRecordPosition(workspace, position, saved?.focus); return; }
  if (Number.isFinite(saved?.y)) requestAnimationFrame(() => {
    if (typeof saved.focus === "string") {
      const target = root.querySelector<HTMLElement>('[data-nav-focus="' + CSS.escape(saved.focus) + '"]');
      if (target) {
        const devices = target.closest<HTMLDetailsElement>(".avm-summary-devices > details");
        if (devices) devices.open = true;
        target.focus({preventScroll:true});
      }
    } else if (selected && (tab === "Network" || tab === "Storage")) {
      const rail = main.querySelector(".avm-vm-context");
      const control = rail?.querySelector<HTMLElement>(".avm-section-choice[aria-current]");
      const picker = rail?.querySelector<HTMLSelectElement>(".avm-device-picker");
      (control?.offsetWidth ? control : picker)?.focus({preventScroll:true});
    }
    window.scrollTo(0, saved.y);
  });
}
let traversal = 0;
let unavailableDeviceRoute = "";
let unreadScheduleRoute = "";
async function traverseRoute() {
  openLinkedNativeTab();
  if (!initialized) return;
  // At popstate the address belongs to the incoming entry, but the DOM and
  // scroll position still belong to the outgoing record.
  rememberRecordPosition({departing:true});
  const hash = location.hash;
  const request = ++traversal;
  if (["Network", "Storage"].includes(readRoute(hash)?.tab || "")) {
    try {
      const inventory: VM[] = await api("vms");
      if (location.hash !== hash || request !== traversal) return;
      vms = inventory;
      unavailableDeviceRoute = "";
    } catch {
      if (location.hash !== hash || request !== traversal) return;
      unavailableDeviceRoute = hash;
      notify("Could not refresh the VM inventory.", true);
    }
  }
  const route = readRoute(hash);
  const scopedSchedule = (route?.tab === "Automation" && isVMScheduleKind(route.item)) ||
    (route?.tab === "Snapshots" && route.item === "policy") ||
    (route?.view === "Backups" && route.item?.startsWith("scheduler:") &&
      !!vmSchedulerItem(route.item.slice("scheduler:".length)));
  if (scopedSchedule || route?.item?.startsWith("schedule") ||
      (route?.tab === "Automation" && (!route.item || route.item === "backup"))) {
    try {
      const [latest, inventory] = await Promise.all([api("settings"), scopedSchedule ? api("vms") : undefined]);
      if (location.hash !== hash || request !== traversal) return;
      settings = latest;
      if (inventory) vms = inventory;
      unreadScheduleRoute = "";
    } catch {
      if (location.hash !== hash || request !== traversal) return;
      unreadScheduleRoute = hash;
    }
  }
  if (request === traversal && location.hash === hash) restoreRoute();
}
window.addEventListener("popstate", traverseRoute);
// Keep scroll-only changes in RAM, including when the browser Back button is used.
let scrollFrame = 0;
window.addEventListener("scroll", () => {
  if (scrollFrame || !history.state?.avmRecord) return;
  const entry = history.state.avmRecord;
  scrollFrame = requestAnimationFrame(() => {
    scrollFrame = 0;
    if (history.state?.avmRecord === entry) rememberRecordPosition();
  });
}, {capture:true, passive:true});
// Persist settled positions to the browser history entry for a hard reload.
let settleFrame = 0;
function settleRecordPosition() {
  if (settleFrame || !history.state?.avmRecord) return;
  const entry = history.state.avmRecord;
  settleFrame = requestAnimationFrame(() => {
    settleFrame = 0;
    if (history.state?.avmRecord === entry) persistRecordPosition();
  });
}
root.addEventListener("toggle", settleRecordPosition, true);
window.addEventListener("scrollend", settleRecordPosition, true);
window.addEventListener("pagehide", () => {
  if (history.state?.avmRecord) rememberEntry();
});
root.addEventListener("click", rememberEntry, true);
root.addEventListener("change", rememberEntry, true);
for (const [name, , title] of hostViews) {
  const item = button(title, () => {
    if (name === "Overview" && view === name && !selected && !missingSnapshotRoute) return;
    missingSnapshotRoute = undefined;
    selected = undefined;
    view = name;
    showScheduler = false;
    render();
  });
  item.disabled = true;
  item.dataset.hostView = name;
  nav.append(item);
}
function renderNav() {
  const current = selected ? "Overview" : view;
  for (const item of nav.querySelectorAll("button")) {
    item.disabled = !initialized;
    const active = item.dataset.hostView === current;
    item.classList.toggle("active", active);
    item.setAttribute("aria-current", active ? "page" : "false");
    if (active && nav.scrollWidth > nav.clientWidth) {
      const bar = nav.getBoundingClientRect(), link = item.getBoundingClientRect();
      if (link.left < bar.left) nav.scrollLeft += link.left - bar.left;
      else if (link.right > bar.right) nav.scrollLeft += link.right - bar.right;
    }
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
  drawing = true;
  try { draw(); } finally { drawing = false; }
  syncRoute();
}
function draw() {
  content = main;
  taskView = undefined;
  metricPanel = undefined;
  renderNav();
  content.replaceChildren();
  if (!settings) {
    content.append(card("Loading", "Reading the local service."));
    return;
  }
  if (missingSnapshotRoute) {
    const origin = taskOrigin();
    const panel = card("Snapshot timeline unavailable", inventoryLoaded
      ? "This VM is no longer available. Its snapshot timeline cannot be opened."
      : "Could not refresh the VM inventory.");
    panel.setAttribute("role", "status");
    if (origin) panel.append(button("Back to task", () => {
      missingSnapshotRoute = undefined;
      view = "Tasks";
      hostTaskSelection.key = origin.id;
      render();
    }));
    content.append(panel);
    return;
  }
  if (unreadScheduleRoute && unreadScheduleRoute === location.hash && routeHash(currentRoute()) === location.hash) {
    content.append(el("p", t("Could not read the current backup schedules.")),
      button("Retry", () => void traverseRoute()));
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
      content.append(resourceOverview(resourceSelection, (id, area, key, source) => void action(async () => {
        const origin = location.hash;
        const current: VM[] = await api("vms");
        if (selected || view !== "Storage and network" || origin !== location.hash) return;
        const vm = current.find(x => x.uuid.toLowerCase() === id);
        if (!vm || vm.error) throw Error(t("VM unavailable"));
        const deviceKeys = [vm.active, vm.saved].flatMap(d => d ? [
          ...(d.disks || []).map(x => "disk:" + x.target),
          ...(d.optical || []).map(x => "optical:" + x.target),
          ...(d.otherStorage || []).map(x => "other:" + x.target),
          ...(d.nics || []).map(x => "nic:" + x.mac.toLowerCase()),
        ] : []);
        const match = deviceKeys.find(k => (area === "Network" ? k.toLowerCase() : k) === key);
        if (!match || (source && !diskSources(vm, key.slice(5)).includes(source))) throw Error(t("The device has changed. Refresh the resource overview."));
        unavailableDeviceRoute = "";
        vms = current;
        diskEntry = source ? {vm:vm.uuid, key, sources:diskSources(vm,key.slice(5)), poolSource:source} : undefined;
        selected = vm;
        tab = area;
        deviceSelection = { vm: vm.uuid, Storage: "", Network: "" };
        deviceSelection[area] = match;
        render();
      }), (initial) => syncRoute(initial)));
      break;
    case "Settings":
      renderSettings();
      break;
    case "Maintenance":
      content.append(maintenanceView(maintenanceSelection, liveCadence(), async (job) => {
        selected = undefined; view = "Tasks"; hostTaskSelection.key = job.id; await load();
      }));
      break;
    case "Tasks":
      renderTasks();
      break;
    case "Backups":
      if (showScheduler)
        content.append(backupScheduler(vms, settings, schedulerSelection, saveVMPolicy, action,
          openVMProtection, syncRoute, () => { showScheduler = false; render(); }));
      else {
        const origin = taskOrigin();
        if (origin) content.append(button("Back to task", () => {
          hostTaskSelection.key = origin.id; view = "Tasks"; render();
        }));
        content.append(backupWorkspace());
      }
      break;
    case "Import / Export":
      content.append(transferView(transferSelection, showSubmittedTask, vms, settings.transferDirectory || "", () => syncRoute()));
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
  const monitoring = settings.enabled && settings.monitoring;
  const section = el("section", "", "avm-inventory");
  const heading = el("header", "", "avm-inventory-heading");
  const summary = el("div");
  const title = el("h2", t("Virtual machines"));
  title.append(el("span", String(vms.length), "avm-inventory-total"));
  const counts = el("div", "", "avm-inventory-counts");
  const running = vms.filter(vm => vm.state === "running").length;
  const attention = tasks.filter(job => ["failed", "partial", "recovery_required"].includes(job.state)).length;
  counts.append(el("span", running + " " + t("Running")),
    el("span", (taskError ? "—" : attention) + " " + t("Tasks needing attention")));
  summary.append(title, counts);
  const wizard = el("div");
  wizard.id = "avm-inventory-wizard";
  const create = button("Create VM from installation media", () => {
    if (wizard.childElementCount) wizard.replaceChildren();
    else wizard.append(installationWizard(settings, vms, showSubmittedTask));
    create.setAttribute("aria-expanded", String(!!wizard.childElementCount));
  });
  create.setAttribute("aria-expanded", "false");
  create.setAttribute("aria-controls", wizard.id);
  const actions = el("div", "", "avm-inventory-actions");
  actions.append(button("Refresh", () => action(load)), create);
  heading.append(summary, actions);
  section.append(heading, wizard);
  let latest = new Map<string, VMUsage>();
  const rows = new Map<string, ReturnType<typeof inventoryRow>>();
  if (monitoring) section.append(overviewTelemetry(settings.sampleSeconds, readings => {
    latest = readings;
    for (const [id, row] of rows) row.update(latest.get(id));
  }));
  else {
    const note = el("p", "", "avm-inventory-note");
    note.append(el("strong", t("Monitoring disabled")), " · ",
      t("Background statistics collection is stopped. Use Refresh for current VM state."));
    section.append(note);
  }
  const filters = el("div", "", "avm-inventory-filters");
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
  states.setAttribute("aria-label", t("Status"));
  groups.setAttribute("aria-label", t("Group"));
  filters.append(search, states, groups);
  const table = el("table", "", "avm-inventory-table");
  table.classList.toggle("avm-has-readings", monitoring);
  table.setAttribute("aria-label", t("Virtual machines"));
  const head = table.createTHead().insertRow();
  const columns = ["Virtual machine", "Status", monitoring ? "CPU" : "Virtual CPUs",
    monitoring ? "Unraid memory usage" : "Assigned memory"];
  if (monitoring) columns.push("Network traffic");
  for (const text of columns) {
    const th = el("th", t(text));
    th.scope = "col";
    head.append(th);
  }
  const body = table.createTBody();
  section.append(filters, table);
  content.append(section);
  function renderRows() {
    rows.clear();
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
      const row = inventoryRow(vm, settings.organization[vm.uuid]?.group, settings, favorites.has(vm.uuid), () => {
        hardwareSection = "Processor";
        selected = vm;
        tab = "Overview";
        render();
      }, () => {
        if (favorites.has(vm.uuid)) favorites.delete(vm.uuid);
        else favorites.add(vm.uuid);
        try { localStorage.setItem("avm.favorites", JSON.stringify([...favorites])); } catch {}
        renderRows();
        rows.get(vm.uuid)?.favorite.focus({preventScroll:true});
      });
      rows.set(vm.uuid, row);
      body.append(row.element);
      row.update(latest.get(vm.uuid));
    }
    if (!filtered.length) {
      const cell = body.insertRow().insertCell();
      cell.colSpan = columns.length;
      cell.textContent = t("No matching virtual machines");
    }
  }
  renderRows();
}
function selectRecoveryVM(vm: VM) {
  if (recoverySelection.vm !== vm.uuid)
    recoverySelection = { vm: vm.uuid, Snapshots: {key: ""}, Backups: {key: ""} };
}

async function saveVMPolicy(next: Settings, onSaved?: () => void) {
  const origin = location.hash;
  const originPage = showScheduler && !selected ? main.querySelector(".avm-scheduler") : null;
  const result = await saveSettings(next);
  settings = await api("settings");
  if (location.hash !== origin || (originPage && !originPage.isConnected)) return;
  const position = originPage ? rememberRecordPosition() : undefined;
  onSaved?.();
  if (onSaved) syncRoute(true);
  const focus = document.activeElement instanceof HTMLElement ? document.activeElement.dataset.navFocus : undefined;
  const scroll = window.scrollY;
  notify(result.changed ? "Settings saved" : "No changes to save");
  render();
  const schedulePage = position && main.querySelector<HTMLElement>(".avm-scheduler");
  if (position && schedulePage) {
    restoreRecordPosition(schedulePage, position, focus);
  } else if (focus) {
    root.querySelector<HTMLElement>('[data-nav-focus="' + CSS.escape(focus) + '"]')?.focus({preventScroll:true});
    window.scrollTo(0, scroll);
  }
}

function openVMProtection(vm: VM, key: string, area: "Backups" | "Automation" = "Backups") {
  const origin = location.hash;
  void action(async () => {
    const [inventory, scheduleSettings]: [VM[], Settings | undefined] = await Promise.all([
      api("vms"), area === "Automation" || key.startsWith("schedule:") ? api("settings") : Promise.resolve(undefined),
    ]);
    if (origin !== location.hash || selected) return;
    if (scheduleSettings) settings = scheduleSettings;
    const owner = inventory.find(item => item.uuid === vm.uuid);
    if (!owner || owner.error) throw Error(t("This VM is no longer available."));
    vms = inventory;
    selected = owner;
    view = "Backups";
    tab = area;
    if (area === "Automation") automationSelection = {vm:owner.uuid, key};
    else {
      selectRecoveryVM(owner);
      recoverySelection.Backups.key = key;
    }
    render();
  });
}

function openScheduler(key = "new") {
  selected = undefined;
  view = "Backups";
  showScheduler = true;
  selectSchedulerItem(schedulerSelection, key);
  render();
}

function openBackupManagement(vm: VM, key: string) {
  if (key.startsWith("schedule:")) {
    openScheduler(key.slice("schedule:".length));
    return;
  }
  showScheduler = false;
  selected = undefined;
  view = "Backups";
  backupFilter.vmId = vm.uuid.toLowerCase();
  backupFilter.query = "";
  hostBackupSelection.key = key;
  render();
}

function backupWorkspace(vm?: VM, navigationSlot?: HTMLElement) {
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
    selectionChanged: replace => syncRoute(replace),
    switchView: (target, key) => vm ? openBackupManagement(target, key) : openVMProtection(target, key),
    openScheduler: () => openScheduler(),
    openSettings: section => {
      selected = undefined;
      settingsSection = section;
      view = "Settings";
      render();
    },
    openTask:(target,id)=>{
      selected=target;view="Overview";tab="Activity";
      vmTaskSelection={vm:target.uuid,key:id};render();
    },
  }, tasks, backupFilter, vm, navigationSlot);
}

function renderVM(vm: VM) {
  const top = el("div", "", "avm-toolbar avm-vm-heading");
  const crumb = el("nav", "", "avm-breadcrumb");
  crumb.setAttribute("aria-label", t("Breadcrumb"));
  const sourceTask = taskOrigin();
  crumb.append(button(sourceTask ? "Back to task" : view === "Tasks" ? "Back to Tasks" : view === "Backups" ? "Back to backup center" : view === "Storage and network" ? "Back to storage and network" : "Back to overview", () => {
      if (sourceTask) {
        if (sourceTask.activity) {
          vmTaskSelection = {vm:vm.uuid, key:sourceTask.id};
          tab = "Activity";
        } else {
          hostTaskSelection.key = sourceTask.id;
          selected = undefined;
          view = "Tasks";
        }
        render();
        return;
      }
      const kind = tab === "Snapshots" && recoverySelection.Snapshots.key === "policy" ? "snapshot" : tab === "Automation" ? automationSelection.key : undefined;
      if (view === "Tasks" && tab === "Activity") hostTaskSelection.key = vmTaskSelection.key;
      if (view === "Backups" && isVMScheduleKind(kind)) {
        openScheduler(vmSchedules[kind].section + ":" + vm.uuid);
        return;
      }
      if (view === "Backups" && tab === "Backups") {
        openBackupManagement(vm, recoverySelection.Backups.key);
        return;
      }
      selected = undefined;
      render();
    }), el("span", "›"), el("span", vm.name), el("span", "›"),
    el("span", t(vmViews.find(([name]) => name === tab)![2])));
  crumb.lastElementChild?.setAttribute("aria-current", "page");
  content.append(crumb);
  const name = el("div", "", "avm-vm-name");
  const state = el("span", t(vm.state), "avm-badge avm-power-state");
  state.dataset.state = vm.state;
  state.title = t("Power state");
  name.append(el("h2", vm.name), state);
  const heading = el("div", "", "avm-vm-title");
  heading.append(name);
  if (tab === "Overview") {
    const meta = el("div", "", "avm-vm-meta");
    meta.append(el("span", boot.host || t("Local host")));
    if (vm.uptimeSeconds !== undefined && vm.active) {
      const minutes = Math.floor(vm.uptimeSeconds / 60), days = Math.floor(minutes / 1440);
      const format = (value: number, unit: string) => new Intl.NumberFormat(boot.locale, {style:"unit", unit, unitDisplay:"short"}).format(value);
      const hours = Math.floor(minutes / 60) % 24;
      const time = [days && format(days, "day"), hours && format(hours, "hour"), format(minutes % 60, "minute")].filter(Boolean).join(" ");
      meta.append(el("span", t("VM uptime") + " · " + time));
    }
    heading.append(meta);
  }
  top.append(heading);
  const console = el("a", t("Native VM Manager"));
  console.href = "/VMs";
  const nativeEditor = (label: string) => {
    const link = el("a", t(label));
    link.href = "/VMs/UpdateVM?uuid=" + encodeURIComponent(vm.uuid);
    return link;
  };
  const native = el("details", "", "avm-native-menu");
  native.append(el("summary", t("Unraid tools")));
  const nativeLinks = el("div", "", "avm-console-options");
  nativeLinks.append(nativeEditor("Edit full VM configuration in Unraid"), console);
  native.append(nativeLinks);
  native.addEventListener("keydown", event => {
    if (event.key === "Escape" && native.open) {
      native.open = false;
      native.querySelector("summary")!.focus();
    }
  });
  async function controlSubmitted(job:{id:string}) {
    if(!selected || selected.uuid!==vm.uuid) return;
    vmTaskSelection={vm:vm.uuid,key:job.id};
    tab="Activity";
    pendingControl={vm:vm.uuid,job:job.id};
    await load();
  }
  const actions = el("div", "", "avm-vm-actions");
  actions.append(powerControls(vm,settings,vms,tasks,async () => {
    const fresh: VM[] = await api("vms");
    vms=fresh;
    if(selected?.uuid===vm.uuid){selected=fresh.find(v=>v.uuid===vm.uuid);render();}
  },id=>{
    if(selected?.uuid!==vm.uuid)return;
    vmTaskSelection={vm:vm.uuid,key:id};tab="Activity";render();
  }),consoleMenu(vm,()=>{tab="Console";render();}), native);
  top.append(actions);
  content.append(top);
  if (vm.error) {
    content.append(card("VM unavailable", vm.error));
    return;
  }
  const layout = el("div", "", "avm-vm-workspace");
  if (tab === "Backups") layout.classList.add("avm-vm-backups");
  const tabs = el("nav", "", "avm-vm-rail");
  tabs.setAttribute("aria-label", t("VM sections"));
  const compact = el("select", "", "avm-section-picker");
  compact.setAttribute("aria-label", t("VM sections"));
  function openSection(section: string) {
    if (tab !== section) { tab = section; render(); }
  }
  compact.onchange = () => openSection(compact.value);
  for (const [section, , title] of vmViews) {
    if (section === "Console" && tab !== section) continue;
    const item = button(title, () => openSection(section));
    if (tab === section) item.setAttribute("aria-current", "page");
    const option = el("option", t(title));
    option.value = section;
    option.selected = tab === section;
    compact.append(option);
    tabs.append(item);
  }
  tabs.prepend(compact);
  const rail = el("aside", "", "avm-vm-context");
  rail.append(tabs);
  const body = el("div", "", "avm-vm-body");
  const navigationSlot = el("div", "", "avm-vm-items");
  rail.append(navigationSlot);
  if (["Snapshots","Backups","Automation","Activity"].includes(tab))
    body.classList.add("avm-component-page", "avm-record-page");
  layout.append(rail, body);
  content.append(layout);
  content = body;
  if (tab==="Console") {
    content.append(inlineConsole(vm,()=>{tab="Overview";render();}));
  } else if (tab === "Overview") {
    content.append(overviewTelemetry(settings.sampleSeconds, undefined, {vm, settings}));
    content.append(vmSummary(vm, organization(vm), liveCadence(), identityEditor(vm,settings,controlSubmitted),(area,part)=>{
      tab = area;
      if (area === "Hardware" && part) hardwareSection = part;
      if (part && (area === "Storage" || area === "Network")) {
        deviceSelection = { vm:vm.uuid, Storage:"", Network:"", [area]:part };
        diskEntry = area === "Storage" ? {vm:vm.uuid, key:part, sources:diskSources(vm,part.slice(5))} : undefined;
        unavailableDeviceRoute = "";
      }
      render();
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
      return componentSettings(items);
    }
    function assignment(section: "Processor" | "Memory") {
      return assignmentEditor(vm, settings, section, fresh => {
        vm = fresh;
        refreshFacts();
        selected = fresh;
        vms = vms.map(item => item.uuid === fresh.uuid ? fresh : item);
      }, id => {
        vmTaskSelection = {vm:vm.uuid, key:id};
        tab = "Activity";
        render();
      });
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
    const categories = [
          {
            title: "Processor",
            icon: "microchip",
            detail: d.vcpus + " vCPU",
            open: () =>
              panel(
                assignment("Processor"),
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
                assignment("Memory"),
                memoryReporting(vm, settings).box,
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
        ];
    let refreshFacts = () => {};
    const hardwareMenu = sectionMenu("Hardware sections", categories.map(category => ({
      ...category, open: () => {
        const section = el("section", "", "avm-component-detail");
        const header = el("header", "", "avm-component-header");
        header.append(el("h3",t(category.title)));
        const facts = el("div");
        refreshFacts = () => {
          const observed = vm.active || vm.saved;
          const info: [string,string | undefined][] = category.title === "Processor"
            ? [["Virtual CPUs",String(observed.vcpus)],["Maximum virtual CPUs",observed.maxVcpus?.toString()],["CPU mode",observed.cpuMode]]
            : category.title === "Memory"
            ? [["Assigned memory",capacityText(observed.memoryKiB*1024)],["Configured memory",capacityText(vm.saved.memoryKiB*1024)]]
            : [];
          facts.replaceChildren(componentFacts(info));
        };
        refreshFacts();
        header.append(facts);
        const editor = category.open();
        section.append(header, editor.classList.contains("avm-hardware-fields") ? componentSettings([editor]) : editor);
        return section;
      },
    })), hardwareSection,
        (name, initial) => {
          hardwareSection = name;
          syncRoute(initial);
        },
        true,
      );
    hardwareMenu.classList.add("avm-component-page");
    navigationSlot.append(hardwareMenu.querySelector(".avm-section-menu")!);
    content.append(hardwareMenu);
  } else if (tab === "Storage" || tab === "Network") {
    const area = tab;
    if (unavailableDeviceRoute && unavailableDeviceRoute === location.hash) {
      const route = location.hash;
      content.append(el("p", t("Could not refresh the VM inventory.")), button("Retry", () => action(async () => {
        const inventory: VM[] = await api("vms");
        if (location.hash !== route) return;
        vms = inventory;
        unavailableDeviceRoute = "";
        restoreRoute();
      })));
      return;
    }
    if (deviceSelection.vm !== vm.uuid)
      deviceSelection = { vm: vm.uuid, Storage: "", Network: "" };
    const devices = deviceWorkspace(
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
          syncRoute();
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
        (owner, key) => {
          if (taskReturn?.device && taskReturn.vm === owner.uuid && taskReturn.key === key &&
              currentDeviceKey(owner, taskReturn.device) !== key) return false;
          return !key.startsWith("disk:") || sameDisk(owner, key);
        },
        key => !!diskEntry?.poolSource && diskEntry.vm === vm.uuid && diskEntry.key === key && view === "Storage and network",
        (fresh, key, job) => {
          if (job.state === "succeeded" && job.plan.change.kind === "disk.relocate" &&
              job.plan.change.target === key.slice(5) && job.plan.before?.destination &&
              diskSources(fresh, key.slice(5)).every(path => path === job.plan.before?.destination)) {
            diskEntry = undefined;
            sameDisk(fresh, key);
            rememberEntry();
          }
          return sameDisk(fresh, key);
        },
        fresh => {
          const i = vms.findIndex(v => v.uuid === fresh.uuid);
          if (i >= 0) vms[i] = fresh;
          if (selected?.uuid === fresh.uuid) selected = fresh;
        },
      );
    const choices = devices.querySelector<HTMLElement>(".avm-section-menu");
    if (choices) navigationSlot.append(choices);
    content.append(devices);
  } else if (tab === "Snapshots" || tab === "Backups") {
    selectRecoveryVM(vm);
    if (tab === "Snapshots")
      content.append(
        snapshotView(
          vm,
          settings.enabled && settings.allowChanges,
          showSubmittedTask,
          recoverySelection.Snapshots,
          () => {
            const pane = el("section");
            pane.append(centralScheduleLink("snapshot", vm.uuid, openScheduler), scheduleEditor(vm, settings, saveVMPolicy, action, true));
            return pane;
          },
          {configured:!!settings.stateDirectory&&!!settings.backupDirectory,open:()=>{tab="Backups";render();}},
          syncRoute,
          () => {
            if (selected?.uuid !== vm.uuid || tab !== "Snapshots") return;
            missingSnapshotRoute = currentRoute();
            vms = vms.filter(item => item.uuid !== vm.uuid);
            selected = undefined;
            render();
          },
          navigationSlot,
        ),
      );
    else content.append(backupWorkspace(vm, navigationSlot));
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
        () => openBackupManagement(vm, vmScheduleItem(settings, vm.uuid)),
        openScheduler, syncRoute, navigationSlot,
      ),
    );
  } else if (tab === "Activity") {
    renderTasks(vm.uuid, navigationSlot);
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
function renderTasks(vmID?: string, navigationSlot?: HTMLElement) {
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
    syncRoute,
    (id, owner, target) => {
      if (!owner && !target) {
        selected = undefined;
        view = "Tasks";
        hostTaskSelection.key = id;
        render();
        return;
      }
      const origin = location.hash;
      void action(async () => {
        const inventory: VM[] = await api("vms");
        if (location.hash !== origin || panel !== taskView) return;
        if (target && "key" in target) {
          const vm = inventory.find(v => v.uuid.toLowerCase() === target.vm.toLowerCase());
          if ((!vm && target.area !== "Backups") || vm?.error) throw Error(t("This VM is no longer available."));
          taskReturn = {vm:target.vm.toLowerCase(), id, activity:!!vmID, key:target.key, protection:target};
          vms = inventory;
          selected = vm;
          if (vm) {
            selectRecoveryVM(vm);
            tab = target.area;
            recoverySelection[target.area].key = target.key;
          } else {
            view = "Backups";
            showScheduler = false;
            backupFilter.vmId = taskReturn.vm;
            backupFilter.query = "";
            hostBackupSelection.key = target.key;
          }
          render();
          return;
        }
        const device = target;
        const vm = inventory.find(v => v.uuid === owner?.uuid);
        if (!vm || vm.error) throw Error(t("This VM is no longer available."));
        if (device) {
          const key = currentDeviceKey(vm, device);
          if (!key) throw Error(t("The recorded device is missing, has changed or cannot be uniquely identified on this VM."));
          deviceSelection = {vm:vm.uuid, Storage:"", Network:"", [device.area]:key};
          diskEntry = device.area === "Storage" ? {vm:vm.uuid,key,sources:[device.source!]} : undefined;
          taskReturn = {vm:vm.uuid, id, activity:!!vmID, device, key};
          unavailableDeviceRoute = "";
          tab = device.area;
        } else {
          view = "Tasks";
          tab = "Activity";
          vmTaskSelection = {vm:vm.uuid, key:id};
        }
        vms = inventory;
        selected = vm;
        render();
      });
    },
    navigationSlot,
  );
  taskView = panel;
  content.append(panel.root);
  if (!vmID && !selection.key) panel.update(tasks, taskError);
  void refreshTasks(panel);
}
async function refreshTasks(panel: ReturnType<typeof activityView>) {
  if (refreshingTasks.has(panel)) return;
  refreshingTasks.add(panel);
  try {
    const latest = await panel.readRecent();
    if (panel !== taskView) return;
    const inventory = await panel.refreshOwners(latest);
    if (panel !== taskView) return;
    if (inventory) {
      vms = inventory;
      inventoryLoaded = true;
    }
    if (!latest) return;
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
    const focusFooter = document.activeElement?.closest(".avm-settings-actions") && mount.contains(document.activeElement);
    const y = window.scrollY;
    settings = latest;
    mount.replaceChildren(
      settingsView(
        latest,
        settingsSection,
        (name, initial) => {
          settingsSection = name;
          syncRoute(initial);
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
    if (focusFooter) {
      const feedback = mount.querySelector<HTMLElement>(".avm-settings-actions .avm-settings-pending");
      feedback?.focus({preventScroll:true});
      window.scrollTo(0, y);
    }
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
  if (results[1].status === "fulfilled") {
    vms = results[1].value;
    inventoryLoaded = true;
  }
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
  if (!initialized && settings) {
    initialized = true;
    restoreRoute();
  } else render();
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
      if (!savedPage && metricWindow === value) return;
      metricWindow = value;
      historyPage = undefined;
      redraw();
      metricPanel?.parentElement?.querySelector<HTMLButtonElement>('[aria-pressed="true"]')?.focus();
    }, !savedPage && metricWindow === value ? "active" : "");
    choice.setAttribute("aria-pressed", String(!savedPage && metricWindow === value));
    ranges.append(choice);
  }
  c.classList.add("avm-history");
  const historyHeader = el("div", "", "avm-history-header");
  historyHeader.append(c.querySelector("h2")!, ranges);
  c.prepend(historyHeader);
  if (settings.historyDirectory || settings.stateDirectory) {
    const loadSaved = (before = "") =>
      action(async () => {
        const result = await api("history", undefined, {
          vmId: vm.uuid,
          before,
        });
        if (!c.isConnected) return;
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
  if (controls.childElementCount) c.append(controls);
  metricPanel = el("div");
  c.append(metricPanel);
  const trends = performance(vm.uuid, settings.sampleSeconds);
  const feedback = el("div");
  c.append(feedback);
  function draw(target: HTMLElement, data: Sample[], bounds?: {start: string; end: string}) {
    const points = data.filter(s => s.data?.[vm.uuid] && Number.isFinite(Date.parse(s.at)));
    if (points.some(p => p.data[vm.uuid]["state.state"] !== 5)) {
      trends.update(points, bounds);
      if (trends.view.parentNode !== target) target.replaceChildren(trends.view);
    } else {
      target.replaceChildren(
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
      if (!poolUnavailable) feedback.replaceChildren();
      else if (!feedback.querySelector("[data-pool-retry]")) {
        feedback.replaceChildren(el("small", t("Pool history is unavailable. Showing RAM measurements.")), button("Retry", () => {complete = false; void readRange();}));
        feedback.firstElementChild?.setAttribute("data-pool-retry", "");
      }
    } catch {
      if (panel.isConnected && !feedback.querySelector(".avm-metric-error")) {
        if (!complete) panel.replaceChildren();
        feedback.replaceChildren(el("p", t("Could not refresh measurements."), "avm-metric-error"),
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
        Date.now() - lastRead < settings.sampleSeconds * 1000) return;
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
