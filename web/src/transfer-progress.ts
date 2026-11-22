// SPDX-License-Identifier: GPL-2.0-only
import { api } from "./api";
import { el } from "./dom";
import { t } from "./i18n";
import { formatBytes } from "./library";
import { readWhileOpen } from "./live-read";
import type { Transfer } from "./types";

const phases:Record<string,string> = {preparing:"Preparing transfer", copy:"Copying backup parts",
  download:"Retrieving backup parts", "verify-remote":"Verifying the remote copy",
  "verify-local":"Verifying the local copy", "guest-check":"Checking the restored guest"};
function duration(seconds:number) {
  const h=Math.floor(seconds/3600), m=Math.floor(seconds%3600/60), s=seconds%60;
  return [h ? h+" h" : "", m ? m+" min" : "", !h ? s+" s" : ""].filter(Boolean).join(" ");
}
export function drawTransfer(node:HTMLElement, data:Transfer) {
  node.classList.add("avm-transfer");
  const phase=t(phases[data.phase] ?? "Cloud transfer"), bar=el("progress");
  bar.setAttribute("aria-label",phase);
  if (data.totalBytes>0 && data.phase!=="guest-check") {
    bar.max=data.totalBytes; bar.value=data.phaseBytes;
  }
  const rows = el("dl", "", "avm-facts");
  const row = (label:string,value:string) => rows.append(el("dt",t(label)),el("dd",value));
  if (bar.hasAttribute("value"))
    row("Phase progress",formatBytes(data.phaseBytes)+" / "+formatBytes(data.totalBytes)+" ("+Math.floor(bar.position*100)+"%)");
  row("Transfer speed", data.bytesPerSecond === undefined ? "—" : formatBytes(data.bytesPerSecond)+"/s");
  row("Time left in this phase", data.remainingSeconds === undefined ? "—" : duration(data.remainingSeconds));
  row("Elapsed time", duration(data.elapsedSeconds));
  row("Uploaded", formatBytes(data.sentBytes)!);
  row("Downloaded", formatBytes(data.receivedBytes)!);
  row("Checksum verified", formatBytes(data.verifiedBytes)!);
  node.replaceChildren(el("h4",phase), ...(bar.hasAttribute("value") ? [bar] : []), rows);
}
export function watchTransfers(vmId:string, setId:string, destinationId?:string) {
  const node=el("div");
  readWhileOpen(node, async () => {
    const active: {setId:string; destinationId:string; transfer:Transfer}[] = await api("cloud-progress",undefined,{vmId});
    if (!node.isConnected) return;
    const items = Array.isArray(active) ? active.filter(j=>j.setId===setId && (!destinationId || destinationId===j.destinationId)) : [];
    node.replaceChildren(...items.map(j=>{const section=el("section"); drawTransfer(section,j.transfer); return section;}));
  },3000);
  return node;
}
