// SPDX-License-Identifier: GPL-2.0-only
import {retentionFields} from "./cloud-retention";
import { bandwidthFields, type BandwidthPolicy } from "./bandwidth";
import { downloadRecoveryFile, readRecoveryFile, fingerprint } from "./s3-recovery-file";
import { api } from "./api";
import { button, el, field, input } from "./dom";
import { browseField } from "./path-picker";
import { readWhileOpen } from "./live-read";
import { t } from "./i18n";
import type { Settings } from "./types";
export type BackupTarget = {
  id: string;
  name: string;
  kind: "nas" | "s3";
  path?: string;
  endpoint?: string;
  region?: string;
  bucket?: string;
  prefix?: string;
  serverEncryption?: boolean;
  clientKeyId?: string;
  bandwidth?: BandwidthPolicy;
  keepCopies?: number;
  autoPrune?: boolean;
};
type TargetStatus = {
  id: string;
  revision: string;
  credentialsConfigured: boolean;
  blocked?: string;
};
export function destinationSettings(
  next: Settings,
  saved: Settings,
  changed: () => void,
  single = false,
) {
  const root = el("section", "", "avm-card"),
    list = el("div"),
    status = el("p");
  status.setAttribute("role", "status");
  root.append(
    el("h2", t("External backup destinations")),
    el(
      "p",
      t(
        "Choose a mounted NAS share or an S3-compatible bucket. These destinations receive backup copies. Operation records stay on the local state pool.",
      ),
    ),
  );
  const targets = next.backupTargets ?? [];
  let observed: TargetStatus[] = [];
  let readers: (() => void)[] = [];
  const edited = () => {
    changed();
    for (const read of readers) read();
  };
  const draw = () => {
    list.replaceChildren();
    readers = [];
    for (const target of targets) {
      const box = el("fieldset");
      box.append(el("legend", target.name || t("New destination")));
      const name = input(target.name),
        kind = el("select");
      name.oninput = () => {
        target.name = name.value;
        edited();
      };
      for (const [value, label] of [
        ["nas", "SMB / NFS share"],
        ["s3", "S3-compatible storage"],
      ]) {
        const o = el("option", t(label));
        o.value = value;
        kind.append(o);
      }
      kind.value = target.kind;
      kind.onchange = () => {
        const id = target.id,
          n = target.name;
        for (const key of Object.keys(target)) delete (target as any)[key];
        Object.assign(
          target,
          { id, name: n, kind: kind.value },
          kind.value === "s3"
            ? {
                region: "us-east-1",
                prefix: "advanced-vm",
                serverEncryption: true,
              }
            : { path: "" },
        );
        draw();
        edited();
      };
      box.append(
        field("Destination name", name),
        ...(single ? [] : [field("Destination type", kind)]),
      );
      const edit = (
        key: "path" | "endpoint" | "region" | "bucket" | "prefix",
        label: string,
      ) => {
        const n = input(target[key] || "");
        n.autocomplete = "off";
        n.oninput = () => {
          target[key] = n.value;
          edited();
        };
        box.append(
          key === "path" ? browseField(label, n, "share") : field(label, n),
        );
      };
      const applied = saved.backupTargets?.find((v) => v.id === target.id);
      let info = observed.find((v) => v.id === target.id);
      const same = () =>
        !!applied &&
        [
          "id",
          "name",
          "kind",
          "path",
          "endpoint",
          "region",
          "bucket",
          "prefix",
          "serverEncryption",
          "clientKeyId",
        ].every((k) => (applied as any)[k] === (target as any)[k]);
      if (target.kind === "nas") {
        edit("path", "NAS backup directory");
        box.append(
          el(
            "p",
            t(
              "Mount the share in Unraid first, then select an existing directory. A missing share never falls back to local storage. Bounded mount timeouts and atomic file publication are required.",
            ),
          ),
        );
        const note = el("p", "", "avm-guidance avm-blocked");
        box.append(note);
        const refresh = () => {
          info = observed.find((v) => v.id === target.id);
          note.textContent = info?.blocked ? t(info.blocked) : "";
        };
        readers.push(refresh);
        refresh();
      } else {
        edit("endpoint", "S3 endpoint");
        edit("region", "S3 region");
        edit("bucket", "S3 bucket");
        edit("prefix", "S3 prefix");
        const encrypted = input("", "checkbox");
        encrypted.checked = !!target.serverEncryption;
        encrypted.onchange = () => {
          target.serverEncryption = encrypted.checked;
          edited();
        };
        box.append(
          field("Request server-side AES256 encryption", encrypted),
          el(
            "p",
            t(
              "HTTPS protects transport. Server-side encryption uses the storage provider’s keys.",
            ),
          ),
        );
        const keyInput = input("", "password"), keyStatus = el("p"), keySection=el("details");
        keyInput.autocomplete="new-password";
        const checkKey = (keyId: string) => {
          if (applied?.clientKeyId && applied.clientKeyId !== keyId)
            throw new Error("Use a new destination for a different encryption key.");
          if (targets.some(other => other.id !== target.id && other.clientKeyId === keyId))
            throw new Error("Each encrypted destination needs its own recovery key.");
        };
        const selectKey = (keyId: string) => {
          target.clientKeyId = keyId;
          keyStatus.textContent = t("Key fingerprint") + " " + keyId;
          edited();
        };
        const importField = (feedback: HTMLElement) => {
          const picker = input("", "file");
          picker.accept = ".json,.key,.txt";
          picker.onchange = async () => {
            const file = picker.files?.[0];
            if (!file) return;
            keyInput.value = "";
            try {
              const {keyHex, keyId} = await readRecoveryFile(file, target);
              checkKey(keyId);
              keyInput.value = keyHex;
              if (!applied?.clientKeyId) selectKey(keyId);
              feedback.textContent = t("Recovery file loaded for this destination.");
            } catch (error) {
              feedback.textContent = t((error as Error).message);
            } finally { picker.value = ""; }
          };
          return field("Load recovery file", picker);
        };
        keyStatus.setAttribute("role", "status");
        keyStatus.textContent=target.clientKeyId?t("Key fingerprint")+" "+target.clientKeyId:t("Disabled");
        keySection.append(el("summary",t("Client-side encryption")),keyStatus,
          el("p",t("Keep the recovery file in a secure place outside this server. After applying the destination, load it again under S3 credentials.")),
        );
        if (!applied?.clientKeyId) keySection.append(
          field("Recovery key (hex)", keyInput),
          button("Use recovery key", async () => {
            try {
              const keyId = await fingerprint(keyInput.value.trim().toLowerCase());
              checkKey(keyId);
              selectKey(keyId);
            } catch (error) { keyStatus.textContent = t((error as Error).message); }
          }),
          importField(keyStatus),
          button("Generate and download recovery key", async () => {
            try {
              const bytes = crypto.getRandomValues(new Uint8Array(32));
              const keyHex = Array.from(bytes, b => b.toString(16).padStart(2, "0")).join("");
              bytes.fill(0);
              const keyId = await fingerprint(keyHex);
              checkKey(keyId);
              downloadRecoveryFile(target, keyHex, keyId);
              keyInput.value = keyHex;
              selectKey(keyId);
            } catch (error) { keyStatus.textContent = t((error as Error).message); }
          }));
        box.append(keySection);
        const retention = retentionFields(target,edited,same);
        readers.push(retention.reset);
        box.append(bandwidthFields(target, edited),retention.node);
        const credentials = el("details");
        credentials.append(el("summary", t("S3 credentials")));
        const access = input("", "password"),
          secret = input("", "password"),
          token = input("", "password"),
          feedback = el("p");
        for (const n of [access, secret, token])
          n.autocomplete = "new-password";
        const current = el("p");
        feedback.setAttribute("role", "status");
        credentials.append(
          current,
          field("Access key ID", access),
          field("Secret access key", secret),
          field("Session token (optional)", token),
        );
        if (applied?.clientKeyId) credentials.append(field("Recovery key (hex)", keyInput), importField(feedback));
        const save = button("Save S3 credentials", async () => {
          feedback.textContent = "";
          if (!same() || !info?.revision) {
            feedback.textContent = t(
              "Apply destination settings before saving credentials.",
            );
            return;
          }
          save.disabled = true;
          try {
            await api("", {
              action: "backup-target.credentials",
              targetId: target.id,
              credentials: {
                ...(target.clientKeyId ? {recoveryKey:keyInput.value.trim().toLowerCase()} : {}),
                accessKey: access.value,
                secretKey: secret.value,
                sessionToken: token.value,
                targetRevision: info.revision,
              },
            });
            access.value = secret.value = token.value = keyInput.value = "";
            info.credentialsConfigured = true;
            feedback.textContent = t("Credentials saved on the state pool.");
          } catch (e) {
            feedback.textContent = t((e as Error).message);
          } finally {
            refresh();
          }
        });
        const refresh = () => {
          info = observed.find((v) => v.id === target.id);
          save.disabled = !saved.stateDirectory || !info || !same();
          current.textContent = t(
            same() && info?.credentialsConfigured
              ? "Credentials are saved on the state pool. Existing values are never displayed."
              : "Apply destination settings before saving credentials.",
          );
        };
        readers.push(refresh);
        refresh();
        credentials.append(save, feedback);
        box.append(credentials);
      }
      if (!single)
        box.append(
          button("Remove destination", () => {
            targets.splice(targets.indexOf(target), 1);
            draw();
            changed();
          }),
        );
      list.append(box);
    }
    add.disabled = targets.length >= 8;
  };
  const add = button("Add backup destination", () => {
    next.backupTargets = targets;
    targets.push({
      id: Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) =>
        b.toString(16).padStart(2, "0"),
      ).join(""),
      name: "",
      kind: "nas",
      path: "",
    });
    draw();
    changed();
  });
  root.append(list);
  if (!single) root.append(add);
  root.append(status);
  draw();
  readWhileOpen(root, async () => {
    try {
      observed = await api("backup-targets");
      if (root.isConnected) for (const read of readers) read();
    } catch (e) {
      status.textContent = (e as Error).message;
    }
  });
  return root;
}
