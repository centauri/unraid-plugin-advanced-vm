// SPDX-License-Identifier: GPL-2.0-only
import { api } from "./api";
import { destinationSettings, type BackupTarget } from "./backup-targets";
import { button, el, field } from "./dom";
import { hostSettings } from "./hosts";
import { t } from "./i18n";
import type { Settings } from "./types";

type Selection = { mode: string; id: string };
export function plannerDestinations(
  settings: Settings,
  selected: () => Selection | undefined,
  added: (item: Selection) => void,
) {
  const root = el("div"),
    form = el("div"),
    status = el("p");
  status.setAttribute("role", "status");
  const type = el("select");
  for (const [value, title] of [
    ["nas", "SMB / NFS share"],
    ["s3", "S3-compatible storage"],
    ["peer", "Paired Unraid host"],
  ]) {
    const option = el("option", t(title));
    option.value = value;
    type.append(option);
  }
  let generation = 0,
    dirty = false,
    activeTest = 0;
  const invalidate = () => {
    generation++;
    status.textContent = "";
  };
  function draw(existing?: Selection) {
    invalidate();
    form.replaceChildren();
    dirty = !existing;
    test.disabled = dirty || !selected();
    const openedRevision = settings.revision;
    const changed = () => {
      invalidate();
      dirty = true;
      test.disabled = true;
    };
    const peer = existing
      ? existing.mode === "copy-remote"
      : type.value === "peer";
    const working = structuredClone(settings);
    const target: BackupTarget = structuredClone(
      settings.backupTargets?.find(
        (x) => existing?.mode === "copy-external" && x.id === existing.id,
      ) ?? {
        id: Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) =>
          b.toString(16).padStart(2, "0"),
        ).join(""),
        name: "",
        kind: type.value === "s3" ? "s3" : "nas",
        ...(type.value === "s3"
          ? {
              region: "us-east-1",
              prefix: "advanced-vm",
              serverEncryption: true,
            }
          : { path: "" }),
      },
    );
    const host = structuredClone(
      settings.hosts?.find(
        (x) => existing?.mode === "copy-remote" && x.label === existing.id,
      ) ?? { label: "", address: "", port: 22, hostKey: "" },
    );
    working.backupTargets = [target];
    working.hosts = [host];
    if (!existing) form.append(field("Destination connection", type));
    const editor = peer
      ? hostSettings(working, settings, changed, true)
      : destinationSettings(working, settings, changed, true);
    const save = button("Save destination", async () => {
      save.disabled = true;
      try {
        if (settings.revision !== openedRevision)
          throw Error(
            t("Destination settings changed. Reload before testing."),
          );
        const next = structuredClone(settings);
        if (peer) {
          const peers = next.hosts || [];
          if (existing && host.label !== existing.id)
            throw Error(
              t("Keep the paired host label when editing it from a schedule."),
            );
          next.hosts = existing
            ? peers.map((x) => (x.label === existing.id ? host : x))
            : [...peers, host];
        } else {
          const targets = next.backupTargets || [];
          next.backupTargets = existing
            ? targets.map((x) => (x.id === existing.id ? target : x))
            : [...targets, target];
        }
        const { revision, ...values } = next;
        await api("", { action: "settings.apply", settings: values, revision });
        const current: Settings = await api("settings");
        const item = {
          mode: peer ? "copy-remote" : "copy-external",
          id: peer ? host.label : target.id,
        };
        const observed = peer
          ? current.hosts?.some((x) => x.label === item.id)
          : current.backupTargets?.some((x) => x.id === item.id);
        if (!observed)
          throw Error(
            t("Destination settings changed. Reload before testing."),
          );
        Object.assign(settings, current);
        settings.hosts = current.hosts;
        settings.backupTargets = current.backupTargets;
        if (!root.isConnected || !form.contains(save)) return;
        added(item);
        form.replaceChildren();
        if (!peer && target.kind === "s3") draw(item);
        status.textContent = t(
          "Destination saved. The schedule has its own Save button.",
        );
      } catch (e) {
        status.textContent = t((e as Error).message);
      } finally {
        save.disabled = false;
      }
    });
    form.append(
      editor,
      save,
      button("Close destination settings", () => {
        sync();
      }),
    );
  }
  type.onchange = () => draw();
  const add = button("Add destination", () => draw());
  const edit = button("Edit selected destination", () => {
    const item = selected();
    if (item) draw(item);
  });
  const test = button("Test destination", async () => {
    const item = selected();
    if (!item) return;
    const token = ++generation;
    activeTest = token;
    test.disabled = true;
    status.textContent = t("Testing destination write and read-back…");
    try {
      const result = await api("backup-target-test", {
        kind: item.mode,
        target: item.id,
        revision: settings.revision,
      });
      if (token === generation)
        status.textContent = t(
          result.verified
            ? "Destination write and read-back verified."
            : "Destination read-back failed.",
        );
    } catch (e) {
      if (token === generation) status.textContent = t((e as Error).message);
    } finally {
      if (activeTest === token) {
        activeTest = 0;
        test.disabled = !selected() || dirty;
      }
    }
  });
  const sync = () => {
    invalidate();
    dirty = false;
    form.replaceChildren();
    edit.disabled = !selected();
    test.disabled = edit.disabled || !!activeTest;
  };
  root.append(add, edit, test, form, status);
  sync();
  return { root, sync };
}
