// SPDX-License-Identifier: GPL-2.0-only
import { button, el, field, input } from "./dom";
import { t } from "./i18n";
import type { VM, Settings } from "./types";
export function retentionEditor(
  vm: VM,
  settings: Settings,
  save: (next: Settings) => Promise<void>,
  action: (fn: () => Promise<void>) => Promise<void>,
) {
  const card = el("section", "", "avm-card");
  const id = vm.uuid.toLowerCase(),
    keep = settings.retainBackups?.[id];
  const enabled = input("", "checkbox");
  enabled.checked = !!keep;
  const number = input(String(keep ?? 7), "number");
  number.required = true;
  number.min = "1";
  number.max = "100";
  number.step = "1";
  number.disabled = !enabled.checked;
  enabled.onchange = () => (number.disabled = !enabled.checked);
  card.append(
    el("h3", t("Backup retention")),
    field("Automatically remove older backups", enabled),
    field("Successful backups to keep", number),
    el(
      "p",
      t(
        "Applies to new manual and scheduled backups for this VM. Earlier unmanaged sets and sets used for restore are kept separately.",
      ),
    ),
    el(
      "p",
      t(
        "Live disk sets and stopped full backups each have their own count. Saving the policy deletes nothing. After a new backup passes verification, older eligible sets beyond the limit are permanently removed.",
      ),
    ),
    button("Save retention policy", () =>
      action(async () => {
        const next = structuredClone(settings);
        const policies = { ...(next.retainBackups || {}) };
        if (enabled.checked) {
          const k = number.valueAsNumber;
          if (!Number.isInteger(k) || k < 1 || k > 100)
            throw Error(t("Choose a number from 1 to 100."));
          policies[id] = k;
        } else delete policies[id];
        if (Object.keys(policies).length) next.retainBackups = policies;
        else delete next.retainBackups;
        await save(next);
      }),
    ),
  );
  card.append(incrementalRetentionEditor(vm, settings, save, action));
  return card;
}

export function downtimeEditor(
  vm: VM,
  settings: Settings,
  save: (next: Settings) => Promise<void>,
  action: (fn: () => Promise<void>) => Promise<void>,
) {
  const card = el("section", "", "avm-card");
  const seconds = settings.backupShutdownSeconds?.[vm.uuid];
  const bitLocker = input("", "checkbox");
  bitLocker.checked = !!settings.bitLockerVMs?.[vm.uuid];
  const enabled = input("", "checkbox");
  enabled.checked = !!seconds;
  const timeout = input(String(seconds ?? 120), "number");
  timeout.min = "1";
  timeout.max = "1800";
  timeout.step = "1";
  timeout.disabled = !enabled.checked;
  enabled.onchange = () => {
    timeout.disabled = !enabled.checked;
  };
  card.append(
    el("h3", t("Backup downtime")),
    field("This VM uses BitLocker", bitLocker),
    el("p", t("The planner uses this declaration when choosing a recovery method. Shutdown permission is separate.")),
    field("Allow this VM to shut down for full backups", enabled),
    field("Graceful shutdown timeout in seconds", timeout),
    el(
      "p",
      t(
        "This permission applies to manual and scheduled full backups. A timeout leaves the guest under its own power control.",
      ),
    ),
    button("Save downtime policy", () =>
      action(async () => {
        const next = structuredClone(settings);
        const declared = { ...next.bitLockerVMs };
        if (bitLocker.checked) declared[vm.uuid] = true;
        else delete declared[vm.uuid];
        if (Object.keys(declared).length) next.bitLockerVMs = declared;
        else delete next.bitLockerVMs;
        const policies = { ...next.backupShutdownSeconds };
        if (enabled.checked) {
          const value = timeout.valueAsNumber;
          if (!Number.isInteger(value) || value < 1 || value > 1800)
            throw Error(t("Choose a timeout from 1 to 1800 seconds."));
          policies[vm.uuid] = value;
        } else delete policies[vm.uuid];
        if (Object.keys(policies).length) next.backupShutdownSeconds = policies;
        else delete next.backupShutdownSeconds;
        await save(next);
      }),
    ),
  );
  return card;
}

function incrementalRetentionEditor(
  vm: VM,
  settings: Settings,
  save: (next: Settings) => Promise<void>,
  action: (fn: () => Promise<void>) => Promise<void>,
) {
  const card = el("section", "", "avm-card");
  const policy = settings.incrementalRetention?.[vm.uuid];
  const enabled = input("", "checkbox");
  enabled.checked = !!policy;
  const keep = input(String(policy?.keepChains ?? 2), "number");
  keep.min = "1";
  keep.max = "16";
  keep.step = "1";
  const every = input(String(policy?.baseEvery ?? 7), "number");
  every.min = "2";
  every.max = "32";
  every.step = "1";
  const state = () => {
    keep.disabled = every.disabled = !enabled.checked;
  };
  state();
  enabled.onchange = state;
  card.append(
    el("h3", t("Incremental chain policy")),
    field("Automatically rotate and clean incremental chains", enabled),
    field("Complete chains to keep", keep),
    field("Start a new full base every N recovery points", every),
    el(
      "p",
      t(
        "Disabled by default. Scheduled incremental backups can start a new full base regularly. Only after a new full base is verified are older complete chains beyond the limit removed. Saving the policy deletes nothing.",
      ),
    ),
    el(
      "p",
      t(
        "Each chain includes its base and every branch. Incomplete work, changed storage, unknown checkpoints or a failed replacement pause cleanup. Keep count multiplied by points per chain must not exceed 48.",
      ),
    ),
    button("Save incremental chain policy", () =>
      action(async () => {
        const next = structuredClone(settings),
          policies = { ...next.incrementalRetention };
        if (enabled.checked) {
          const k = keep.valueAsNumber,
            n = every.valueAsNumber;
          if (
            !Number.isInteger(k) ||
            !Number.isInteger(n) ||
            k < 1 ||
            k > 16 ||
            n < 2 ||
            n > 32 ||
            k * n > 48
          )
            throw Error(
              t(
                "Choose 1 to 16 chains and 2 to 32 points per chain, with a combined limit of 48.",
              ),
            );
          policies[vm.uuid] = { keepChains: k, baseEvery: n };
        } else delete policies[vm.uuid];
        if (Object.keys(policies).length) next.incrementalRetention = policies;
        else delete next.incrementalRetention;
        await save(next);
      }),
    ),
  );
  return card;
}
