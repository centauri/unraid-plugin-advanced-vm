// SPDX-License-Identifier: GPL-2.0-only
import { t } from "./i18n";

const help = new Map<string, string>();
function explain(fields: string[], text: string) {
  for (const field of fields) help.set(field, text);
}
explain(["Enable service"], "Enable the local task service for VM management.");
explain(
  ["Enable experimental VM changes"],
  "Allow reviewed operations to modify VMs. Disk and snapshot checks still apply.",
);
explain(
  ["State directory"],
  "Select a private directory on an always-mounted pool for job recovery records.",
);
explain(
  ["Restore directory"],
  "Restored files are staged here before a VM is registered.",
);
explain(
  ["Default backup directory"],
  "New backup sets use this destination. Existing sets stay in their original directory.",
);
explain(
  ["Transfer directory"],
  "Store import sources and portable exports on this data pool.",
);
explain(
  ["Template directory"],
  "Published templates and their images are stored here.",
);
explain(
  ["Provisioned VM directory"],
  "New VMs created from templates get their own files here.",
);
explain(
  ["Collect local statistics"],
  "Collect CPU, memory and I/O counters in RAM at the selected interval.",
);
explain(
  ["Sample interval in seconds"],
  "A longer interval samples less often and uses fewer host resources.",
);
explain(
  ["Record ordinary logs"],
  "Keep recent plugin warnings and errors in the RAM buffer.",
);
explain(
  ["Telemetry storage"],
  "Selecting a pool creates a private telemetry directory when you apply.",
);
explain(
  ["Custom telemetry directory"],
  "Choose an existing root-owned directory with permissions 0700 on a mounted data pool.",
);
explain(
  ["Store metric history on a pool"],
  "Save batches of collected metrics to the configured pool while monitoring is enabled.",
);
explain(
  ["Enable native task notifications"],
  "Use the host notification settings for task outcomes and skipped schedules.",
);
explain(
  [
    "Host label",
    "Hostname or IP address",
    "SSH port",
    "Pinned Ed25519 host public key",
  ],
  "Use the remote host’s SSH connection details. Verify its public host key on that host before pairing.",
);
explain(
  ["Group", "Tags separated by commas"],
  "Use groups and tags to filter the overview. Disk locations are independent of these labels.",
);
explain(
  ["Operation", "Disk operation", "Adapter operation"],
  "Select an operation to see its supported targets, conditions and application modes.",
);
explain(
  ["Apply mode", "Application mode", "Disk apply mode", "Adapter apply mode"],
  "Live affects the current session. Saved configuration takes effect at the next full start.",
);
explain(
  ["Target", "Disk target", "Adapter to remove", "Disk to remove"],
  "Check the device identity against the active and saved configuration before continuing.",
);
explain(
  ["New total capacity in bytes","New total capacity"],
  "Choose the final disk size. Grow the partition and filesystem inside the guest afterwards.",
);
explain(
  ["Host CPU set"],
  "Enter online host CPU numbers, for example 0-3,6. The selected thread will run on those CPUs.",
);
explain(
  ["CPU quota in microseconds", "CPU period in microseconds"],
  "The quota is CPU time allowed per period. A quota of -1 removes the limit.",
);
explain(
  ["Memory in KiB","Balloon target"],
  "Choose a balloon target within the configured guest memory. The guest driver must respond.",
);
explain(
  ["Value", "Bandwidth in KiB per second", "Limit type"],
  "Use the units shown for the selected operation. Review the current value for this target first.",
);
explain(
  ["ISO image path", "ISO image (optional)", "Installer ISO"],
  "Choose an ISO on a local pool or its ZFS dataset, for example /mnt/data-pool/isos/installer.iso. The ISO is used read-only.",
);
explain(
  ["Image path", "Image format"],
  "Use an existing, independent disk image and select its actual RAW or QCOW2 format.",
);
explain(
  ["Disk PCI address", "Guest PCI address"],
  "Select a free slot prepared in the guest topology for the chosen mode.",
);
explain(
  ["Bridge", "Destination bridge override", "Destination bridge (optional)"],
  "Select the host bridge that should carry guest traffic. Check the network mapping before applying.",
);
explain(
  ["MAC address"],
  "Use a unique unicast MAC address for the new adapter.",
);
explain(
  ["Requested total vCPUs", "Maximum vCPUs at next start"],
  "Enter a total CPU count. Live additions require capacity reserved at the last full start.",
);
explain(
  [
    "Additional memory (MiB)",
    "Memory ceiling in MiB (0 keeps existing reservation)",
  ],
  "Memory hotplug needs reserved address space and a free DIMM slot.",
);
explain(
  ["Disk to relocate", "Destination directory on a pool"],
  "Choose an independent disk and a mounted destination with enough space for the copy.",
);
explain(
  ["Consistency", "Scheduled capture mode"],
  "Choose whether the backup needs a stopped VM or guest-agent quiescing, or accepts crash consistency.",
);
explain(
  ["Snapshot name", "Description"],
  "Use a recognizable recovery point name and describe the change you are about to make.",
);
explain(
  [
    "Allow this VM to shut down for full backups",
    "Graceful shutdown timeout in seconds",
  ],
  "A full backup may request graceful shutdown only with this VM’s permission. A timeout leaves the backup unstarted.",
);
explain(
  ["Automatically remove older backups", "Successful backups to keep"],
  "Retention counts successful sets for this VM. Incomplete backups do not replace a good set.",
);
explain(
  ["Managed snapshots to keep"],
  "Pruning follows a successful new snapshot and applies to managed checkpoints for this VM.",
);
explain(
  [
    "Enable this snapshot schedule",
    "Enable this backup schedule",
    "Snapshot time",
    "Backup time",
    "Sunday",
    "Monday",
    "Tuesday",
    "Wednesday",
    "Thursday",
    "Friday",
    "Saturday",
  ],
  "Choose the weekdays and local time in the schedule’s timezone.",
);
explain(
  ["IANA timezone"],
  "Use a timezone name such as Europe/Amsterdam for daylight-saving transitions.",
);
explain(
  ["Manage startup for this VM", "Start this VM when the array starts"],
  "Transfer startup ownership explicitly and turn off native autostart before using dependencies.",
);
explain(
  ["Readiness check", "Guest address", "Readiness timeout in seconds"],
  "Dependent VMs wait for the selected check to pass within the timeout.",
);
explain(
  ["Source VM", "Source backup", "Template", "Import source"],
  "Select the source to copy. Verify its identity and destination during review.",
);
explain(
  ["Destination host"],
  "The destination must be paired and reachable before the offline transfer can be reviewed.",
);
explain(
  ["Template name", "New VM name"],
  "Use a unique name so the new VM or template can be identified separately.",
);
explain(
  ["Virtual CPUs", "Memory (MiB)"],
  "These resources are assigned to the newly imported VM on its first start.",
);
explain(
  ["I prepared the guest image for reuse"],
  "Generalize the source guest before publishing a reusable template.",
);
explain(
  [
    "Add a NoCloud seed for first boot",
    "Guest hostname",
    "Linux user",
    "Ed25519 public SSH key",
  ],
  "Cloud-init reads the seed at first boot. Enter the guest identity and a public key for the new user.",
);
explain(
  ["IPv4 address and prefix (optional)", "IPv4 gateway (static networking)"],
  "For static networking, enter a CIDR address and a gateway on that subnet.",
);

let sequence = 0;
export function fieldGuidance(
  label: HTMLElement,
  control: HTMLElement,
  name: string,
) {
  const message = help.get(name);
  const hint = document.createElement("small");
  hint.className = "avm-field-help";
  hint.id = "avm-help-" + ++sequence;
  control.setAttribute("aria-describedby", hint.id);
  label.append(hint);
  const update = () => {
    const parts = message ? [t(message)] : [];
    if (control instanceof HTMLInputElement) {
      if (control.min && control.max)
        parts.push(t("Range") + " " + control.min + " – " + control.max + ".");
      if (
        control.validity.badInput ||
        (control.value && !control.validity.valid)
      ) {
        parts.push(control.validationMessage);
        control.setAttribute("aria-invalid", "true");
      } else control.removeAttribute("aria-invalid");
    }
    hint.textContent = parts.join(" ");
  };
  control.addEventListener("focus", update);
  control.addEventListener("input", update);
  control.addEventListener("change", update);
  update();
}
