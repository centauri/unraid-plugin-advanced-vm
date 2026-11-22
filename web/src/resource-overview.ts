// SPDX-License-Identifier: GPL-2.0-only
import { api } from "./api";
import { button, el } from "./dom";
import { t } from "./i18n";
import { readWhileOpen } from "./live-read";
import { formatBytes } from "./library";
import { sectionMenu } from "./sections";

type Use = {
  vmId: string;
  vmName: string;
  kind: string;
  device: string;
  source: string;
  diskSource?: string;
  live: boolean;
  saved: boolean;
  connection?: string;
  mode?: string;
  hostTarget?: string;
};
type Resource = {
  kind:
    | "pool"
    | "bridge"
    | "bond"
    | "interface"
    | "vlan"
    | "macvtap"
    | "unmapped-storage"
    | "unmapped-network";
  name: string;
  parent?: string;
  vlan?: number;
  filesystem?: string;
  space?: { available: number; total: number };
  uses: Use[];
};
type Inventory = { at: string; resources: Resource[]; warnings: string[] };
const kinds: Record<Resource["kind"], string> = {
  pool: "Storage pool",
  bridge: "Network bridge",
  bond: "Network bond",
  interface: "Host interface",
  vlan: "VLAN",
  macvtap: "Macvtap",
  "unmapped-storage": "Other or unresolved storage",
  "unmapped-network": "Other or unresolved networks",
};
const deviceKinds: Record<string, string> = {
  disk: "Virtual disk",
  backing: "Backing image",
  cdrom: "Optical drive",
  nic: "Network adapter",
};
function title(r: Resource) {
  if (r.kind === "vlan") return t("VLAN") + " " + r.vlan + " · " + r.name;
  return r.name || t(kinds[r.kind]);
}
export function resourceOverview(
  selection: { key: string },
  open: (id: string, tab: "Storage" | "Network", key: string, diskSource?: string) => void,
  selectedResource: (initial: boolean) => void,
) {
  const root = el("section"),
    body = el("div"),
    status = el("p", "", "avm-guidance");
  status.setAttribute("role", "status");
  const toolbar = el("div", "", "avm-toolbar");
  const refresh = button("Refresh inventory", () => void load());
  toolbar.append(el("h2", t("Storage and network")), refresh);
  root.append(toolbar, status, body);
  const returnFocus = history.state?.avm?.focus;
  let loading = false, firstLoad = true;
  function panel(resource: Resource, partial: boolean) {
    const pane = el("section", "", "avm-card avm-resource-detail");
    pane.append(el("h3", title(resource)));
    const meta = [t(kinds[resource.kind]), resource.filesystem?.toUpperCase()]
      .filter(Boolean)
      .join(" · ");
    if (resource.name) pane.append(el("p", meta));
    if (resource.parent)
      pane.append(el("p", t("Underlying interface") + " · " + resource.parent));
    if (resource.kind === "macvtap")
      pane.append(
        el(
          "p",
          t(
            "VM-created macvtap interfaces appear while they exist on the host. Saved connections are listed under their configured host interface.",
          ),
          "avm-guidance",
        ),
      );
    if (resource.space)
      pane.append(
        el(
          "p",
          t("Free space") +
            " · " +
            formatBytes(resource.space.available) +
            " / " +
            formatBytes(resource.space.total),
        ),
      );
    if (!resource.uses.length) {
      pane.append(
        el(
          "p",
          t(
            partial
              ? "No matching devices in the available definitions."
              : "No VM devices reference this resource.",
          ),
        ),
      );
      return pane;
    }
    const names = new Map<string, Set<string>>();
    for (const use of resource.uses) {
      if (!names.has(use.vmName)) names.set(use.vmName, new Set());
      names.get(use.vmName)!.add(use.vmId);
    }
    let lastID = "",
      list: HTMLElement = pane;
    for (const use of resource.uses) {
      if (use.vmId !== lastID) {
        const heading = el("h4", use.vmName || use.vmId);
        list = el("section", "", "avm-resource-vm");
        list.append(heading);
        if ((names.get(use.vmName)?.size || 0) > 1)
          list.append(el("code", use.vmId));
        pane.append(list);
        lastID = use.vmId;
      }
      const row = el("div", "", "avm-resource-row");
      const details = el("div");
      const kind =
        use.kind === "cdrom"
          ? "optical"
          : use.kind === "backing"
            ? "disk"
            : use.kind === "nic" || use.kind === "disk"
              ? use.kind
              : "other";
      const label = [t(deviceKinds[use.kind] || use.kind), use.device]
        .filter(Boolean)
        .join(" · ");
      if (use.device) {
        const link = button(
          label,
          () =>
            open(
              use.vmId,
              kind === "nic" ? "Network" : "Storage",
              kind + ":" + use.device,
              use.kind === "disk" && use.source.startsWith("/") ? use.source : use.diskSource,
            ),
          "avm-link",
          false,
        );
        link.dataset.navFocus = JSON.stringify([use.vmId, use.kind, use.device, use.source]);
        details.append(link);
      } else details.append(el("strong", label));
      if (use.source) details.append(el("small", use.source));
      if (use.connection === "macvtap") {
        const connection = [t("Macvtap mode") + " · " + use.mode];
        if (use.hostTarget)
          connection.push(t("Active host interface") + " · " + use.hostTarget);
        details.append(el("small", connection.join(" · ")));
      }
      row.append(
        details,
        el(
          "span",
          t(
            use.live
              ? use.saved
                ? "Active and saved"
                : "Active only"
              : "Saved only",
          ),
          "avm-badge",
        ),
      );
      list.append(row);
    }
    return pane;
  }
  async function load() {
    if (loading) return;
    loading = true;
    refresh.disabled = true;
    status.textContent = t("Reading host resources…");
    try {
      const data: Inventory = await api("resource-overview");
      if (!root.isConnected) return;
      const warnings = (data.warnings || []).map((w) =>
        w
          .split(" · ")
          .map((part, i) => (i === 0 ? t(part) : part))
          .join(" · "),
      );
      status.textContent = [
        t("Last observed") + " · " + new Date(data.at).toLocaleString(),
        ...warnings,
      ].join("\n");
      const order = Object.keys(kinds);
      const unresolved = new Set(
        data.resources.filter((r) => r.uses.length).map((r) => r.kind),
      );
      const sections = data.resources
        .slice()
        .sort(
          (a, b) =>
            order.indexOf(a.kind) - order.indexOf(b.kind) ||
            a.name.localeCompare(b.name) ||
            (a.vlan || 0) - (b.vlan || 0),
        )
        .map((r) => ({
          key: JSON.stringify([r.kind, r.name, r.vlan || 0]),
          title: title(r),
          detail: [
            t(kinds[r.kind]),
            t("VMs") + " · " + new Set(r.uses.map((u) => u.vmId)).size,
          ].join(" · "),
          icon:
            r.kind === "vlan"
              ? "tags"
              : r.kind === "bridge" || r.kind === "bond"
                ? "sitemap"
                : r.kind === "macvtap" || r.kind === "interface"
                  ? "exchange"
                  : r.kind === "pool"
                    ? "hdd-o"
                    : "question-circle",
          open: () =>
            panel(
              r,
              warnings.length > 0 ||
                (r.kind === "pool"
                  ? unresolved.has("unmapped-storage")
                  : unresolved.has("unmapped-network")),
            ),
        }));
      body.replaceChildren(
        sections.length
          ? sectionMenu(
              "Pools and network interfaces",
              sections,
              selection.key,
              (key, initial) => { selection.key = key; selectedResource(initial); },
            )
          : el("p", t("No host resources found.")),
      );
      if (firstLoad && typeof returnFocus === "string" && document.activeElement === document.body)
        body.querySelector<HTMLElement>('[data-nav-focus="' + CSS.escape(returnFocus) + '"]')?.focus({preventScroll:true});
      firstLoad = false;
    } catch (e) {
      if (root.isConnected) {
        status.textContent =
          t("Host resource inventory unavailable.") +
          " " +
          (e as Error).message;
        body.replaceChildren();
      }
    } finally {
      loading = false;
      refresh.disabled = false;
    }
  }
  readWhileOpen(root, load);
  return root;
}
