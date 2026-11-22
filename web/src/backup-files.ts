// SPDX-License-Identifier: GPL-2.0-only
import { api } from "./api";
import { button, el, field } from "./dom";
import { t } from "./i18n";
import { readWhileOpen } from "./live-read";
import { reviewed } from "./provisioning";
import type { BackupSet } from "./backups";
import type { Change, Job, Plan, Settings } from "./types";
type FileEntry = {
  name: string;
  kind: string;
  bytes: number;
  modified: string;
  blocked?: string;
};
type FileReport = {
  selection: Change;
  output?: string;
  result: {
    volumes?: { name: string; filesystem: string; blocked?: string }[];
    entries?: FileEntry[];
    file?: FileEntry;
    sha256?: string;
  };
};

export function backupFiles(
  set: BackupSet,
  settings: Settings,
  jobs: Job[],
  directory: string,
) {
  const root = el("section", "", "avm-card avm-file-recovery"),
    disk = el("select"),
    status = el("p"),
    content = el("div"),
    controls = el("div");
  root.append(
    el("h4", t("Recover individual files")),
    el(
      "p",
      t(
        "Browse a verified backup in a temporary helper without networking. Export ordinary ext4 or NTFS files to a new folder on the restore pool. The VM and backup remain unchanged.",
      ),
    ),
  );
  root.append(
    el(
      "p",
      t(
        "The file browser exports ordinary files up to 8 GiB. For BitLocker, Windows permissions or alternate data streams, export the disk and open it read-only in Windows.",
      ),
    ),
    el(
      "p",
      t(
        "The first browse verifies the complete disk checksum. Subsequent reads reuse a short-lived RAM verification while the source identity is unchanged.",
      ),
    ),
  );
  const reason =
    set.status !== "completed" || !set.vmId
      ? "Select a completed backup first."
      : !settings.enabled || !settings.allowChanges
        ? "Enable experimental changes in Settings to run this operation."
        : !settings.stateDirectory ||
            !settings.restoreDirectory ||
            settings.restoreDirectory === directory
          ? "Choose a separate restore directory on a pool in Storage settings."
          : "";
  if (reason) {
    root.append(el("p", t(reason), "avm-guidance avm-blocked"));
    return root;
  }
  for (const target of set.diskTargets || []) {
    const o = el("option", target);
    o.value = target;
    disk.append(o);
  }
  const matching = (items: Job[]) =>
    items
      .filter(
        (j) =>
          j.plan.change.kind.startsWith("backup.files.") &&
          j.plan.change.target === set.id &&
          j.plan.change.vmId === set.vmId &&
          j.plan.before?.repository === directory &&
          j.plan.before?.destination === settings.restoreDirectory,
      )
      .sort((a, b) => (b.updated || "").localeCompare(a.updated || ""));
  const recent = matching(jobs)[0];
  if (
    recent &&
    [...disk.options].some((o) => o.value === recent.plan.change.value)
  )
    disk.value = recent.plan.change.value || "";
  status.setAttribute("role", "status");
  root.append(field("Backup disk", disk), controls, status, content);
  let lastTaskID = "";
  let generation = 0,
    busy = false;
  const build = (kind: string, volume = "", path = ""): Change => ({
    kind,
    mode: "read-only",
    vmId: set.vmId!,
    target: set.id,
    value: disk.value,
    format: volume,
    extra: path,
  });
  const setBusy = (value: boolean) => {
    busy = value;
    disk.disabled = value;
    root
      .querySelectorAll<HTMLButtonElement>("button[data-file-browse]")
      .forEach((b) => (b.disabled = value));
  };
  const show = (report: FileReport) => {
    if (
      report.selection.target !== set.id ||
      report.selection.vmId !== set.vmId ||
      report.selection.value !== disk.value
    )
      throw Error(t("Recovery result identity mismatch."));
    content.replaceChildren();
    if (report.output) {
      content.append(
        el("p", t("Recovered file verified on the pool.")),
        el("code", report.output),
        el("p", "SHA-256" + ": " + report.result.sha256),
      );
      if(report.selection.mode==="windows-vhdx") {
        content.append(el("p",t("Copy the verified VHDX to a Windows recovery workstation. In Disk Management, choose Attach VHD and select Read-only. Unlock the volume in Windows if prompted.")),
          el("p",t("Copy the required files to a new NTFS folder. Use Robocopy with /COPYALL and backup privileges to preserve permissions and alternate data streams.")));
      }
      const volumes = button("Browse volumes", () =>
        navigate(build("backup.files.browse")),
      );
      content.append(volumes);
      return;
    }
    if (report.result.volumes) {
      content.append(el("h5", t("Volumes")));
      for (const v of report.result.volumes) {
        const row = el("div", "", "avm-guidance");
        row.append(el("strong", v.name + " · " + v.filesystem));
        if (v.blocked) row.append(el("p", t(v.blocked)));
        const open = button("Browse files", () =>
          navigate(build("backup.files.browse", v.name, ".")),
        );
        open.disabled = !!v.blocked;
        row.append(open);
        content.append(row);
      }
      return;
    }
    const path = report.selection.extra || ".",
      volume = report.selection.format || "";
    content.append(el("p", volume + " / " + (path === "." ? "" : path)));
    const up = button(path === "." ? "Browse volumes" : "Parent folder", () =>
      navigate(
        path === "."
          ? build("backup.files.browse")
          : build(
              "backup.files.browse",
              volume,
              path.includes("/")
                ? path.substring(0, path.lastIndexOf("/"))
                : ".",
            ),
      ),
    );
    up.dataset.fileBrowse = "true";
    content.append(up);
    const table = el("table", "", "avm-table"),
      head = el("tr");
    for (const label of ["Name", "Type", "Size", "Actions"])
      head.append(el("th", t(label)));
    table.append(head);
    for (const item of report.result.entries || []) {
      const row = el("tr"),
        actions = el("td"),
        filePath = path === "." ? item.name : path + "/" + item.name;
      row.append(
        el("td", item.name),
        el(
          "td",
          t(
            (
              {
                file: "File",
                directory: "Folder",
                special: "Special file",
              } as Record<string, string>
            )[item.kind] || item.kind,
          ),
        ),
        el(
          "td",
          item.kind === "file"
            ? new Intl.NumberFormat().format(item.bytes) + " B"
            : "",
        ),
        actions,
      );
      if (item.blocked) actions.append(el("p", t(item.blocked)));
      else if (item.kind === "directory") {
        const open = button("Open folder", () =>
          navigate(build("backup.files.browse", volume, filePath)),
        );
        open.dataset.fileBrowse = "true";
        actions.append(open);
        reviewed(
          actions,
          "Review folder export",
          "Export folder as TAR",
          () => ({
            ...build("backup.files.export", volume, filePath),
            mode: "folder-archive",
          }),
          (p) => p.before.output,
          () => (busy ? [t("Wait for the active file recovery task.")] : []),
          async (job) => {
            await follow(job.id);
          },
        );
      } else if (item.kind === "file") {
        reviewed(
          actions,
          "Review file export",
          "Export file to pool",
          () => build("backup.files.export", volume, filePath),
          (p) => p.before.output,
          () => (busy ? [t("Wait for the active file recovery task.")] : []),
          async (j) => {
            await follow(j.id);
          },
        );
      }
      table.append(row);
    }
    content.append(table);
    if (!report.result.entries?.length)
      content.append(el("p", t("This directory is empty.")));
  };
  const follow = async (id: string) => {
    lastTaskID = id;
    const current = ++generation;
    setBusy(true);
    status.textContent = t(
      "Checking the backup and reading files. The task continues if this page is closed.",
    );
    try {
      for (let attempt = 0; attempt < 3600; attempt++) {
        if (current !== generation || !root.isConnected) return;
        const rows: Job[] = await api("tasks", undefined, { vmId: set.vmId! });
        const job = rows.find((j) => j.id === id);
        if (job?.state === "succeeded") {
          const report: FileReport = await api("backup-files", undefined, {
            taskId: id,
          });
          if (current === generation && root.isConnected) {
            setBusy(false);
            show(report);
            status.textContent = t("File recovery result verified.");
          }
          return;
        }
        if (
          job &&
          ["failed", "cancelled", "recovery_required", "partial"].includes(
            job.state,
          )
        )
          throw Error(
            t(
              job.message ||
                "File recovery did not complete. Open Tasks to inspect the result. Incomplete files must not be used.",
            ),
          );
        await new Promise((resolve) => setTimeout(resolve, 2000));
      }
    } catch (e) {
      if (current === generation && root.isConnected)
        status.textContent = t((e as Error).message);
    } finally {
      if (current === generation) setBusy(false);
    }
  };
  const navigate = async (change: Change) => {
    if (busy) return;
    setBusy(true);
    content.replaceChildren();
    status.textContent = t("Preparing a read-only file browser…");
    try {
      const p: Plan = await api("", { action: "plan", change });
      if (
        p.change.kind !== change.kind ||
        p.change.vmId !== change.vmId ||
        p.change.target !== change.target ||
        p.change.value !== change.value ||
        (p.change.format || "") !== (change.format || "") ||
        (p.change.extra || "") !== (change.extra || "")
      )
        throw Error(t("Review does not match this operation."));
      const j: { id: string } = await api("", {
        action: "submit",
        planId: p.id,
        key: p.id,
      });
      await follow(j.id);
    } catch (e) {
      status.textContent = t((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  const browse = button("Browse backup files", () =>
    navigate(build("backup.files.browse")),
  );
  browse.dataset.fileBrowse = "true";
  browse.disabled = !disk.options.length;
  controls.append(browse);
  const windows=el("div");
  const drawWindows=()=> {
    windows.replaceChildren();
    reviewed(windows,"Review Windows recovery disk","Export verified VHDX",()=>({...build("backup.files.export"),mode:"windows-vhdx"}),
      p=>[t("Required space including reserve")+" "+(Number(p.before.requiredBytes)/2**30).toFixed(2)+" GiB",p.before.output].join(" · "),
      ()=>busy||!disk.value?[t("Select an available backup disk.")]:[],async job=>{await follow(job.id)});
  };
  controls.append(windows);drawWindows();
  disk.onchange = () => {
    drawWindows();
    generation++;
    content.replaceChildren();
    status.textContent = "";
  };
  readWhileOpen(
    root,
    async () => {
      if (busy) return;
      const rows: Job[] = await api("tasks", undefined, { vmId: set.vmId! });
      const latest = matching(rows).find(
        (j) => j.plan.change.value === disk.value,
      );
      if (latest && latest.id !== lastTaskID) await follow(latest.id);
    },
    15000,
  );
  return root;
}
