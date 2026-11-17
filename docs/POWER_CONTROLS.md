# Direct VM power controls

The VM header contains one **Power** menu. Available actions follow the observed VM state:

| VM state | Action | Confirmation |
| --- | --- | --- |
| Stopped | Start VM | None, unless startup dependencies are configured |
| Running | Shut down | None; graceful guest shutdown only |
| Running | Restart VM | Compact inline confirmation; full stop/start loads saved hardware changes |
| Running | Pause | Compact inline confirmation; guest services stop and RAM remains allocated |
| Paused | Resume | None |

Dependency startup shows the affected VMs in execution order. Cancel and Escape submit nothing. There is no separate review page and successful power actions do not navigate to Activity. State, progress and an optional **Open task** link stay beside the Power menu. VM information, hardware and other reviewed operations retain their existing workflows.

## Execution and failure handling

A direct click still requests an authenticated, CSRF-protected server plan and submits its immutable ID as the idempotency key. Before submission the browser checks the operation, expiry, displayed power state or dependency order. The service independently checks instance identity, host boot ID, saved configuration revision and conflicting operations. Navigating away before planning finishes cancels submission. Once submitted, the durable daemon job continues independently of the browser.

The browser reads the exact VM/task pair once per second for up to five minutes. Submitted progress survives tab changes in RAM, and opening a VM after page reload can attach to an already running task from the task inventory. A successful task refreshes inventory while retaining the selected VM tab. Controls remain disabled until that refresh completes. Unknown outcomes and lost submit responses are never automatically replayed; inspect Activity before retrying. Unsubmitted validation errors can be cleared with a successful inventory refresh.

Shutdown and restart allow up to 120 seconds for graceful guest shutdown. Restart only starts a new instance after independently observing shutdown and rechecking the saved definition. Timeout does not issue destroy, reset or force-off. Host power state is never part of this workflow. Startup dependency readiness can outlast the browser's five-minute observation window; the daemon continues and Activity remains available.

No settings or flash writes are introduced by displaying power status. Only meaningful operation transitions use the existing pool journal. English and Dutch UI messages share native Unraid localization.

## Validation

`tests/integration/vm-controls-scenario` runs only inside the isolated Unraid test kernel, with its own libvirt registry, Btrfs pool and no external network. Build `tests/integration/power-guest-init.go` explicitly with `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o power-init tests/integration/power-guest-init.go` and include it as `/lab/power-init`. The helper is disposable guest PID 1, not a host daemon. The guest kernel and its ACPI button/input modules must match; the lab uses a publisher-checksum-verified Debian kernel archive.

The scenario exercises start, pause/resume, ACPI shutdown and graceful restart without a guest agent, duplicate submission, stale-plan rejection and preservation of unrelated XML. Its final guest deliberately ignores ACPI requests: the restart must end needing attention while the same instance remains running. The outer isolated test kernel is powered down afterward; the physical server is never restarted.

Browser contract tests cover direct actions, compact confirmations and cancellation, ordered dependencies, tab retention, pending-task reattachment, stale VM state and explicit refresh, duplicate-click suppression, lost responses, timeout messages and leaving before submission. Production WebGUI checks are read-only; PLSNL 01 MPOS and its snapshot are protected by before/after captures.
