# Optical media and graphical consoles

In **VM → Storage**, select the CD-ROM drive. Its **CD-ROM media** card shows
what is inserted. Click the ISO field to use Unraid's native file picker (or
enter a path), then **Load ISO**. The eject icon removes the medium with one
click. There is no separate review/confirmation screen and completion stays on
Storage. **Drive settings** contains the less common drive removal action.

The application selector explains the effect before clicking: live for this
session, live and saved for the next start, or saved for the next full start.
The default is live-and-saved when both supported drives have matching media;
when active and saved media differ, it defaults to live-only and displays both
values. Saved-only drives and stopped VMs offer next-start changes. Only modes
supported by the selected drive are offered. Ejecting retains the ISO file.

Behind the one-click action, the service still validates an immutable plan and
submits a durable job with that plan's idempotency key. Before submission the UI
compares the current media with the values shown when the user clicked. Drift
requires a refresh, double clicks are suppressed and leaving the view during
validation prevents submission. Once submitted, the job continues independently
of the page. The card reads only that job, every second for up to 60 seconds,
and refreshes inventory after verified completion. Failure, partial application,
a lost response or a timeout links to Activity and never automatically repeats
the mutation. This adds no recurring flash writes.

This release supports an existing read-only, file-backed SATA, SCSI or IDE CD-ROM and an ISO 9660 image on a direct local pool path or its genuine ZFS child dataset. See [ISO path validation](ISO_MEDIA.md). A bootable hybrid ISO with an ISO 9660 primary descriptor is supported. UDF-only images, writable drives, network media, aliases, symlinks and block-device sources are outside the supported path. Add missing optical hardware using **Add CD-ROM drive** on a supported controller, or use the native VM Manager. Unmount a disc in the guest before ejecting it. Libvirt can refuse a tray operation.

A review pins the drive identity and, for insertion, the file identity, mount, size, modification time and primary volume descriptor. Before the first apply, the service also checks the file change timestamp. Read-only media may be relabeled by libvirt during insertion. The postcondition requires matching image identity and contents of the volume descriptor, plus the actual source in the selected live or saved domain XML. This check establishes the hypervisor attachment. It does not read every sector or test an installer inside the guest. Rejection, timeout or an unverified result follows the task engine's existing inspection workflow. The service sends an explicit scope to libvirt and never forces a guest eject. [libvirt change-media implementation](https://github.com/libvirt/libvirt/blob/v11.7.0/tools/virsh-domain.c#L12354)

Open **Console ▾** in the VM header. For a running VM, the menu follows **Settings → VM Manager → Console Options** and the host RDP preference. The browser entries offer the configured VNC or SPICE viewer inline below the VM tabs or in a new window. Changing VM tabs or closing the inline viewer disconnects that viewer. Both placements use Unraid’s authenticated WebGUI proxy.

**Remote Viewer** downloads a connection file for a desktop VNC/SPICE viewer. **Remote Desktop (RDP)** uses an address reported by the guest agent. The guest must run an RDP service and be reachable from the client. The plugin streams connection files to the browser. A configured guest **WebUI** opens an HTTP or HTTPS address in a new tab. A VM with GPU passthrough may still offer RDP or a guest WebUI. These two options are independent of the graphical device.
