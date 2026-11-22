# Advanced VM interface design and delivery plan

21 November 2026 · Product scope for Unraid 7.x · English source and native translations

## Decision

Keep one horizontal **plugin navigation bar** for destinations that cover the host. Opening a VM keeps that bar visible and gives the VM a named workspace. Show the VM sections in a compact left column. On a narrow pane, use a labelled section selector above the content. Keep Unraid’s own header and its VMs and Settings entry points.

The two current orange-underlined bars both contain Overview and Backups. They make an operator check the surrounding page to tell which machines an action affects. A single flat toolbar containing all host and guest commands would make Network and Backups depend on a selection that could be off-screen. Keep scope visible through the VM name, breadcrumb and distinct destination labels. An explicit **Open task** link lets operators choose when to leave their work.

## Findings in the current interface

| Observation | User-visible effect | Change |
|---|---|---|
| The application render function replaces the navigation and main content. Several save handlers invoke it. The generic job callback switches to Tasks. | Confirming a change may remove the focused element, close a form or move the operator to a different workspace. | Keep a persistent shell, give each view a stable identity, and handle save, job and navigation events separately. |
| The central inventory previously displayed VM counts, vCPU counts and assigned memory. The VM detail page already had timed chart reads. | A change in guest load was invisible on the landing page. | Put measured CPU, memory and network rates above the list. Keep allocated resources explicitly labelled. The first local implementation is in 2026.11.21d. |
| Some visible panels already poll. Others capture values on opening. The history chart defers redraw while a control has focus. | New information arrives at different times, and a focused control can indefinitely postpone a visible update. | Update values and chart paths in place. Preserve the selected sample, range and control while updating the latest data. |
| Existing grids, cards and nested editors use different spacing rules. | Short cards leave empty columns beside tall editors. Late results can move the controls below them. | Separate compact readings, inventory facts and expandable forms. Align cards serving the same purpose. |

Implementation starts in `web/src/app.ts`, `live-read.ts`, `sections.ts`, `settings.ts`, `vm-summary.ts`, `performance.ts` and `web/assets/app.css`. Use the existing authenticated PHP gateway and Go task service. The Unraid Settings shortcut must still open plugin settings directly.

## Navigation and screen structure

| Host bar | Selected VM workspace |
|---|---|
| Virtual machines, Resources, Templates, Import / Export, Backup center, Tasks, Hosts, Settings | Summary, Hardware, Disks, Network, Snapshots, VM backups, Automation, Activity |
| Backup center contains the shared scheduler, all backup sets and destination evidence. | VM backups opens the same set or policy with the VM filter applied. |
| Resources opens pools, bridges, bonds or VLANs. | Network selects the actual adapter by MAC. Disks selects its target and controller. |
| Tasks lists jobs across the host. | Activity lists jobs for the VM UUID. Console and Power stay in their action menus next to the VM name. |

Use the available container width. On a wide pane the VM context column has space for a short nested list of adapters or disks. For long lists, use a searchable device selector at the top of the detail pane. Avoid three permanent navigation columns. On a phone or a narrow split pane, use the section selector followed by a labelled device selector. Preserve the same routes at every width. Use the whole viewport width available inside the native page.

The host landing page starts with compact VM counts and three aligned workload readings with the sample time and reporting coverage. Search and filters sit directly above the VM list. A VM summary puts its name, power state and console action first, followed by CPU, memory and network readings for that VM. Put detailed facts and the 1h/24h/7d charts below. Keep notes, UUID, firmware and advanced metadata available without making operators scroll past open editors.

Use route keys independent of displayed names, for example a VM UUID plus a section key and selected device. Store only non-sensitive navigation state in browser history. Keep return context for cross-links so **Back** from a VM adapter reopens its originating bridge or VLAN, with filters, selection and focus restored. Support native Back/Forward, reload, shared schedules, disappearing objects, VM renames and both plugin entry points. A missing object opens its parent list with an explanation. Display names can change and need not be unique.

## Interaction and live data

| Situation | Expected behaviour |
|---|---|
| Apply, OK or a harmless edit | Leave the operator on the current field, object and section. Update the saved value and nearby status after the server confirms success. Keep focus on a meaningful control when Apply becomes disabled. |
| An asynchronous VM operation | Acknowledge submission beside the control. Show current stage, outcome and **Open task**. Keep review and confirmation for risky operations. An accepted job ID is only evidence of submission. |
| Another tab or the native VM Manager changes the object | Patch read-only data immediately. Preserve dirty fields and disclose the conflicting saved revision. Before saving, offer a review of current and draft values. |
| The connection drops or a request returns late | Keep last-known data with time and connection state. Discard responses for a previous route, selection or revision. Resume with bounded backoff. A reconnect must never submit a command again. |
| The current VM, device or task disappears | Freeze actions for its old identity. Show why the selection is unavailable and provide a route to its parent. |
| A form, chart slider, dropdown or inline console is active | Keep that DOM node mounted. Update nearby values, graph paths and badges independently. Keep log/task lists anchored unless the operator chose to follow new entries. |

Use visibility-aware, asynchronous GETs on the existing PHP/Unix-socket API. One in-flight request per visible resource and scope. Coalesce subscribers, cancel or ignore stale requests on navigation and pause background page polling. On return to a tab, fetch once when due. First load, active transfer progress, idle inventory and sample history have different intervals.

| Resource | Cadence and budget |
|---|---|
| VM workload | Read the latest two cached daemon samples in one request across VMs. Use the configured sample interval, initially 60 seconds. Opening tabs adds zero libvirt collections. Persistent history has its own existing write policy. |
| VM power and inventory | Refresh the affected UUID after a job completes. For changes originating elsewhere, implement a lightweight shared state summary with a proposed 5–10 second visible interval. Fetch full definitions only for changed or explicitly opened VMs. |
| Jobs and transfers | Refresh visible active jobs at approximately 2–3 seconds and slow down when idle. Share progress between inline feedback, central Tasks and VM Activity. Keep heartbeats in RAM. |
| Settings, schedules, backup metadata | Read on entry and invalidate after a confirmed change. Check revisions on re-entry and while an affected job is active. Cache expensive provider results and show their observation time. |
| Charts and failure handling | Keep historical reads scoped to the opened VM and period. Exponentially back off repeated failures, capped at 60 seconds. Renew authentication through the native session if it expires. |

CPU is a vCPU-weighted percentage of reporting guests' provisioned virtual CPU capacity. Guest-used memory needs a recent balloon report. Host-resident QEMU memory and assigned memory have distinct labels. RX/TX are byte rates computed from compatible consecutive samples with the same adapter identities. Show reporting counts for partial data. Missing counters, resets, first samples, stopped guests and stale timestamps require distinct handling from a measured zero. The central summary covers the host's VM workload even when the list is filtered.

The 21d central workload pilot reuses the chart calculations and the bounded RAM buffer. It has connected, empty, disabled, stale and interrupted states. The lightweight inventory feed, cross-view invalidation, generalized backoff and stable edit shell are later increments. A browser reading cached samples never enables monitoring, writes history or changes the USB policy.

The 22a inventory uses the same two RAM samples for the host summary and each visible VM row. Filtering applies only to the list. Rows show CPU and guest memory use alongside vCPU count and assigned memory, with received and sent network rates in their own column. A missing reading displays a dash. Turning monitoring off leaves the assigned resources visible. A new sample updates the readings in place. On narrow panes the host bar scrolls horizontally and each VM's metrics sit below its name.

## Layout and accessibility

- Use the native theme and type scale. Give related readings the same header baseline, numeric style, inset, gap and chart height. Start with 8–12 px gaps, 12–16 px card insets and tabular numerals. Let paragraphs and long translated labels wrap.
- Reserve the measurement and feedback area before data arrives. Long help text, validation details and editors expand locally. Keep fixed heights for plots only. Avoid forcing every card on the page to match the tallest editor.
- Show measurement units, sample time, CPU scope and network directions in text. Keep adjacent headings, controls and keyboard focus visible in both native themes. Respect reduced motion.
- Announce submission, completion, failure and restored connectivity through a polite status region. High-frequency numeric readings remain available to assistive technology without repeated announcements. Give breadcrumbs a named navigation landmark and identify the current location. [W3C status messages](https://www.w3.org/WAI/WCAG22/Understanding/status-messages.html) · [W3C breadcrumb pattern](https://www.w3.org/WAI/ARIA/apg/patterns/breadcrumb/)
- Test 320 CSS px, a 768 px split pane and 1440 px desktop, plus 200% and 400% zoom. At narrow sizes stack actions or collapse navigation with accessible labels. Constrain unavoidable horizontal scrolling to the relevant data table. [W3C reflow guidance](https://www.w3.org/WAI/WCAG22/Understanding/reflow.html)

## Delivery and acceptance

| Order | Deliverable | Pass criteria |
|---|---|---|
| 1. Establish the baseline and prototype | Trace the fleet → VM → adapter → edit → task → return flow. Exercise the standalone interaction model with representative operators. Ship the cached central readings as a small local candidate. | Identify host versus VM scope without opening a menu. Observe a real update, a missing reporter and a reconnect. A filtered search retains its text and focus during updates. Cross-check values with a known workload on the simulator before release. |
| 2. Build the navigation shell | Introduce stable routes, one host bar, VM workspace navigation and reversible deep links. Port inventory, VM Summary and Network as the first vertical path. | Open the correct adapter from a VLAN, act on it, then use Back twice and Forward. Identity, breadcrumb, selected object and original filtered row agree; an inline console session survives background updates. |
| 3. Stabilize edits and confirmations | Adopt in-place save and task feedback for Settings and hardware/network edits, then storage, snapshots, schedules and backup destinations. | Successful, unchanged, rejected, partially applied and timed-out requests retain context. While typing or reviewing an operation, ten updates preserve draft, caret, focus, expanded panels and the viewport anchor within 2 CSS px where content above is unchanged. Duplicate clicks produce at most one job. |
| 4. Extend live state | Add cheap inventory revisions and active job subscriptions. Migrate visible scopes and detailed charts. | A second session's VM state change appears within one visible poll interval plus request time. Disabled monitoring stops collection; job state continues. Hidden tabs stop polling. Delayed, disconnected, reauthenticated and out-of-order replies do not overwrite current edits or restart work. |
| 5. Unify sizing and qualify the packaged UI | Apply shared layout rules to the remaining screens. Run native English/Dutch, light/dark, keyboard and mobile workflows on the disposable simulator. | No clipped controls or page-wide horizontal scrolling at target widths. New readings do not push the active form. Test 100 VMs and several tabs, count libvirt commands, verify RAM limits and zero periodic boot-device writes attributable to the UI. |

Use existing browser fixtures for deterministic data and failure cases. Repeat the navigation and task path against the packaged UI and a disposable guest. Keep measured results separate from design targets. Prioritize the stable shell before building the central maintenance workflow so bulk operations inherit the same confirmation and return behaviour.

The 21d simulator run exercised a busy Linux vCPU, balloon memory reporting and traffic in both directions on an isolated bridge. The first run exposed a dropped balloon timestamp and the corrected package returned fresh CPU, memory and network measurements. [Workload test record](../tests/evidence/workload-overview-2026-11-21d.json)

## Navigation qualification

The 21e local beta implements the host bar, VM section rail, narrow-pane selectors and browser history for the inventory, resource and adapter workflow. A network connection edit stays at the selected MAC and links to its VM task. The interface rereads the task outcome and inventory before displaying the updated connection. Direct links to a missing adapter show an unavailable message and require the operator to select another device.

The packaged UI was exercised with two VirtIO adapters in a stopped disposable VM. Saving the second adapter, opening the task and using Back restored the same MAC and the newly saved bridge. Forward, reload, the resource cross-link and a 360 px pane were also checked. Other hardware and storage operations still use their respective existing confirmation flows. [Simulator test record](../tests/evidence/navigation-2026-11-21e.json)

The 21f beta keeps disk edits in the selected device panel. Pool links include the owning VM and disk target. Browser history also remembers the image paths, so a different image subsequently attached at the same target cannot inherit the old editor. A pool reference with different active and saved paths opens their comparison. The simulator exercised a real disk resize, a saved serial, task navigation, browser history and reuse of a disk target. [Disk navigation test record](../tests/evidence/navigation-2026-11-21f.json)

The 21g beta records the full backup set ID in central and per-VM routes. The VM route also includes the source UUID. Browser history restores the central filters, the selected set and the cross-link focus. A missing set displays an unavailable panel and requires a new selection. [Backup navigation test record](../tests/evidence/navigation-2026-11-21g.json)

The 21h beta identifies a shared backup schedule independently of its current name. Central and member VM routes keep the same selection after saving, browser history traversal and reload. Returning to a schedule rechecks settings. [Schedule navigation test record](../tests/evidence/navigation-2026-11-21h.json)

The 21i beta includes the VM UUID in central external copy and S3 restore test schedule links. VM Automation uses the same UUID and distinguishes the two schedule types. Browser history restores the picker, editor and cross-link focus. [External schedule navigation test record](../tests/evidence/navigation-2026-11-21i.json)

Tasks and VM Activity use the journal task ID in their links. For example, selecting a backup in Tasks and opening it in VM Activity keeps the same backup task selected through browser Back, Forward and reload. Older tasks are looked up by ID, and a VM-specific link checks journal membership before showing task details. [Task navigation test record](../tests/evidence/navigation-2026-11-21l.json)

Tasks and VM Activity can also open the disk or network adapter named in a journal entry. For example, a task that changed an adapter's MAC opens its new MAC after success. Back returns to the original task in the view where it was opened. Forward and reload recheck the device against the recorded disk path or MAC and, when recorded, the PCI address. If the device has disappeared or the journal cannot distinguish it from a replacement, the interface explains why the link is unavailable. [Task and device navigation test record](../tests/evidence/navigation-2026-11-21m.json)

Tasks and VM Activity open a backup using its full set ID and source VM UUID. A snapshot task uses the managed checkpoint ID after checking its catalogue entry and disk overlays. A rollback links to the selected checkpoint. Browser Back restores the originating task, while Forward and reload reopen the same recovery point. If a set moves out of local retention, an external copy task can still open its recorded copy by destination, format, VM UUID and set ID. The destination reads just the selected metadata. [Recovery point navigation test record](../tests/evidence/navigation-2026-11-21n.json)

## VM summary and editor navigation

The VM Summary displays the selected UUID's CPU, memory and network traffic from the same cached feed as the inventory. It shows when the last sample was taken. The memory disclosure distinguishes host and guest usage. The history inspector keeps its keyboard control and anchors a selected sample by time. If a sample leaves the requested window, the inspector shows the closest retained sample.

Hardware and Settings links use stable English section identifiers in every locale. Section pickers replace the wider menus in a narrow workspace. Settings drafts survive browser history traversal between categories in the same open form. Reload reads the saved configuration. Assigned processor and memory edits wait for the returned task ID and reread the VM after completion. Other editors on the same page retain their drafts.

The simulator verified changes to two saved vCPUs and 512 MiB while the guest kept running with one vCPU and 384 MiB. The WebGUI kept both editors open through completion. [Simulator test record](../tests/evidence/vm-workspace-2026-11-22c.json)

### VM Summary in 2026.11.22d

The summary gives the cached live readings the first row. Guest identity and configuration share one column and attached devices use the second. A narrow workspace stacks the two sections. The first guest address includes the interface name. The address shown in the summary favors non-link-local addresses and common guest adapters over recognizable container interfaces. It does not infer a default route. The disclosure retains every address returned by the guest agent, including IPv6 prefix lengths, and stays open across refreshes.

The device rows use the same disk and adapter selection keys as the hardware workspace. Returning from a device listed under **More devices** reopens the list and restores focus. The platform disclosure holds the full VM identity, machine type, TPM presence and kernel version. Power, console and native tools remain in the VM header.
