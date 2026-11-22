// SPDX-License-Identifier: GPL-2.0-only
import { el, input } from "./dom";
import { t } from "./i18n";

type Counters = Record<string, number>;
type Observation = { at: string; data: Record<string, Counters> };
export type Sample = Observation & { prior?: Observation | null; lineBreak?: boolean };
export type TimeAxis = { start: string; end: string };
type Unit = "cpu" | "memory" | "rate";
type Series = { label: string; values: (number | null)[] };
const colors = ["#db702a", "#278bbc", "#53915b", "#ac73c4"];
export function formatMeasurement(v: number, unit: Unit) {
  if (unit === "cpu") return v.toFixed(1) + "%";
  if (unit === "memory") {
    if (v === 0) return "0 MiB";
    if (v < 1024) return v.toLocaleString() + " KiB";
    if (v < 1048576) return (v / 1024).toFixed(1) + " MiB";
    return (v / 1048576).toFixed(1) + " GiB";
  }
  let i = 0;
  while (v >= 1024 && i < 3) {
    v /= 1024;
    i++;
  }
  return (
    v.toLocaleString(undefined, { maximumFractionDigits: 1 }) +
    " " +
    ["B/s", "KiB/s", "MiB/s", "GiB/s"][i]
  );
}
function ioRate(
  a: Counters,
  b: Counters,
  group: string,
  metric: string,
  seconds: number,
) {
  const names = (v: Counters) =>
    Object.keys(v)
      .filter((k) => new RegExp("^" + group + "\\.\\d+\\.identity$").test(k))
      .sort();
  const prior = names(a),
    current = names(b);
  if (!current.length || prior.length !== current.length) return null;
  let sum = 0;
  for (const [i, key] of current.entries()) {
    const counter = key.slice(0, -8) + metric;
    if (
      prior[i] !== key ||
      a[key] !== b[key] ||
      !Number.isFinite(a[counter]) ||
      !Number.isFinite(b[counter]) ||
      b[counter] < a[counter]
    )
      return null;
    sum += b[counter] - a[counter];
  }
  return sum / seconds;
}
function chart(
  title: string,
  unit: Unit,
  times: number[],
  series: Series[],
  gaps: boolean[],
  bounds?: TimeAxis,
) {
  const card = el("section", "", "avm-trend");
  card.append(el("h4", t(title)));
  const legend = el("dl", "", "avm-trend-key");
  const readings = series.map((s, i) => {
    const term = el("dt", t(s.label)),
      value = el("dd");
    term.style.setProperty("--avm-series", colors[i]);
    legend.append(term, value);
    return value;
  });
  card.append(legend);
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", "0 0 560 120");
  svg.setAttribute("preserveAspectRatio", "none");
  svg.setAttribute("role", "img");
  svg.setAttribute("aria-label", t(title));
  let max = 1;
  for (const s of series)
    for (const v of s.values) if (v !== null) max = Math.max(max, v);
  if (unit === "cpu") {
    max = [1, 2, 5, 10, 25, 50, 75, 100].find((bound) => max <= bound) ?? 100;
  }
  const first = bounds ? Date.parse(bounds.start) : times[0],
    end = bounds ? Date.parse(bounds.end) : times[times.length - 1],
    span = Math.max(1, end - first);
  for (const [i, s] of series.entries()) {
    let drawing = false;
    const path = document.createElementNS(svg.namespaceURI, "path");
    const data = s.values
      .map((v, j) => {
        if (v === null) {
          drawing = false;
          return "";
        }
        const cmd = drawing && !gaps[j] ? "L" : "M";
        drawing = true;
        const x = 2 + ((times[j] - first) / span) * 556,
          y = 116 - (v / max) * 112;
        // A short round stroke also makes isolated measurements visible.
        return (
          cmd + x.toFixed(2) + "," + y.toFixed(2) + (cmd === "M" ? "h0.1" : "")
        );
      })
      .join(" ")
      .trim();
    path.setAttribute("d", data);
    path.setAttribute("fill", "none");
    path.setAttribute("stroke", colors[i]);
    path.setAttribute("stroke-width", "2");
    path.setAttribute("vector-effect", "non-scaling-stroke");
    path.setAttribute("stroke-linecap", "round");
    svg.append(path);
  }
  const graph = el("div", "", "avm-trend-plot"),
    scale = el("div", "", "avm-trend-scale");
  scale.append(
    el("span", unit === "cpu" ? max + "%" : formatMeasurement(max, unit)),
    el("span", unit === "cpu" ? "0%" : formatMeasurement(0, unit)),
  );
  graph.append(scale, svg);
  const axis = el("div", "", "avm-trend-time");
  const clock = (value: number) =>
    new Date(value).toLocaleString(undefined, {
      ...(span >= 86400000 ? { month: "short" as const, day: "numeric" as const } : {}),
      hour: "2-digit",
      minute: "2-digit",
    });
  axis.append(
    el("span", clock(first)),
    el("span", clock(end)),
  );
  card.append(graph, axis);
  const cursor = document.createElementNS(svg.namespaceURI, "line");
  cursor.setAttribute("y1", "2");
  cursor.setAttribute("y2", "116");
  cursor.setAttribute("stroke", "currentColor");
  cursor.setAttribute("opacity", ".4");
  cursor.setAttribute("stroke-dasharray", "3 3");
  svg.append(cursor);
  return {
    card,
    inspect(index: number) {
      const x = String(2 + ((times[index] - first) / span) * 556);
      cursor.setAttribute("x1", x);
      cursor.setAttribute("x2", x);
      series.forEach((s, i) => {
        const v = s.values[index];
        readings[i].textContent = v === null ? t("unavailable") : formatMeasurement(v, unit);
      });
    },
  };
}
export function sampleUsage(p: Observation, ref: Observation | null | undefined, id: string, interval: number) {
  const time = Date.parse(p.at);
  const b = p.data[id],
    a = ref?.data[id] || {},
    seconds = ref ? (time - Date.parse(ref.at)) / 1000 : 0;
  const gap =
    !(seconds > 0 && seconds <= 2.5 * (b["sample.interval"] || interval)) ||
    (b["state.state"] !== undefined && b["state.state"] !== 1) ||
    (a["state.state"] !== undefined && a["state.state"] !== 1);
  const key = b["vcpu.time.sum"] === undefined ? "cpu.time" : "vcpu.time.sum";
  const cores = b["vcpu.current"];
  const cpu = (
    !gap &&
      (a["vcpu.time.sum"] === undefined) ===
        (b["vcpu.time.sum"] === undefined) &&
      cores > 0 &&
      a["vcpu.current"] === cores &&
      b[key] >= a[key]
      ? Math.min(100, (100 * (b[key] - a[key])) / 1e9 / seconds / cores)
      : null
  );
  const active =
    b["state.state"] === undefined || [1, 3].includes(b["state.state"]);
  const updated = b["balloon.last-update"] ?? b["balloon.last_update"],
    age = time / 1000 - updated;
  const total = b["balloon.available"],
    usable = b["balloon.usable"];
  const assigned = active ? (b["balloon.current"] ?? null) : null;
  const capacity = assigned ?? (b["balloon.maximum"] ?? 0);
  const guestUsed = (
    active &&
      age >= -2 &&
      age <= Math.max(120, 2 * (b["sample.interval"] || interval)) &&
      total > 0 &&
      usable >= 0 && usable <= total
      ? total - usable
      : null
  );
  const resident = active ? (b["balloon.rss"] ?? null) : null;
  const nativeUsed = resident !== null && resident >= 0 ? (capacity > 0 ? Math.min(resident, capacity) : resident) : null;
  const guestReport = !active ? "inactive" : !(updated > 0) ? "missing" :
    age < -2 || age > Math.max(120, 2 * (b["sample.interval"] || interval)) ? "stale" :
    guestUsed === null ? "incomplete" : "current";
  const rate = (group: string, key: string) => gap ? null : ioRate(a, b, group, key, seconds);
  return { gap, cpu, assigned, guestUsed, guestReport, nativeUsed, resident, rx: rate("net", "rx.bytes"),
    tx: rate("net", "tx.bytes"), read: rate("block", "rd.bytes"), written: rate("block", "wr.bytes") };
}

export function performance(id: string, interval: number) {
  const view = el("div", "", "avm-trends");
  const details = el("p", "", "avm-performance-note");
  const picker = el("label", "", "avm-sample-picker");
  const slider = input("", "range"), output = el("output");
  slider.setAttribute("aria-label", t("Inspect sample"));
  slider.min = "0";
  picker.append(el("span", t("Inspect sample")), slider, output);
  view.append(picker, details);
  let pinnedAt: number | undefined;
  let chartNodes: HTMLElement[] = [];

  function update(points: Sample[], bounds?: TimeAxis) {
    const times = points.map((p) => Date.parse(p.at)),
      gaps: boolean[] = [];
    const guestReports: string[] = [];
    const cpu: Series = { label: "CPU utilization", values: [] };
    const ram: Series[] = [
      "Assigned memory",
      "Guest memory used",
      "Host resident memory",
      "Unraid memory usage",
    ].map((label) => ({ label, values: [] }));
    const io: Series[] = ["Received", "Sent", "Read", "Written"].map((label) => ({
      label,
      values: [],
    }));
    for (const [i, p] of points.entries()) {
      const ref = p.prior === undefined ? points[i - 1] : p.prior;
      const usage = sampleUsage(p, ref, id, interval);
      gaps.push(usage.gap || !!p.lineBreak);
      cpu.values.push(usage.cpu);
      guestReports.push(usage.guestReport);
      ram[0].values.push(usage.assigned);
      ram[1].values.push(usage.guestUsed);
      ram[2].values.push(usage.resident);
      ram[3].values.push(usage.nativeUsed);
      [usage.rx, usage.tx, usage.read, usage.written].forEach((value, j) => io[j].values.push(value));
    }
    const charts = [
      chart("CPU utilization history", "cpu", times, [cpu], gaps, bounds),
      chart("Memory usage", "memory", times, ram, gaps, bounds),
      chart("Network traffic", "rate", times, io.slice(0, 2), gaps, bounds),
      chart("Disk I/O", "rate", times, io.slice(2), gaps, bounds),
    ];
    slider.max = String(times.length - 1);
    slider.disabled = times.length === 1;
    let selected = times.length - 1;
    if (pinnedAt !== undefined) {
      const anchor = pinnedAt;
      selected = times.reduce((nearest, time, i) =>
        Math.abs(time - anchor) < Math.abs(times[nearest] - anchor) ? i : nearest, 0);
    }
    slider.value = String(selected);
    function inspect() {
      const index = slider.valueAsNumber;
      output.textContent = new Date(times[index]).toLocaleString();
      slider.setAttribute("aria-valuetext", output.textContent);
      charts.forEach((c) => c.inspect(index));
      const source =
        points[index].data[id]["vcpu.time.sum"] === undefined
          ? "CPU uses domain time per configured vCPU."
          : "CPU uses the time reported for the individual vCPUs.";
      details.textContent =
        t(source) +
        " " +
        t(
          "Unraid memory usage is QEMU resident memory capped at the assigned memory. Guest memory used requires a recent report from the guest balloon driver.",
        );
      const missing = guestReports[index];
      if (missing !== "current") {
        const reason = missing === "stale" ? "Guest report expired" :
          missing === "incomplete" ? "Guest counters incomplete" :
          missing === "inactive" ? "VM stopped" : "No guest report at this time";
        details.textContent += " " + t(reason) + ".";
      }
    }
    slider.oninput = () => {
      pinnedAt = slider.valueAsNumber === times.length - 1 ? undefined : times[slider.valueAsNumber];
      inspect();
    };
    inspect();
    chartNodes.forEach(node => node.remove());
    chartNodes = charts.map(chart => chart.card);
    details.before(...chartNodes);
  }
  return { view, update };
}
