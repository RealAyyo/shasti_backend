import { $, esc, card, select, icon, hint, time, stamp, empty } from "./ui.js";
import * as views from "./views.js";

const pages = {
  home: "Обзор",
  growth: "Рост",
  live: "Live",
  players: "Игроки",
  games: "Партии",
  retention: "Удержание",
  balance: "Баланс игры",
  queue: "Подбор и боты",
  records: "Рекорды",
  reports: "Жалобы",
  settings: "Настройки",
};
const filters = {
  players: [
    ["", "Все игроки"],
    ["online", "Онлайн"],
    ["today", "Играли сегодня"],
    ["new", "Новички сегодня"],
    ["guest", "Гости"],
    ["registered", "С почтой"],
    ["one", "Ушли после первой"],
    ["never", "Не играли"],
    ...[7, 14, 30].map((k) => [k, "Нет игр " + k + " дней"]),
  ],
  games: [
    ["", "Все партии"],
    ["active", "Активные"],
    ["bot", "Против бота"],
    ["human", "С людьми"],
    ["room", "Комнаты"],
    ["ordinary", "Обычные"],
    ["rated", "Рейтинговые"],
  ],
  queue: [
    ["", "Все поиски"],
    ["ordinary", "Обычные"],
    ["rated", "Рейтинговые"],
  ],
  reports: [
    ["", "Все жалобы"],
    ["open", "Открытые"],
    ["resolved", "Решённые"],
    ["dismissed", "Отклонённые"],
  ],
};
const periods = [
  [1, "Сегодня"],
  [7, "7 дней"],
  [30, "30 дней"],
  [90, "90 дней"],
  [0, "Всё время"],
];
const sorts = [
  ["", "Последняя игра"],
  ["games", "Больше всего партий"],
  ["today", "Больше игр сегодня"],
  ["rating", "По рейтингу"],
  ["created", "Недавно созданы"],
];
const intervals = [
  [0, "Вручную"],
  [10, "10 секунд"],
  [30, "30 секунд"],
  [60, "1 минута"],
];
const modal = $("dialog");
let key = "",
  page,
  id,
  params,
  controller,
  timeout,
  delay = 10,
  boardTimer,
  boardRequest;
$("nav").innerHTML = Object.entries(pages)
  .map(
    ([k, name]) =>
      (k === "retention" ? "<small>АНАЛИТИКА</small>" : k === "reports" ? "<small>СЕРВИС</small>" : "") +
      `<a href="#${k}">${icon(k)}${name}</a>`,
  )
  .join("");
$("#refresh").innerHTML = icon("refresh");
$("#logout").insertAdjacentHTML("afterbegin", icon("logout"));

function logout() {
  clearTimeout(debounce);
  key = "";
  controller?.abort();
  clearTimeout(timeout);
  modal.close();
  $("#body").replaceChildren();
  $("#app").hidden = true;
  $("#gate").hidden = false;
  $("#content").replaceChildren();
  $("#toolbar").replaceChildren();
  $("#title").textContent = "";
  $("#key").focus();
}
async function api(view, args = {}, signal = controller.signal) {
  const r = await fetch("api/" + view + "?" + new URLSearchParams(args), {
    headers: { Authorization: "Bearer " + key },
    signal,
    redirect: "error",
  });
  if (r.status === 401) {
    logout();
    throw Error("Неверный ключ администратора.");
  }
  if (r.status === 429) throw Error("Много попыток входа. Повторите через минуту.");
  if (r.status === 404) throw Error("Данные недоступны или просмотр закрыт.");
  if (!r.ok) throw Error("Не удалось получить данные. Обновите страницу позже.");
  return r.json();
}
$("#login").onsubmit = async (e) => {
  e.preventDefault();
  $("#error").textContent = "";
  key = $("#key").value.trim();
  $("#key").value = "";
  controller = new AbortController();
  $("#login button").disabled = true;
  try {
    await api("live");
    $("#gate").hidden = true;
    $("#app").hidden = false;
    route();
  } catch (err) {
    key = "";
    $("#error").textContent = err.message;
  } finally {
    $("#login button").disabled = false;
  }
};
function route() {
  clearTimeout(debounce);
  if (!key || $("#app").hidden) return;
  modal.close();
  const [name, arg = ""] = location.hash.slice(1).split("/");
  page = Object.hasOwn(pages, name) || name === "player" ? name : "home";
  id = /^[a-f0-9-]{36}$/.test(arg) ? arg : "";
  params = { days: 7, filter: arg === "online" ? "online" : "", sort: "", q: "", page: 0 };
  $("#title").textContent = pages[page] || "Игрок";
  const active = page === "player" ? "players" : page;
  document.querySelectorAll("nav a").forEach((a) => a.classList.toggle("active", a.hash === "#" + active));
  const nav = $("nav"),
    current = $("nav a.active");
  nav.scrollLeft = current.offsetLeft - nav.clientWidth / 2 + current.clientWidth / 2;
  let controls = "";
  if (["growth", "queue", "balance"].includes(page)) controls += select("days", periods, params.days);
  if (["players", "games"].includes(page))
    controls +=
      '<input type="search" id="q" placeholder="Поиск по нику или ID" aria-label="Поиск по нику или ID" maxlength="64">';
  if (filters[page]) controls += select("filter", filters[page], params.filter);
  if (page === "players") controls += select("sort", sorts, "");
  if (page === "player") controls = '<a href="#players" class="link">← Все игроки</a>';
  if (page === "reports" && id) controls += '<a href="#reports" class="link">Все игроки</a>';
  $("#toolbar").innerHTML = controls;
  window.scrollTo(0, 0);
  load(true);
}
let debounce;
$("#toolbar").oninput = (e) => {
  const input = e.target;
  params[input.id] = input.value;
  params.page = 0;
  clearTimeout(debounce);
  debounce = setTimeout(() => load(), input.id === "q" ? 280 : 0);
};
function paged(title, rows, render) {
  const total = rows[0]?.total || 0;
  const offset = params.page * 25;
  return card(
    title + (total ? " · " + total : ""),
    render(rows) +
      (params.page || total > 25
        ? `<div class="pager row spread">
 <button data-page="-1" ${params.page ? "" : "disabled"}>← Назад</button>
 <span>Страница ${params.page + 1}</span><button data-page="1" ${offset + 25 >= total ? "disabled" : ""}>Далее →</button></div>`
        : ""),
  );
}
async function render() {
  switch (page) {
    case "home":
      return views.overview(...(await api("overview")));
    case "growth":
      return views.growth(await api("summary", params), Number(params.days));
    case "player": {
      const [p, details, rows] = await Promise.all([
        api("player", { id }),
        api("balance", { id }),
        api("games", { ...params, id }),
      ]);
      if (page === "player" && id === p.id) $("#title").textContent = p.name;
      return views.player(p, details) + paged("Партии", rows, views.games);
    }
    case "reports":
    case "players":
    case "games":
      return paged(pages[page], await api(page, { ...params, id }), views[page]);
    case "settings":
      return (
        card("Автообновление обзора и Live", select("interval", intervals, delay)) +
        card(
          "Об аналитике",
          hint(
            "Часовой пояс — Москва. Партия относится ко дню старта. Боты исключены из аудитории. Удалённые аккаунты не участвуют в подсчёте уникальных игроков. Гостей в меню сервер не видит. Пиковый онлайн измеряется раз в минуту.",
          ),
        ) +
        card(
          "Доступ",
          hint(
            "Панель работает только для чтения. Ключ хранится в памяти вкладки до выхода или перезагрузки. Доска доступна, когда все игроки разрешили публичный просмотр.",
          ),
        )
      );
    default:
      return views[page](await api(page, params));
  }
}
async function load(reset = false) {
  clearTimeout(timeout);
  controller?.abort();
  controller = new AbortController();
  const current = controller;
  $("#notice").textContent = "";
  if (reset) $("#content").innerHTML = hint("Загрузка…");
  try {
    const html = await render();
    if (current !== controller || !key) return;
    $("#content").innerHTML = html;
    $("#updated").textContent = "МСК · " + time(Date.now());
  } catch (e) {
    if (e.name !== "AbortError" && key && current === controller) {
      $("#notice").textContent = e.message;
      $("#content").replaceChildren();
    }
  } finally {
    if (key && delay && current === controller && ["home", "live"].includes(page))
      timeout = setTimeout(() => load(), delay * 1000);
  }
}
function draw(frames, index) {
  const f = frames[index];
  const cells = Array.from({ length: 64 }, (_, i) => {
    const row = 7 - Math.floor(i / 8),
      col = i % 8,
      piece = f.board[row * 8 + col];
    const [color, kind] = (piece || "").split("_");
    const label = String.fromCharCode(65 + col) + (row + 1);
    return `<div class="${(row + col) % 2 ? "light" : ""}" title="${label}">${piece ? `<b class="${color === "white" ? "white" : ""}">${kind === "king" ? "К" : kind === "striker" ? "С" : ""}</b>` : ""}</div>`;
  });
  $(".board").innerHTML = cells.join("");
  $("#caption").textContent =
    `${stamp(f.at)} · Ход ${f.move} · ${f.turn === "white" ? "Белые" : "Чёрные"} · Кубики ${f.dice.join(" / ")}`;
}
async function board(game) {
  clearTimeout(boardTimer);
  boardRequest?.abort();
  boardRequest = new AbortController();
  $("#modalTitle").textContent = "Доска";
  $("#body").innerHTML = hint("Загрузка…");
  modal.showModal();
  async function update() {
    try {
      const { game: g, frames } = await api("steps", { id: game }, boardRequest.signal);
      $("#modalTitle").textContent = g.white + " · " + g.black;
      if (frames?.length) {
        const end = frames.length - 1;
        $("#body").innerHTML =
          '<div class="board"></div><p id="caption" class="hint"></p>' +
          (g.finished_at
            ? `<input aria-label="Кадр повтора" id="frame" type="range" min="0" max="${end}" value="0">`
            : hint("Партия идёт · обновление каждые 5 секунд"));
        draw(frames, g.finished_at ? 0 : end);
        if (g.finished_at) $("#frame").oninput = (e) => draw(frames, Number(e.target.value));
      } else $("#body").innerHTML = g.finished_at ? empty : hint("Выбор расстановок…");
      if (!g.finished_at && modal.open) boardTimer = setTimeout(update, 5000);
    } catch (e) {
      if (e.name !== "AbortError") $("#body").textContent = e.message;
    }
  }
  await update();
}
modal.onclose = () => {
  clearTimeout(boardTimer);
  boardRequest?.abort();
  $("#body").replaceChildren();
};
$("#close").onclick = () => modal.close();
$("#content").onclick = (e) => {
  const b = e.target.closest("button");
  if (b?.dataset.game) board(b.dataset.game);
  if (b?.dataset.page) {
    params.page += Number(b.dataset.page);
    load();
    if (page !== "player") window.scrollTo(0, 0);
  }
};
$("#content").onchange = (e) => {
  if (e.target.id === "interval") delay = Number(e.target.value);
};
$("#refresh").onclick = () => load();
$("#logout").onclick = logout;
window.addEventListener("hashchange", route);
