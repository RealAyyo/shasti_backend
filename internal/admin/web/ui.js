export const $ = (s) => document.querySelector(s);
export const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => "&#" + c.charCodeAt(0) + ";");
export const number = (n) => (n == null ? "—" : Number(n).toLocaleString("ru", { maximumFractionDigits: 1 }));
export const pct = (n, total) => (total ? number((100 * n) / total) + "%" : "—");
export const duration = (s) =>
  s == null
    ? "—"
    : s >= 3600
      ? number(s / 3600) + " ч"
      : Math.floor(s / 60) + " мин " + Math.floor(s % 60) + " с";
const local = (t, options) => new Date(t).toLocaleString("ru", { timeZone: "Europe/Moscow", ...options });
export const date = (t) => (t ? local(t, { day: "2-digit", month: "2-digit", year: "2-digit" }) : "—");
export const time = (t) => local(t, { hour: "2-digit", minute: "2-digit", second: "2-digit" });
export const stamp = (t) => (t ? date(t) + " · " + time(t) : "—");
export function ago(t) {
  if (!t) return "—";
  const seconds = Math.max(0, Math.floor((Date.now() - Date.parse(t)) / 1000));
  const text =
    seconds < 60
      ? seconds + " с назад"
      : seconds < 3600
        ? Math.floor(seconds / 60) + " мин назад"
        : seconds < 86400
          ? Math.floor(seconds / 3600) + " ч назад"
          : stamp(t);
  return `<span title="${stamp(t)}">${text}</span>`;
}
const icons = {
  home: "M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h7v7h-7z",
  growth: "M3 18l7-7 4 4 7-9 M15 6h6v6",
  live: "M2 12h5l3-9 4 18 3-9h5",
  players: "M15 21v-2a6 5 0 0 0-12 0v2 M9 4a3.5 3.5 0 1 0 .1 0 M17 5a3 3 0 0 1 0 6 M18 14q4 1 4 6",
  games: "M3 6q0-3 3-3h12q3 0 3 3v12q0 3-3 3H6q-3 0-3-3z M7 7h.5 M12 12h.5 M17 17h.5",
  retention: "M4 10a8.5 8.5 0 1 1 1 7 M4 4v6h6 M12 8v5l3 2",
  balance: "M4 20V9 M12 20V3 M20 20v-6",
  queue: "M4 7h16l-4-4 M20 17H4l4 4",
  records: "M7 3h10v6a5 5 0 0 1-10 0z M7 5H3q0 7 5 7 M17 5h4q0 7-5 7 M12 14v6 M8 21h8",
  reports: "M5 22V4q4-3 8 0t7 0v10q-4 3-8 0t-7 0",
  settings: "M3 7h5m4 0h9M3 17h10m4 0h4 M8 5h4v4H8z M13 15h4v4h-4z",
  logout: "M10 4H4v16h6 M9 12h12l-4-4 M21 12l-4 4",
  refresh: "M20 10a8 8 0 0 0-15-2 M20 4v6h-6 M4 14a8 8 0 0 0 15 2 M4 20v-6h6",
};
export const icon = (k) =>
  k
    ? `<svg class="ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${icons[k]}"/></svg>`
    : "";
export const card = (title, body) =>
  `<section class="card">${title ? "<h2>" + title + "</h2>" : ""}${body}</section>`;
export const grid = (...items) => `<div class="grid">${items.join("")}</div>`;
export const hint = (text) => `<p class="hint">${text}</p>`;
export const line = (label, value) =>
  `<div class="line"><span>${label}</span><strong>${value}</strong></div>`;
export const stat = (label, value, info = "", symbol = "") =>
  card(
    "",
    `<div class="metric">${icon(symbol)}${label}</div><div class="value">${value ?? "—"}</div>${info ? hint(info) : ""}`,
  );
export const empty = '<div class="empty">Пока нет данных</div>';
export const profile = (id, name) =>
  id ? `<a class="link" href="#player/${id}">${esc(name)}</a>` : esc(name);
export const replay = (id) => `<button class="link" data-game="${id}">Доска ↗</button>`;
export const bar = (label, n, total, detail = pct(n, total)) =>
  `<div class="row spread"><span>${label}</span><strong>${number(n)} · ${detail}</strong></div><div class="bar"><i style="width:${total ? (100 * n) / total : 0}%"></i></div>`;
export function table(head, rows) {
  if (!rows.length) return empty;
  return `<div class="scroll"><table><thead><tr>${head.map((h) => "<th>" + h + "</th>").join("")}</tr></thead><tbody>${rows.map((row) => "<tr>" + row.map((c) => "<td>" + c + "</td>").join("") + "</tr>").join("")}</tbody></table></div>`;
}
export function select(id, options, current) {
  return `<select id="${id}" aria-label="${options[0][1]}">${options.map(([k, label]) => `<option value="${k}" ${String(k) === String(current) ? "selected" : ""}>${label}</option>`).join("")}</select>`;
}

const colors = ["#95edbc", "#9abcfb", "#f7c781"];
export function chart(rows, keys) {
  if (!rows?.length) return empty;
  const width = window.innerWidth < 520 ? 330 : 650,
    height = 190,
    left = 48;
  const max = Math.max(4, ...keys.flatMap(([k]) => rows.map((r) => r[k] ?? 0)));
  const ceil = Math.ceil(max / 4) * 4;
  const x = (i) => left + (width - left - 20) * (rows.length === 1 ? 0.5 : i / (rows.length - 1));
  const y = (v) => height - ((height - 14) * v) / ceil;
  let svg = "";
  for (let i = 0; i < 5; i++) {
    const v = (i * ceil) / 4;
    svg += `<path d="M${left} ${y(v)}H${width - 12}" stroke="#35403c" stroke-dasharray="3 4"/><text x="0" y="${y(v) + 4}">${Intl.NumberFormat("ru", { notation: "compact" }).format(v)}</text>`;
  }
  const step = Math.ceil(rows.length / (width < 500 ? 4 : 7));
  rows.forEach((r, i) => {
    if ((rows.length - 1 - i) % step === 0)
      svg += `<text x="${x(i)}" y="214" text-anchor="middle">${date(r.day).slice(0, 5)}</text>`;
  });
  keys.forEach(([key], j) => {
    const points = rows.map((r, i) => [x(i), y(r[key] || 0)]);
    const path = "M" + points.join(" L");
    if (!j) svg += `<path d="${path} L${x(rows.length - 1)} ${height} H${x(0)}Z" fill="#95edbc0e"/>`;
    svg += `<path d="${path}" fill="none" stroke="${colors[j]}" stroke-width="2.5" stroke-linejoin="round"/>`;
    if (rows.length <= 31)
      svg += points
        .map(([a, b]) => `<circle cx="${a}" cy="${b}" r="3.3" fill="${colors[j]}" stroke="#191f1e"/>`)
        .join("");
  });
  const tips = rows.map((r) =>
    [date(r.day), ...keys.map(([k, name]) => name + " · " + number(r[k]))].join("|"),
  );
  return `<div class="legend">${keys.map(([, label], i) => `<span><i class="dot" style="background:${colors[i]}"></i>${label}</span>`).join("")}</div>
 <div class="graph" data-tips="${esc(JSON.stringify(tips))}"><svg class="chart" viewBox="0 0 ${width} 224" fill="#9eadA6" font-size="11">${svg}</svg><div class="tip" hidden></div></div>`;
}
document.addEventListener("pointermove", (e) => {
  const graph = e.target.closest(".graph");
  document.querySelectorAll(".tip:not([hidden])").forEach((t) => (t.hidden = true));
  if (!graph) return;
  const tips = JSON.parse(graph.dataset.tips);
  const tip = graph.querySelector(".tip"),
    box = graph.getBoundingClientRect();
  const w = graph.querySelector("svg").viewBox.baseVal.width;
  const i = Math.round(((((e.clientX - box.left) * w) / box.width - 48) / (w - 68)) * (tips.length - 1));
  tip.innerHTML = esc(tips[Math.max(0, Math.min(i, tips.length - 1))])
    .split("|")
    .join("<br>");
  tip.hidden = false;
  tip.style.left = Math.max(0, Math.min(box.width - tip.offsetWidth, e.clientX - box.left + 10)) + "px";
});
