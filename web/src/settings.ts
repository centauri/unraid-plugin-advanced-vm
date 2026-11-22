import { readWhileOpen } from "./live-read";
import { browseField } from "./path-picker";
// SPDX-License-Identifier: GPL-2.0-only
import { destinationSettings } from "./backup-targets";
import { api } from "./api";
import { button, el, field, input } from "./dom";
import { historyLocation } from "./history-location";
import { hostSettings } from "./hosts";
import { t } from "./i18n";
import { scheduleActivity } from "./schedule-status";
import { sectionMenu } from "./sections";
import type { Settings } from "./types";

function enabledBackupSchedules(settings: Settings) {
  const enabled = (settings.backupSchedules || []).filter(
    (schedule) => schedule.enabled,
  );
  return new Set(
    enabled.map((schedule) =>
      schedule.group ? "group:" + schedule.group : schedule.vmId,
    ),
  ).size;
}

const fields = {
  enabled: "Enable service",
  allowChanges: "Enable experimental VM changes",
  stateDirectory: "State directory",
  historyDirectory: "Telemetry directory",
  restoreDirectory: "Restore directory",
  backupDirectory: "Default backup directory",
  transferDirectory: "Transfer directory",
  templateDirectory: "Template directory",
  instanceDirectory: "Provisioned VM directory",
  monitoring: "Collect local statistics",
  historyFlushHours: "Pool write interval (minutes)",
  sampleSeconds: "Sample interval in seconds",
  logging: "Record ordinary logs",
  history: "Store metric history on a pool",
  notifications: "Enable native task notifications",
  hosts: "Remote hosts",
  backupTargets: "External backup destinations",
} as const;
type Key = keyof typeof fields;
type PathKey = Extract<Key, `${string}Directory`>;
type Switch = Extract<
  Key,
  | "enabled"
  | "allowChanges"
  | "logging"
  | "monitoring"
  | "history"
  | "notifications"
>;
const storageKeys: PathKey[] = [
  "stateDirectory",
  "backupDirectory",
  "restoreDirectory",
  "transferDirectory",
];
const templateKeys: PathKey[] = ["templateDirectory", "instanceDirectory"];
const paths: PathKey[] = [...storageKeys, ...templateKeys, "historyDirectory"];
const historyPath = (s: Settings) => s.historyDirectory || s.stateDirectory;
const categories = [
  { title: "General", icon: "cog", keys: ["enabled", "allowChanges"] },
  { title: "Storage", icon: "hdd-o", keys: storageKeys },
  {
    title: "Monitoring",
    icon: "line-chart",
    keys: ["monitoring", "sampleSeconds"],
  },
  {
    title: "Persistent history",
    icon: "history",
    keys: ["history", "historyDirectory", "historyFlushHours"],
  },
  { title: "Logging & Diagnostics", icon: "list-alt", keys: ["logging"] },
  {
    title: "External backup destinations",
    icon: "cloud-upload",
    keys: ["backupTargets"],
  },
  { title: "Backups & Snapshots", icon: "archive", keys: [] },
  { title: "Templates & Provisioning", icon: "clone", keys: templateKeys },
  { title: "Notifications", icon: "bell", keys: ["notifications"] },
  { title: "Hosts & Connections", icon: "server", keys: ["hosts"] },
] satisfies { title: string; icon: string; keys: Key[] }[];

// The daemon returns these stable reasons separately from storage diagnostics.
const stateMoveMessages: Record<string, string> = {
  state_unavailable:
    "Restore access to the saved state directory before changing it.",
  recovery_unavailable:
    "Recovery records could not be checked. Refresh status before changing the state directory.",
  recovery_pending:
    "Resolve unfinished tasks and retire managed snapshots before changing the state directory.",
};
type HostStatus = {
  platform?: { unraid: string; distribution: string; base: string };
  compatible?: boolean;
  tasksBusy?: boolean;
  debugUntil?: string;
  notificationStatus?: string;
};
type FlushStatus = {
  revision: string;
  lastWrite?: string;
  legacyModified?: string;
  next?: string;
  previousFailed?: boolean;
  unavailable?: boolean;
  advice?: { medium: string; minutes: number };
};
const mediaLabels: Record<string, string> = {
  ssd: "Solid-state pool",
  hdd: "Rotating disks",
  mixed: "Mixed SSD and rotating disks",
  removable: "USB or removable storage",
  unknown: "Device type unknown",
};
type StorageCheck = {
  historyPools?: string[];
  stateChangeBlocked?: string;
  revision: string;
  failures: Partial<Record<PathKey, string>>;
};
const enabled = (value: boolean) => t(value ? "Enabled" : "Disabled");
const orBlank = (value?: string) => value || t("Not configured");

function applyProblems(s: Settings): string[] {
  const reasons: string[] = [];
  if (
    !Number.isInteger(s.sampleSeconds) ||
    s.sampleSeconds < 10 ||
    s.sampleSeconds > 3600
  )
    reasons.push(
      t("Monitoring") +
        " · " +
        t("Enter a whole interval from 10 to 3600 seconds."),
    );
  const minutes = (s.historyFlushHours ?? 12) * 60;
  if (
    !Number.isFinite(minutes) ||
    minutes < 1 ||
    minutes > 1440 ||
    Math.abs(minutes - Math.round(minutes)) > 1e-8
  )
    reasons.push(t("Choose a whole number of minutes from 1 to 1440."));
  for (const [index, key] of paths.entries()) {
    const path = s[key];
    if (!path) continue;
    if (
      !/^\/mnt\/[^/]+\/.+/.test(path) ||
      /^\/mnt\/(?:user0?|disk[^/]*)\//.test(path) ||
      path
        .split("/")
        .slice(1)
        .some((p) => !p || p === "." || p === "..") ||
      /[\r\n\0]/.test(path)
    )
      reasons.push(
        t(fields[key]) +
          " · " +
          t(
            "Use a directory inside a direct pool path such as /mnt/cache/avm/state.",
          ),
      );
    for (const other of paths.slice(0, index)) {
      const b = s[other];
      if (
        b &&
        (path === b || path.startsWith(b + "/") || b.startsWith(path + "/"))
      )
        reasons.push(
          t(fields[key]) +
            " / " +
            t(fields[other]) +
            " · " +
            t("Choose separate directories. One cannot contain the other."),
        );
    }
  }
  if (!s.stateDirectory) {
    if (s.hosts?.length || s.backupTargets?.length)
      reasons.push(
        t("Remote host connections require a state directory in Storage."),
      );
    if (
      s.backupSchedules?.length ||
      s.snapshotSchedules?.length ||
      Object.keys(s.startupRules || {}).length
    )
      reasons.push(
        t(
          "Existing schedules or startup policies require the state directory.",
        ),
      );
  }
  if (!s.backupDirectory && s.backupSchedules?.some((row) => row.enabled))
    reasons.push(t("Enabled backup schedules require the backup directory."));
  if (
    (!s.stateDirectory || !s.backupDirectory) &&
    Object.keys(s.retainBackups || {}).length
  )
    reasons.push(
      t("Backup retention policies require both state and backup directories."),
    );
  for (const p of s.hosts || []) {
    if (
      !p.label.trim() ||
      !p.address.trim() ||
      !p.hostKey.trim() ||
      !Number.isInteger(p.port) ||
      p.port < 1 ||
      p.port > 65535
    ) {
      reasons.push(
        t("Hosts & Connections") +
          " · " +
          t(
            "Enter a host label, address, SSH port and pinned public key for each remote host.",
          ),
      );
      break;
    }
  }
  return reasons;
}

export function settingsView(
  saved: Settings,
  selected: string,
  remember: (name: string, initial: boolean) => void,
  action: (fn: () => Promise<void>) => Promise<void>,
  save: (s: Settings) => Promise<void>,
  reload: () => Promise<void>,
  download: (name: string, data: unknown) => void,
) {
  const next = structuredClone(saved);
  const form = el("form", "", "avm-settings");
  form.onsubmit = (e) => e.preventDefault();
  const editors = new Map<string, HTMLElement>();
  const facts = el("section", "", "avm-card avm-settings-facts"),
    list = el("dl");
  facts.setAttribute("aria-label", t("Saved values"));
  const conditions = el("div", "", "avm-guidance avm-blocked"),
    readout = el("div");
  const footer = el("div", "", "avm-settings-actions"),
    pending = el("span"),
    errors = el("div", "", "avm-guidance avm-blocked");
  pending.className = "avm-settings-pending";
  pending.tabIndex = -1;
  errors.setAttribute("aria-live", "polite");
  const apply = button(
    "Apply changes",
    () =>
      void action(async () => {
        if (apply.disabled) return;
        try {
          await save(next);
        } catch (e) {
          saveError = (e as Error).message;
          update();
        }
      }),
    "avm-primary",
  );
  const reloadSaved = button(
    "Discard edits and reload",
    () => void action(reload),
  );
  let active = categories[0],
    status: HostStatus | undefined,
    checked: StorageCheck | undefined;
  let rounds: FlushStatus | undefined;
  let roundsPending = false,
    roundsError = false;
  let refreshTimer: ReturnType<typeof setTimeout> | undefined;
  let statusError = "",
    storageError = "",
    saveError = "",
    statusPending = false,
    storagePending = false,
    storageRequested = false;
  const changed = (k: Key) =>
    k === "hosts" || k === "backupTargets"
      ? JSON.stringify(saved[k] || []) !== JSON.stringify(next[k] || [])
      : (next[k] ?? "") !== (saved[k] ?? "");
  const switchControl = (k: Switch) => {
    const n = input("", "checkbox");
    n.checked = next[k];
    n.onchange = () => {
      next[k] = n.checked;
    };
    return n;
  };
  const toggle = (k: Switch) => field(fields[k], switchControl(k));
  function editor(name: string, description?: string) {
    const panel = el("section", "", "avm-card");
    panel.append(el("h2", t(name)));
    if (description) panel.append(el("p", t(description)));
    editors.set(name, panel);
    return panel;
  }
  const addPaths = (c: HTMLElement, keys: PathKey[]) => {
    for (const key of keys) {
      const n = input(next[key] || "");
      n.oninput = () => {
        next[key] = n.value;
      };
      c.append(browseField(fields[key], n));
    }
  };
  editor("General").append(toggle("enabled"), toggle("allowChanges"));
  const storage = editor(
    "Storage",
    "Use an existing root-owned directory with permissions 0700 on a mounted local pool. Runtime data never falls back to the boot device.",
  );
  addPaths(storage, storageKeys);
  storage.append(
    el(
      "p",
      t(
        "Stopped VM backups use this destination. Recovery files use the separate restore directory.",
      ),
    ),
  );
  addPaths(editor("Templates & Provisioning"), templateKeys);
  const interval = input(String(next.sampleSeconds), "number");
  interval.min = "10";
  interval.max = "3600";
  interval.required = true;
  interval.oninput = () => {
    next.sampleSeconds = interval.valueAsNumber;
  };
  editor(
    "Monitoring",
    "Source: local libvirt domain counters sampled per VM. Unraid VM Usage has its own refresh interval.",
  ).append(toggle("monitoring"), field(fields.sampleSeconds, interval));
  const location = historyLocation(saved.historyDirectory || "", (value) => {
    next.historyDirectory = value;
  });
  const hist = switchControl("history");
  const flush = input(
    String(Math.round((next.historyFlushHours ?? 12) * 60)),
    "number",
  );
  flush.min = "1";
  flush.max = "1440";
  flush.required = true;
  flush.oninput = () => {
    next.historyFlushHours = flush.valueAsNumber / 60;
  };
  const recommended = button("Use recommended interval", () => {
    const advice = rounds?.advice;
    if (!advice || recommended.disabled) return;
    flush.value = String(advice.minutes);
    next.historyFlushHours = advice.minutes / 60;
    edit();
  });
  editor(
    "Persistent history",
    "Samples stay in RAM until the next pool write. Use the recommendation for your data pool. The Unraid boot device is excluded. A restart discards samples still in RAM.",
  ).append(
    field(fields.history, hist),
    location.root,
    field(fields.historyFlushHours, flush),
    recommended,
  );
  const logs = editor(
    "Logging & Diagnostics",
    "Warnings and errors stay in RAM. No external usage telemetry is sent.",
  );
  const logOutput = el("div");
  const debug = (on: boolean) =>
    void action(async () => {
      await api("", { action: "logging.debug", enabled: on });
      await readStatus();
    });
  const debugOn = button("Enable debug for 15 minutes", () => debug(true)),
    debugOff = button("Stop debug logging", () => debug(false));
  logs.append(
    toggle("logging"),
    debugOn,
    debugOff,
    button(
      "Download compatibility report",
      () =>
        void action(async () =>
          download("advanced-vm-compatibility.json", await api("diagnostics")),
        ),
    ),
    logOutput,
  );
  const protection = editor(
    "Backups & Snapshots",
    "Select a VM and open Automation to edit its schedules. Backup downtime and retention are in its Backups tab.",
  );
  const scheduleOutput = el("div");
  protection.append(scheduleOutput);
  editor(
    "Notifications",
    "Send protection task outcomes and skipped schedules through the native Unraid notification settings.",
  ).append(toggle("notifications"));

  function summary(title: string) {
    switch (title) {
      case "General":
        return enabled(saved.enabled);
      case "Storage":
        return (
          storageKeys.filter((k) => saved[k]).length +
          " / " +
          storageKeys.length
        );
      case "Templates & Provisioning":
        return (
          templateKeys.filter((k) => saved[k]).length +
          " / " +
          templateKeys.length
        );
      case "Monitoring":
        return saved.monitoring ? saved.sampleSeconds + " s" : enabled(false);
      case "Persistent history":
        return saved.history && !historyPath(saved)
          ? t("Waiting for a telemetry destination")
          : enabled(saved.history);
      case "Logging & Diagnostics":
        return enabled(saved.logging);
      case "Notifications":
        return enabled(saved.notifications);
      case "External backup destinations":
        return String(saved.backupTargets?.length || 0);
      case "Hosts & Connections":
        return t("Remote hosts") + " · " + (saved.hosts?.length || 0);
      case "Backups & Snapshots":
        return (
          t("Enabled schedules") +
          " · " +
          (enabledBackupSchedules(saved) +
            (saved.snapshotSchedules || []).filter((s) => s.enabled).length)
        );
    }
  }
  function storageRelevant() {
    return [
      "Storage",
      "Templates & Provisioning",
      "Persistent history",
      "Backups & Snapshots",
      "Hosts & Connections",
    ].includes(active.title);
  }
  async function readStatus() {
    if (statusPending) return;
    statusPending = true;
    try {
      status = await api("status");
      statusError = "";
    } catch (e) {
      status = undefined;
      statusError = (e as Error).message;
    } finally {
      statusPending = false;
      update();
    }
  }
  async function checkStorage() {
    if (storagePending) return;
    storagePending = storageRequested = true;
    try {
      checked = await api("settings-storage");
      location.setPools(checked?.historyPools || []);
      storageError = "";
    } catch (e) {
      checked = undefined;
      storageError = (e as Error).message;
    } finally {
      storagePending = false;
      update();
    }
  }
  async function readRounds() {
    if (roundsPending) return;
    roundsPending = true;
    roundsError = false;
    try {
      rounds = await api("history-status");
    } catch {
      rounds = undefined;
      roundsError = true;
    } finally {
      roundsPending = false;
      update();
      clearTimeout(refreshTimer);
      // Re-read around the next sampling opportunity while this panel is open.
      const nextAt = Date.parse(rounds?.next || "");
      if (Number.isFinite(nextAt)) {
        const due = Math.max(Date.now() + 60000, nextAt + 5000);
        const tick = () => {
          if (!form.isConnected || active.title !== "Persistent history")
            return;
          if (!document.hidden && Date.now() >= due) void readRounds();
          else
            refreshTimer = setTimeout(
              tick,
              Math.max(
                1000,
                Math.min(60000, due > Date.now() ? due - Date.now() : 60000),
              ),
            );
        };
        refreshTimer = setTimeout(tick, Math.min(60000, due - Date.now()));
      }
    }
  }
  const refresh = button("Refresh status", () => {
    if (active.title === "Persistent history") void readRounds();
    void readStatus();
    if (storageRelevant()) void checkStorage();
  });
  facts.append(el("h3", t("Saved values")), list, readout, refresh);
  footer.append(apply, pending, reloadSaved);
  function row(name: string, value: string) {
    list.append(el("dt", t(name)), el("dd", value));
  }
  function update() {
    const reasons: string[] = [];
    const problem = (text: string) => reasons.push(t(text));
    list.replaceChildren();
    readout.replaceChildren();
    for (const k of active.keys) {
      const val = saved[k];
      if (k === "historyDirectory") {
        row(fields[k], orBlank(historyPath(saved)));
      } else if (k === "historyFlushHours") {
        row(
          fields[k],
          String(Math.round((saved.historyFlushHours ?? 12) * 60)),
        );
      } else if (k === "backupTargets") {
        row(fields[k], String(saved.backupTargets?.length || 0));
        for (const target of saved.backupTargets || []) {
          row(target.name, target.kind === "nas" ? target.path || "" : [target.endpoint, target.bucket, target.prefix].join(" / "));
        }
      } else if (k === "hosts") {
        row(fields[k], String(saved.hosts?.length || 0));
        for (const p of saved.hosts || []) {
          list.append(el("dt", p.label));
          const item = el("dd"),
            key = el("details");
          key.append(
            el("summary", t("Pinned Ed25519 host public key")),
            el("code", p.hostKey),
          );
          item.append(el("span", p.address + " · " + p.port), key);
          list.append(item);
        }
      } else
        row(
          fields[k],
          typeof val === "boolean"
            ? enabled(val)
            : orBlank(val === undefined ? undefined : String(val)),
        );
    }
    const dir = (key: PathKey) => row(fields[key], orBlank(saved[key]));
    let related: PathKey[] = [];
    const serviceOff = () => problem("The service is disabled in General.");
    switch (active.title) {
      case "General":
        if (status?.platform) {
          row("Unraid version", orBlank(status.platform.unraid));
          row("Operating system base", orBlank(status.platform.base));
        }
        if (!next.enabled) serviceOff();
        else if (!next.allowChanges)
          problem("Experimental VM changes are disabled.");
        if (!next.stateDirectory)
          problem(
            "Choose a state directory in Storage before running VM changes.",
          );
        if (status?.compatible === false)
          problem("This host version does not support VM changes.");
        break;
      case "Storage":
        related = storageKeys;
        if (!next.stateDirectory)
          problem(
            "Choose a state directory in Storage before running VM changes.",
          );
        break;
      case "Templates & Provisioning":
        related = templateKeys;
        if (!next.templateDirectory || !next.instanceDirectory)
          problem(
            "Provisioning from a template requires both a template directory and a provisioned VM directory.",
          );
        break;
      case "Monitoring":
        row("Destination", t("RAM"));
        row("RAM retention", t("Up to 24 hours"));
        if (!next.enabled) serviceOff();
        if (!next.monitoring)
          problem(
            "Automatic collection is off. The interval is used when collection resumes.",
          );
        break;
      case "Persistent history":
        related = [
          saved.historyDirectory ? "historyDirectory" : "stateDirectory",
        ];
        const locationChanged = historyPath(next) !== historyPath(saved);
        const current =
          rounds?.revision === saved.revision ? rounds : undefined;
        const missing =
          roundsError || rounds?.unavailable || (rounds && !current);
        const advice = current?.advice;
        const pendingRead = !rounds && !roundsError;
        recommended.disabled =
          !advice || !!missing || locationChanged || roundsPending;
        const empty = missing
          ? t("Unavailable")
          : pendingRead
            ? t("Loading")
            : t("No batch recorded");
        const stamp = (value: string) => new Date(value).toLocaleString();
        if (current?.legacyModified)
          row(
            "Database last modified (older version)",
            stamp(current.legacyModified),
          );
        else
          row(
            "Last successful pool write",
            current?.lastWrite ? stamp(current.lastWrite) : empty,
          );
        row(
          "Next scheduled round",
          current?.next
            ? stamp(current.next)
            : missing
              ? t("Unavailable")
              : pendingRead
                ? t("Loading")
                : t("Not scheduled"),
        );
        if (advice) {
          row(
            "Pool media",
            t(mediaLabels[advice.medium] || mediaLabels.unknown),
          );
          row("Recommended interval (minutes)", String(advice.minutes));
        }
        if (locationChanged) {
          row("Selected destination", orBlank(historyPath(next)));
          problem(
            "After applying, charts read from the new destination. Existing history stays in its original directory. Select it again to view those samples.",
          );
          problem(
            "Save the new telemetry destination to get its interval recommendation.",
          );
        }
        if (current?.previousFailed)
          problem(
            "The previous history write failed. Pending samples are kept within the RAM limits.",
          );
        if (missing)
          problem(
            "Could not read the current history status. Check the telemetry destination and refresh.",
          );
        if (!historyPath(next))
          problem(
            "Choose a telemetry pool here or set a state directory in Storage.",
          );
        if (!next.enabled || !next.monitoring)
          problem(
            "New history samples require both the service and local monitoring.",
          );
        break;
      case "Logging & Diagnostics": {
        row("Destination", t("RAM"));
        row("Log buffer limit", "8 MiB");
        const until = Date.parse(status?.debugUntil || "");
        const running = until > Date.now();
        row(
          "Debug logging",
          status
            ? running
              ? new Date(until).toLocaleString()
              : enabled(false)
            : t("Unavailable"),
        );
        debugOn.disabled = !saved.logging || running || statusPending;
        debugOff.disabled = !!status && !running;
        if (!saved.logging)
          problem(
            "Enable ordinary logging and apply the change before starting debug logging.",
          );
        break;
      }
      case "Backups & Snapshots":
        related = ["stateDirectory", "backupDirectory", "restoreDirectory"];
        row("Enabled backup schedules", String(enabledBackupSchedules(saved)));
        row(
          "Enabled snapshot schedules",
          String(saved.snapshotSchedules?.filter((s) => s.enabled).length || 0),
        );
        dir("backupDirectory");
        dir("restoreDirectory");
        if (!next.enabled) serviceOff();
        if (!next.allowChanges)
          problem("Experimental VM changes are disabled.");
        if (!next.stateDirectory || !next.backupDirectory)
          problem(
            "Scheduled backups require state and backup directories in Storage.",
          );
        if (!next.restoreDirectory)
          problem(
            "Select a restore directory in Storage before staging a recovery.",
          );
        break;
      case "Notifications":
        if (!next.enabled) serviceOff();
        if (status) {
          const delivery: Record<string, string> = {
            submitted: "Last notification submitted to Unraid.",
            storage_blocked:
              "Delivery blocked. Select RAM or a direct pool for the Unraid notification archive.",
            delivery_failed: "Native notification delivery failed.",
            queue_full: "Notification queue was full. Check task activity.",
          };
          const last = t(
            delivery[status.notificationStatus || ""] ||
              "No notification delivery recorded since startup.",
          );
          readout.append(
            el(
              "p",
              last,
              ["storage_blocked", "delivery_failed", "queue_full"].includes(
                status.notificationStatus || "",
              )
                ? "avm-guidance avm-blocked"
                : "",
            ),
          );
        }
        break;
      case "Hosts & Connections":
        related = ["stateDirectory"];
        if (!saved.stateDirectory)
          problem(
            "Apply a state pool directory before creating a pairing key.",
          );
        if ((next.hosts?.length || 0) >= 8)
          problem("At most eight remote hosts can be configured.");
        break;
    }
    const stale =
      !!checked?.revision &&
      !!saved.revision &&
      checked.revision !== saved.revision;
    const storageNotice = (message: string) =>
      readout.append(el("p", message, "avm-guidance avm-blocked"));
    if (storageRelevant() && !stale) {
      if (storageError)
        storageNotice(t("Storage check failed") + " · " + storageError);
      for (const key of related) {
        const failure = checked?.failures?.[key];
        if (failure) storageNotice(t(fields[key]) + " · " + failure);
      }
      if (
        checked?.failures &&
        related.some((k) => saved[k]) &&
        related.every((k) => !checked?.failures[k])
      )
        readout.append(
          el(
            "p",
            t("Configured pool paths passed the storage check."),
            "avm-settings-note",
          ),
        );
    }
    if (active.title === "Storage" && !stale && checked?.stateChangeBlocked)
      storageNotice(
        t(
          stateMoveMessages[checked.stateChangeBlocked] ||
            checked.stateChangeBlocked,
        ),
      );
    if (statusError)
      reasons.push(t("Status unavailable") + " · " + statusError);
    const dirty = categories.filter((c) => c.keys.some(changed));
    const issues = applyProblems(next);
    if (location.missing())
      issues.push(
        t("Enter an existing private directory on a mounted data pool."),
      );
    if (!stale && changed("stateDirectory") && checked?.stateChangeBlocked)
      issues.push(
        t(
          stateMoveMessages[checked.stateChangeBlocked] ||
            checked.stateChangeBlocked,
        ),
      );
    if (stale)
      issues.push(
        t(
          "Settings changed on the server. Reload the saved values before applying.",
        ),
      );
    if (
      status?.tasksBusy &&
      ([...storageKeys, ...templateKeys].some(changed) || !next.enabled)
    )
      issues.push(
        t(
          "Wait for active tasks before changing service storage or disabling the service.",
        ),
      );
    if (
      status?.tasksBusy &&
      (active.title === "Storage" ||
        active.title === "Templates & Provisioning" ||
        active.title === "General")
    )
      problem(
        "Wait for active tasks before changing service storage or disabling the service.",
      );
    conditions.replaceChildren(...reasons.map((r) => el("p", r)));
    if (reasons.length && dirty.length)
      conditions.prepend(el("strong", t("With pending settings")));
    pending.textContent = dirty.length
      ? t("Unsaved changes") + " · " + dirty.map((c) => t(c.title)).join(", ")
      : t("No changes to save");
    errors.replaceChildren(
      ...[...issues, ...(saveError ? [saveError] : [])].map((x) => el("p", x)),
    );
    apply.disabled = !dirty.length || !!issues.length;
    reloadSaved.hidden = !dirty.length && !stale && !saveError;
  }
  function edit() {
    saveError = "";
    update();
  }
  form.addEventListener("input", edit);
  form.addEventListener("change", edit);
  form.append(
    sectionMenu(
      "Settings sections",
      categories.map((c) => ({
        ...c,
        detail: summary(c.title),
        describeDetail: true,
        open: () => {
          active = c;
          clearTimeout(refreshTimer);
          const wrap = el("div", "", "avm-settings-detail"),
            cols = el("div", "", "avm-settings-columns"),
            editor =
              editors.get(c.title) ||
              (c.title === "External backup destinations"
                ? destinationSettings(next, saved, edit)
                : hostSettings(next, saved, edit));
          editors.set(c.title, editor);
          const heading = editor.querySelector("h2")!;
          const intro = heading.nextElementSibling;
          (intro?.matches("p") ? intro : heading).after(conditions);
          cols.append(editor, facts);
          wrap.append(cols, errors, footer);
          update();
          if (storageRelevant() && !storageRequested) void checkStorage();
          if (c.title === "Logging & Diagnostics") {
            readWhileOpen(
              logOutput,
              async () => {
                const { entries } = await api("logs");
                if (!logOutput.isConnected) return;
                logOutput.replaceChildren(
                  entries?.length
                    ? el(
                        "pre",
                        entries
                          .map(
                            (entry: {
                              at: string;
                              data: {
                                level: string;
                                code: string;
                                message: string;
                              };
                            }) =>
                              [
                                new Date(entry.at).toLocaleString(),
                                entry.data.level,
                                entry.data.code,
                                entry.data.message,
                              ].join(" · "),
                          )
                          .join("\n"),
                        "avm-log",
                      )
                    : el("p", t("No recent log entries.")),
                );
              },
              saved.enabled && saved.logging ? 30000 : 0,
            );
          }
          if (c.title === "Notifications")
            readWhileOpen(
              editor,
              readStatus,
              saved.enabled && saved.notifications ? 60000 : 0,
            );
          if (c.title === "Backups & Snapshots")
            scheduleOutput.replaceChildren(scheduleActivity());
          if (c.title === "Persistent history") void readRounds();
          return wrap;
        },
      })),
      selected,
      remember,
      true,
    ),
  );
  void readStatus();
  return form;
}
