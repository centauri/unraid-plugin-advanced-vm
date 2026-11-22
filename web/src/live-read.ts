// SPDX-License-Identifier: GPL-2.0-only
import { button, el } from "./dom";

type Watch = {node: HTMLElement; read: () => Promise<void>; interval: number; next: number; pending: boolean};
const watches = new Map<HTMLElement, Watch>();
let timer: ReturnType<typeof setTimeout> | undefined;

// Register after building a panel. It is attached by the caller in the same turn.
// Read callbacks update their own output, without rebuilding surrounding forms.
export function readWhileOpen(node: HTMLElement, read: () => Promise<void>, interval = 0) {
  const existing = watches.get(node);
  const watch = existing?.pending ? existing : {node, read, interval, next: 0, pending: false};
  watches.set(node, watch);
  queueMicrotask(tick);
  return () => { if (watches.get(node) === watch) watches.delete(node); };
}
function tick() {
  clearTimeout(timer);
  let earliest = Infinity;
  for (const w of watches.values()) {
    if (!w.node.isConnected) { watches.delete(w.node); continue; }
    if (document.hidden || w.pending) continue;
    if (Date.now() < w.next) { earliest = Math.min(earliest, w.next); continue; }
    w.pending = true;
    void run(w);
  }
  if (Number.isFinite(earliest)) timer = setTimeout(tick, Math.max(0, earliest - Date.now()));
}
async function run(w: Watch) {
  try {
    await w.read();
  } catch (err) {
    if (w.node.isConnected && watches.get(w.node) === w)
      w.node.replaceChildren(el("p", (err as Error).message, "avm-error"),
        button("Retry", () => readWhileOpen(w.node, w.read, w.interval)));
  } finally {
    w.pending = false;
    if (watches.get(w.node) === w) {
      if (!w.interval || !w.node.isConnected) watches.delete(w.node);
      else w.next = Date.now() + w.interval;
    }
    queueMicrotask(tick);
  }
}
document.addEventListener("visibilitychange", tick);
