// SPDX-License-Identifier: GPL-2.0-only
import { readWhileOpen } from "./live-read";
import { api } from "./api";
import { button, el, field, input } from "./dom";
import { t } from "./i18n";
import type { Settings } from "./types";

export type Peer = {
  label: string;
  address: string;
  port: number;
  hostKey: string;
};
type Row = {
  label: string;
  endpoint?: string;
  status: string;
  inventory?: {
    name: string;
    hostId: string;
    os: string;
    plugin: string;
    at: string;
    vms: {
      uuid: string;
      name: string;
      state: string;
      vcpus: number;
      memoryKiB: number;
    }[];
  };
};
const states: Record<string, string> = {
  unavailable: "Local inventory is unavailable.",
  unreachable: "Host is unreachable.",
  ssh_failed: "SSH handshake or key authorization failed.",
  key_mismatch: "SSH host key differs from the pinned key.",
  identity_unavailable: "Pairing identity is unavailable on the state pool.",
  protocol_failed: "Remote host returned no usable inventory.",
  duplicate_host: "This host is already in the overview.",
  invalid_configuration: "Invalid host connection settings.",
};
export function hostsView(cadence: number) {
  const root = el("section"),
    result = el("div"),
    status = el("p");
  status.setAttribute("role", "status");
  async function read() {
    if (!result.childElementCount) status.textContent = t("Reading host inventory…");
    try {
      const rows: Row[] = await api("hosts");
      result.replaceChildren();
      for (const row of rows) {
        const section = el("section", "", "avm-card");
        section.append(el("h3", row.endpoint ? row.label : t("Local host")));
        if (row.endpoint) section.append(el("p", row.endpoint));
        const s = row.inventory;
        if (!s) {
          section.append(el("p", t(states[row.status] || "Unavailable")));
          result.append(section);
          continue;
        }
        section.append(
          el(
            "p",
            [
              s.name,
              `Unraid ${s.os}`,
              s.plugin,
              new Date(s.at).toLocaleString(),
            ].join(" · "),
          ),
        );
        section.append(
          el(
            "p",
            t("Virtual machines") +
              " · " +
              s.vms.length +
              "   " +
              t("Running") +
              " · " +
              s.vms.filter((v) => v.state === "running").length,
          ),
        );
        if (s.vms.length) {
          const table = el("table", "", "avm-table"),
            header = el("tr");
          for (const title of [
            "Virtual machine",
            "Status",
            "vCPUs",
            "Memory (MiB)",
          ])
            header.append(el("th", t(title)));
          table.append(header);
          for (const vm of s.vms) {
            const r = el("tr");
            const n = el("td", vm.name);
            n.title = vm.uuid;
            r.append(
              n,
              el("td", t(vm.state)),
              el("td", String(vm.vcpus)),
              el("td", String(vm.memoryKiB / 1024)),
            );
            table.append(r);
          }
          section.append(table);
        }
        result.append(section);
      }
      status.textContent = "";
    } catch (e) {
      result.replaceChildren();
      status.textContent = (e as Error).message;
    }
  }
  root.append(el("h2", t("Hosts")), status, result);
  readWhileOpen(root, read, cadence);
  return root;
}
export function hostSettings(
  next: Settings,
  saved: Settings,
  changed: () => void,
  copyOnly = false,
) {
  const root = el("section", "", "avm-card"),
    list = el("div"),
    info = el("div"),
    relocation = el("div"),
    message = el("p");
  root.append(
    el("h2", t("Hosts & Connections")),
    el("p", t("Connect remote hosts for read-only inventory over SSH.")),
  );
  message.setAttribute("aria-live", "polite");
  const fields: Peer[] = next.hosts ?? [];
  next.hosts = fields;
  function edit() {
    list.replaceChildren();
    for (const p of fields) {
      const group = el("fieldset");
      group.append(el("legend", p.label || t("Remote host")));
      for (const [key, title] of [
        ["label", "Host label"],
        ["address", "Hostname or IP address"],
        ["port", "SSH port"],
        ["hostKey", "Pinned Ed25519 host public key"],
      ] as const) {
        const n = input(String(p[key]), key === "port" ? "number" : "text");
        n.autocomplete = "off";
        if (key === "port") {
          n.min = "1";
          n.max = "65535";
        }
        n.oninput = () => {
          if (key === "port") p.port = Number(n.value);
          else p[key] = n.value;
          changed();
        };
        group.append(field(title, n));
      }
      if (!copyOnly) group.append(
        button("Remove host", () => {
          fields.splice(fields.indexOf(p), 1);
          edit();
          changed();
        }),
      );
      list.append(group);
    }
    add.disabled = fields.length >= 8;
  }
  const add = button("Add remote host", () => {
    fields.push({ label: "", address: "", port: 22, hostKey: "" });
    edit();
    changed();
  });
  const pairing = async (create: boolean) => {
    message.textContent = "";
    info.replaceChildren();
    try {
      const material = await (create
        ? api("", { action: "hosts.identity" })
        : api("host-pairing"));
      if (material.hostKey)
        info.append(
          el("h3", t("This server’s SSH host key")),
          el("code", material.hostKey),
          el("p", material.fingerprint),
        );
      if (material.authorizedKey) {
        info.append(
          el("h3", t("Restricted authorized key for remote hosts")),
          el(
            "p",
            t(
              "Install this complete line in the remote root account’s authorized_keys.",
            ),
          ),
          el("code", material.authorizedKey),
        );
      } else {
        const generate = button(
          "Create inventory pairing key",
          () => void pairing(true),
        );
        generate.disabled = !saved.stateDirectory;
        info.append(generate);
        if (!saved.stateDirectory)
          info.append(
            el(
              "p",
              t("Apply a state pool directory before creating a pairing key."),
            ),
          );
      }
    } catch (e) {
      message.textContent = (e as Error).message;
    }
  };
  edit();
  const moveKey = button("Prepare offline relocation key", async () => {
    relocation.replaceChildren();
    message.textContent = "";
    try {
      const material = await api("", { action: "hosts.move-key" });
      relocation.append(
        el(
          "p",
          t(
            "Install this line only on a host that may receive stopped VMs from this server.",
          ),
        ),
        el("code", material.authorizedKey),
      );
    } catch (e) {
      message.textContent = (e as Error).message;
    }
  });
  moveKey.disabled = !saved.stateDirectory;
  const receiveCopies = input("", "checkbox"), copyInfo = el("div");
  receiveCopies.checked = !!next.receiveBackupCopies;
  receiveCopies.onchange = () => { next.receiveBackupCopies = receiveCopies.checked; changed(); };
  const copyKey = button("Prepare backup copy key", async () => {
    copyInfo.replaceChildren(); message.textContent = "";
    try {
      const material = await api("", {action:"hosts.copy-key"});
      copyInfo.append(el("p", t("Install this complete line only on a host allowed to receive backup copies from this server.")), el("code", material.authorizedKey));
    } catch (e) { message.textContent = (e as Error).message; }
  });
  copyKey.disabled = !saved.stateDirectory;
  if (copyOnly) {
    root.replaceChildren(list, el("p", t("Copy the remote host public key from its trusted console or its Advanced VM settings.")), copyKey, copyInfo, message);
    return root;
  }
  root.append(el("h3", t("External backup copies")), field("Allow incoming backup copies", receiveCopies), el("p", t("Incoming copies use this host’s selected backup pool. Apply backup and operation state directories first. Receiving does not start or modify VMs.")), copyKey, copyInfo);
  root.append(
    list,
    add,
    el(
      "p",
      t(
        "Copy the remote host public key from its trusted console or its Advanced VM settings.",
      ),
    ),
    info,
    moveKey,
    relocation,
    message,
  );
  readWhileOpen(info, () => pairing(false));
  return root;
}
