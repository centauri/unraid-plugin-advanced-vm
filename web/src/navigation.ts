// SPDX-License-Identifier: GPL-2.0-only
// Internal view names are shared with the native entry points. URLs and labels
// are independent, so changing the locale never changes a bookmark.
export const hostViews = [
  ["Overview", "inventory", "Virtual machines"],
  ["Storage and network", "resources", "Resources"],
  ["Templates", "templates", "Templates"],
  ["Import / Export", "transfer", "Import / Export"],
  ["Backups", "backups", "Backup center"],
  ["Maintenance", "maintenance", "Maintenance"],
  ["Tasks", "tasks", "Tasks"],
  ["Hosts", "hosts", "Hosts"],
  ["Settings", "settings", "Settings"],
];
export const vmViews = [
  ["Overview", "summary", "Summary"], ["Hardware", "hardware", "Hardware"],
  ["Storage", "disks", "Disks"], ["Network", "network", "Network"],
  ["Snapshots", "snapshots", "Snapshots"], ["Backups", "backups", "VM backups"],
  ["Automation", "automation", "Automation"], ["Activity", "activity", "Activity"],
  ["Console", "console", "Console"],
];
export type Location = { view: string; vm?: string; tab?: string; item?: string };
export function routeHash(route: Location) {
  const parts = route.vm
    ? ["vm", route.vm.toLowerCase(), vmViews.find(([name]) => name === route.tab)![1]]
    : [hostViews.find(([name]) => name === route.view)![1]];
  if (route.item) parts.push(route.item);
  return "#avm/" + parts.map(encodeURIComponent).join("/");
}
export function readRoute(hash: string): Location | undefined {
  if (!hash.startsWith("#avm/")) return;
  try {
    const [first, second, third, fourth, ...extra] = hash.slice(5).split("/").map(decodeURIComponent);
    if (extra.length) return;
    if (first === "vm") {
      const tab = vmViews.find(([, slug]) => slug === third)?.[0];
      if (tab && /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/i.test(second))
        return {view:"Overview", vm:second.toLowerCase(), tab, item:fourth};
    } else if (!third) {
      const view = hostViews.find(([, slug]) => slug === first)?.[0];
      if (view) return {view, item:second};
    }
  } catch { /* A malformed fragment falls back to the native entry point. */ }
}
