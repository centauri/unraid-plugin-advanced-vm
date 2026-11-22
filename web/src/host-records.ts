// SPDX-License-Identifier: GPL-2.0-only
import { el } from "./dom";
import { t } from "./i18n";

// Keep the list's scroll container mounted when its rows or the detail pane change.
export function hostRecords(title: string) {
  const root = el("section", "", "avm-host-records");
  const heading = el("header", "", "avm-host-record-heading");
  heading.append(el("h2", t(title)));
  const layout = el("div", "", "avm-host-record-layout");
  const rail = el("aside", "", "avm-host-record-rail");
  const detail = el("div", "", "avm-host-record-detail avm-component-page avm-record-page");
  layout.append(rail, detail);
  root.append(heading, layout);
  return {root, heading, rail, detail};
}

export function recordWorkspace(parent: ParentNode = document) {
  return parent.querySelector<HTMLElement>(".avm-host-records, .avm-vm-backups");
}

function recordRail(root: HTMLElement) {
  return root.querySelector<HTMLElement>(".avm-host-record-rail, .avm-vm-items .avm-section-menu");
}

type Position = {y:number; rail:number; members?:number; open:string[]};
const positions = new Map<string,Position>();
function recordDisclosures(root: HTMLElement) {
  const detail = root.querySelector(".avm-host-record-detail, .avm-vm-body") || root;
  return detail.querySelectorAll<HTMLDetailsElement>("details");
}

export function openedRecordSections(root: HTMLElement) {
  return Array.from(recordDisclosures(root))
    .filter(f => f.open).map(f => f.querySelector("summary")?.textContent || "");
}
export function showRecordSections(root: HTMLElement, opened: string[]) {
  for (const fold of recordDisclosures(root))
    fold.open = opened.includes(fold.querySelector("summary")?.textContent || "");
}

function recordPosition(root: HTMLElement): Position {
  return {
    y: window.scrollY,
    rail: recordRail(root)?.scrollTop ?? 0,
    ...(root.querySelector(".avm-schedule-members") ? {members:root.querySelector(".avm-schedule-members")!.scrollTop} : {}),
    open: openedRecordSections(root),
  };
}

export function rememberRecordPosition({departing = false} = {}) {
  const workspace = recordWorkspace();
  const entry = workspace?.dataset.visit;
  if (!entry || !workspace || workspace.dataset.ready !== "true" || workspace.hasAttribute("data-restoring")) return;
  // A browser traversal switches history entries before the next editor has
  // finished loading. Its scroll events must never update the outgoing visit.
  if (!departing && entry !== history.state?.avmRecord) return;
  const position = recordPosition(workspace);
  positions.set(entry, position);
  if (positions.size > 160) positions.delete(positions.keys().next().value!);
  return position;
}

export function persistRecordPosition() {
  const position = rememberRecordPosition();
  if (!position || JSON.stringify(history.state?.avm?.recordPosition) === JSON.stringify(position)) return;
  history.replaceState({...history.state, avm:{...history.state.avm, recordPosition:position, y:position.y}}, "");
}

export function savedRecordPosition(): Position | undefined {
  return positions.get(history.state?.avmRecord) || history.state?.avm?.recordPosition;
}

export function restoreRecordPosition(workspace: HTMLElement, position: Position, focus?: string) {
  workspace.dataset.restoring = "";
  // The new response can be shorter than the outgoing record while loading.
  // Reserve room before layout so the browser cannot clamp a deep scroll to zero.
  if (workspace.dataset.ready !== "true" && position.y > 0) {
    workspace.style.minHeight = Math.ceil(position.y + window.innerHeight) + "px";
    window.scrollTo(0, position.y);
  }
  const events = new AbortController();
  const end = () => {
    workspace.style.removeProperty("min-height");
    delete workspace.dataset.restoring;
    events.abort();
  };
  // Respect scrolling or another selection while an inventory request is pending.
  for (const type of ["wheel","touchstart","pointerdown","keydown"])
    window.addEventListener(type, end, {once:true, passive:true, signal:events.signal});
  window.addEventListener("popstate", end, {once:true, signal:events.signal});
  function apply() {
    if (!workspace.isConnected || events.signal.aborted) { end(); return; }
    showRecordSections(workspace, position.open);
    if (focus) workspace.querySelector<HTMLElement>('[data-nav-focus="' + CSS.escape(focus) + '"]')?.focus({preventScroll:true});
    const rail = recordRail(workspace);
    if (rail) rail.scrollTop = position.rail;
    const members = workspace.querySelector(".avm-schedule-members");
    if (members && position.members !== undefined) members.scrollTop = position.members;
    end();
    window.scrollTo(0, position.y);
    persistRecordPosition();
  }
  if (workspace.dataset.ready === "true") requestAnimationFrame(apply);
  else workspace.addEventListener("avm-ready", () => requestAnimationFrame(apply), {once:true,signal:events.signal});
}

export function recordsReady(workspace?: HTMLElement) {
  if (!workspace || workspace.dataset.ready) return;
  workspace.dataset.ready = "true";
  workspace.dispatchEvent(new Event("avm-ready"));
}
