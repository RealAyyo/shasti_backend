import {
  esc,
  number as n,
  pct,
  duration,
  date,
  time,
  stamp,
  ago,
  card,
  grid,
  hint,
  line,
  stat,
  empty,
  profile,
  replay,
  bar,
  table,
  chart,
} from "./ui.js";

const reasons = {
  timeout: "Тайм-аут",
  resign: "Сдача",
  disconnect: "Отключение",
  move_limit: "Лимит ходов",
  elimination: "Все фигуры взяты",
  blocked: "Нет ходов",
};
const forms = { attack: "Атака", fortress: "Крепость", classic: "Классика" };
const vs = (g, side) =>
  g[side === "white" ? "wb" : "bb"] ? esc(g[side]) + " · бот" : profile(g[side + "_id"], g[side]);
export function games(rows) {
  return table(
    ["Начало · МСК", "Белые", "Чёрные", "Режим", "Длительность", "Результат", ""],
    rows.map((g) => [
      stamp(g.started_at),
      vs(g, "white"),
      vs(g, "black"),
      g.rated ? "Рейтинг" : g.room ? "Комната" : "Обычная",
      duration(g.seconds ?? Math.max(0, (Date.now() - Date.parse(g.started_at)) / 1000)),
      g.finished_at
        ? (g.winner === "white" ? "Белые" : g.winner === "black" ? "Чёрные" : "Ничья") +
          " · " +
          (reasons[g.reason] || "Финиш")
        : '<span class="good">В игре</span>',
      replay(g.id),
    ]),
  );
}
export function players(rows) {
  return table(
    ["Игрок", "Профиль", "Рейтинг", "Партий", "Сегодня", "Победы", "Последний старт", "Создан"],
    rows.map((p) => [
      (p.online ? '<i class="dot"></i>' : "") + profile(p.id, p.name),
      p.guest ? "Гость" : "С почтой",
      n(p.rating),
      n(p.games),
      n(p.today_games),
      pct(p.wins, p.finished),
      ago(p.last_at),
      date(p.created_at),
    ]),
  );
}
export function player(p, details) {
  const sides = (p.sides || []).map((s) => [
    s.bot ? "Боты" : "Люди",
    n(s.games),
    n(s.wins),
    n(s.games - s.wins - s.draws),
    n(s.draws),
    pct(s.wins, s.games),
  ]);
  return (
    hint(
      (p.online ? "Онлайн" : "Офлайн") +
        " · " +
        (p.guest ? "Гость" : "С почтой") +
        " · Профиль создан " +
        stamp(p.created_at),
    ) +
    grid(
      stat("Рейтинг", n(p.rating)),
      stat("Всего партий", n(p.games)),
      stat("Активных дней", n(p.days)),
      stat("В игре", duration(p.seconds)),
    ) +
    card(
      "История",
      line("Первая игра", stamp(p.first_at)) +
        line("Последняя игра", stamp(p.last_at)) +
        line("Жалобы", `<a class="link" href="#reports/${p.id}">${p.reports} →</a>`),
    ) +
    card("Завершённые партии", table(["Соперник", "Игр", "Победы", "Поражения", "Ничьи", "% побед"], sides)) +
    '<div class="split">' +
    card(
      "Рейтинг после партии",
      chart(
        p.ratings?.map((r) => ({ ...r, day: r.finished_at })),
        [["rating", "До 365 последних рейтинговых игр"]],
      ),
    ) +
    card("Любимые расстановки", formations(details)) +
    "</div>" +
    '<div class="split">' +
    card("Частые соперники", p.rivals?.map((r) => line(profile(r.peer, r.opponent), r.n)).join("") || empty) +
    card("Друзья", p.friends?.map((f) => profile(f.id, f.name)).join(" · ") || empty) +
    "</div>"
  );
}
export function reports(rows) {
  const tags = {
    abuse: "Оскорбления",
    inappropriate_name: "Ник",
    cheating: "Нечестная игра",
    spam: "Спам",
    other: "Другое",
  };
  return table(
    ["Дата", "От кого", "На кого", "Причина", "Комментарий", "Статус", ""],
    rows.map((r) => [
      stamp(r.created_at),
      profile(r.reporter_id, r.reporter),
      profile(r.target_id, r.target),
      tags[r.reason],
      '<div style="max-width:320px;white-space:normal;overflow-wrap:anywhere">' + esc(r.comment) + "</div>",
      { open: "Открыта", resolved: "Решена", dismissed: "Отклонена" }[r.status],
      r.game_id ? replay(r.game_id) : "",
    ]),
  );
}
function feed(l, count) {
  const tags = { account: "Профиль", start: "Старт", end: "Финиш", queue: "В поиске" };
  return (
    l.events
      ?.slice(0, count)
      .map(
        (e) => `<div class="event"><span class="badge ${e.kind}">${tags[e.kind]}</span>
 <span>${e.player ? profile(e.player, e.title) : esc(e.title)}</span><time title="${stamp(e.at)}">${ago(e.at)}</time></div>`,
      )
      .join("") || empty
  );
}
function pulse(l) {
  return `<div class="live"><span class="pin">LIVE</span><a href="#players/online">Онлайн <strong>${n(l.online)}</strong></a>
 <a href="#live">Идёт партий <strong>${n(l.active)}</strong></a><a href="#queue">В поиске <strong>${n(l.queued)}</strong></a></div>`;
}
export function live(l) {
  return (
    pulse(l) +
    card("Активные партии · до 50 последних", games(l.games || [])) +
    card("Последние события", feed(l, 25))
  );
}
function compare(label, x, y, icon) {
  const delta = y ? Math.round(((x - y) * 100) / y) : null;
  return stat(
    label,
    n(x),
    y == null
      ? ""
      : (delta == null
          ? ""
          : `<span class="${delta < 0 ? "bad" : "good"}">${delta > 0 ? "+" : ""}${delta}%</span> · `) +
          "было " +
          n(y),
    icon,
  );
}
function metrics(a, b) {
  return grid(
    compare("Партии", a.games, b?.games, "games"),
    compare("Игроки", a.players, b?.players, "players"),
    compare("Новые игроки", a.new, b?.new, "growth"),
    compare("Вернулись", a.players - a.new, b ? b.players - b.new : null, "retention"),
  );
}
function trends(s) {
  return chart(s.days, [
    ["games", "Партии"],
    ["players", "Игроки"],
    ["new", "Новые игроки"],
  ]);
}
export function overview(s, l) {
  const a = s.totals.today;
  const recent = card(
    "Последняя активность",
    line("Старт партии", ago(s.last_start)) +
      line("Финиш партии", ago(s.last_end)) +
      line("Новый игрок", ago(s.last_new)),
  );
  const detail = card(
    "Сегодня",
    line("Партий на игрока", n(a.players ? a.entries / a.players : null)) +
      line("Средняя партия", duration(a.duration)) +
      line("Против ботов", pct(a.bots, a.games)),
  );
  return (
    pulse(l) +
    hint("Сегодня по МСК · сравнение со вчерашним днём") +
    metrics(a, s.totals.yesterday) +
    '<div class="split overview">' +
    card("Динамика за 7 дней", trends(s)) +
    '<div class="stack">' +
    recent +
    detail +
    card(
      "Аудитория",
      line("Аккаунтов", n(s.accounts)) + line("Играли за неделю", n(s.totals.current.players)),
    ) +
    "</div>" +
    card("События", feed(l, 5)) +
    "</div>"
  );
}
function heatmap(data) {
  const cells = new Map((data || []).map((r) => [r.dow + "-" + r.hr, r.n]));
  const max = Math.max(1, ...cells.values());
  const hours = Array.from({ length: 24 }, (_, i) => i);
  const days = ["Пн", "Вт", "Ср", "Чт", "Пт", "Сб", "Вс"];
  return (
    '<div class="scroll"><div class="heat"><span></span>' +
    hours.map((h) => "<span>" + h + "</span>").join("") +
    days
      .map(
        (d, i) =>
          "<span>" +
          d +
          "</span>" +
          hours
            .map((h) => {
              const count = cells.get(i + 1 + "-" + h) || 0;
              return `<i title="${d} ${h}:00 · ${count}" style="background:rgba(149,237,188,${0.05 + (0.95 * count) / max})"></i>`;
            })
            .join(""),
      )
      .join("") +
    "</div></div>" +
    hint("По Москве. Чем ярче ячейка, тем больше началось партий.")
  );
}
export function growth(s, days) {
  let accounts = s.accounts - s.days.reduce((a, b) => a + b.accounts, 0);
  const rows = s.days.map((d) => ({
    ...d,
    all: (accounts += d.accounts),
    hours: d.spent / 3600,
    human: d.games - d.bots,
    frequency: d.players ? d.entries / d.players : 0,
  }));
  return (
    hint(days ? "Сравнение с предыдущим периодом той же длины. Сегодняшний день ещё идёт." : "Вся история") +
    metrics(s.totals.current, days ? s.totals.previous : null) +
    card("Игры и аудитория", trends(s)) +
    '<div class="split">' +
    card(
      "Соперники",
      chart(rows, [
        ["human", "С людьми"],
        ["bots", "С ботами"],
      ]),
    ) +
    card(
      "Профили",
      chart(rows, [
        ["all", "Всего"],
        ["accounts", "Создано"],
      ]),
    ) +
    "</div>" +
    card(
      "Активность по дням",
      chart(rows, [
        ["new", "Новые"],
        ["returning", "Вернувшиеся"],
      ]),
    ) +
    '<div class="split">' +
    card("Частота игры", chart(rows, [["frequency", "Партий на игрока"]])) +
    card("Время в игре", chart(rows, [["hours", "Человеко-часов"]])) +
    "</div>" +
    card("Начало партий по часам", heatmap(s.heat)) +
    card(
      "По дням",
      table(
        [
          "Дата",
          "Партий",
          "С ботами",
          "Игроков",
          "Новых",
          "Вернулись",
          "Игр на игрока",
          "Чел. ч",
          "Профилей",
        ],
        rows
          .reverse()
          .map((r) => [
            date(r.day),
            r.games,
            r.bots,
            r.players,
            r.new,
            r.returning,
            n(r.frequency),
            n(r.hours),
            r.all,
          ]),
      ),
    )
  );
}
export function retention(r) {
  const days = [1, 7, 30];
  const ratio = (o, k) => pct(o["d" + k], o["eligible" + k]);
  return (
    grid(
      ...["dau", "wau", "mau"].map((k, i) =>
        stat(k.toUpperCase(), n(r[k]), ["Сегодня", "За 7 дней", "За 30 дней"][i]),
      ),
      stat("DAU / MAU", pct(r.dau, r.mau)),
    ) +
    grid(
      ...days.map((k) => stat("D" + k, ratio(r, k), r["d" + k] + " из " + r["eligible" + k])),
      stat("Ушедшие", n(r.inactive), "Не играли 30 дней"),
    ) +
    hint(
      "Возврат точно на 1-й, 7-й или 30-й день после первой игры. Учитываются только полностью прошедшие дни.",
    ) +
    card(
      "После первой игры с ботом",
      line(
        "Вернулись на следующий день",
        pct(r.botreturned, r.boteligible) + " · " + r.botreturned + " из " + r.boteligible,
      ),
    ) +
    card(
      "От профиля к первой игре",
      [
        "Создали профиль",
        "Начали первую партию",
        "Завершили первую",
        "Сыграли 2+",
        "Сыграли 5+",
        "Сыграли 10+",
      ]
        .map((label, i) =>
          bar(label, r[["accounts", "players", "first_finished", "second", "fifth", "tenth"][i]], r.accounts),
        )
        .join(""),
    ) +
    card(
      "По неделе первой партии",
      table(
        ["С понедельника", "Игроки", "D1", "D7", "D30"],
        (r.weekly || []).map((w) => [
          date(w.week),
          w.players,
          ...days.map((k) => ratio(w, k) + " (" + w["d" + k] + "/" + w["eligible" + k] + ")"),
        ]),
      ),
    )
  );
}
function formations(b) {
  return table(
    ["Расстановка", "Игр", "Победы"],
    (b.forms || []).map((f) => [forms[f.formation], f.n, pct(f.wins, f.n)]),
  );
}
export function balance(b) {
  return (
    grid(
      stat("Победы белых", pct(b.white, b.finished)),
      stat("Победы чёрных", pct(b.black, b.finished)),
      stat("Ходов в среднем", n(b.moves)),
      stat("Средняя партия", duration(b.duration)),
    ) +
    '<div class="split">' +
    card(
      "Завершение партии",
      (b.reasons || []).map((r) => bar(reasons[r.reason] || "Прочее", r.n, b.finished)).join("") || empty,
    ) +
    card(
      "Режимы",
      bar("Рейтинг", b.rated, b.games) +
        bar("Комнаты", b.room, b.games) +
        bar("Обычные", b.games - b.rated - b.room, b.games) +
        line("Победы людей против ботов", pct(b.human_wins, b.bots)),
    ) +
    "</div>" +
    card(
      "Стартовые расстановки игроков",
      formations(b) +
        hint("По первой открытой позиции завершённых игр. Учитывается и классика по умолчанию."),
    ) +
    card(
      "Текущий рейтинг всех игравших",
      table(
        ["Рейтинг", "Игроки"],
        (b.ratings || []).map((r) => [r.rating + " – " + (r.rating + 99), r.n]),
      ),
    )
  );
}
export function queue(q) {
  const rows = q.days || [];
  const sum = (k) => rows.reduce((s, d) => s + (d[k] || 0), 0);
  const found = sum("human") + sum("bot");
  return (
    grid(
      stat("Среднее ожидание", found ? n(sum("ms") / found / 1000) + " с" : "—", "До подбора"),
      stat("Нашли человека", n(sum("human")), pct(sum("human"), found)),
      stat("Получили бота", n(sum("bot")), pct(sum("bot"), found)),
      stat("Отменили", n(sum("canceled")), "Истекло поисков · " + sum("expired")),
    ) +
    card(
      "Повторные встречи",
      line("В этой паре уже играли", pct(q.repeats, q.human) + " · " + q.repeats + " из " + q.human) +
        hint("За выбранный период, только между людьми в публичном подборе."),
    ) +
    card(
      "Дневные пики · все режимы",
      chart(
        rows.filter((d) => d.online != null),
        [
          ["online", "Онлайн"],
          ["queued", "Очередь"],
          ["active", "Партии"],
        ],
      ),
    ) +
    card(
      "Поиски по дням",
      table(
        ["Дата", "Человек", "Бот", "Отмена", "Истёк", "До подбора"],
        [...rows]
          .reverse()
          .map((d) => [
            date(d.day),
            d.human || 0,
            d.bot || 0,
            d.canceled || 0,
            d.expired || 0,
            d.ms != null ? n(d.ms / 1000 / (d.human + d.bot)) + " с" : "—",
          ]),
      ),
    ) +
    card(
      "По часам · МСК",
      table(
        ["Час", "Человек", "Бот", "Доля людей"],
        (q.hours || []).map((h) => [h.hr + ":00", h.human, h.bot, pct(h.human, h.human + h.bot)]),
      ),
    ) +
    hint(
      "Учитывается каждый поиск. Встреча двух игроков даёт два успешных поиска. Данные накапливаются с момента обновления сервера.",
    )
  );
}
export function records(r) {
  const goal = 10 ** Math.max(2, String(r.players).length);
  return (
    grid(
      stat("Всего партий", n(r.games)),
      stat("Игроков", n(r.players)),
      stat("Человеко-часов", n(r.spent / 3600)),
      stat("Пиковый онлайн", n(r.peak?.online), stamp(r.peak?.sampled_at)),
    ) +
    card(
      "Рекорды за всё время",
      line("Партий за сутки", r.daily ? r.daily.n + " · " + date(r.daily.day) : "—") +
        line("Новичков за сутки", r.newcomers ? r.newcomers.n + " · " + date(r.newcomers.day) : "—") +
        line("Самый активный", r.avid ? profile(r.avid.id, r.avid.name) + " · " + r.avid.n : "—") +
        line("Побед подряд", r.streak ? profile(r.streak.id, r.streak.name) + " · " + r.streak.n : "—") +
        line(
          "Самая длинная партия",
          r.longest ? duration(r.longest.seconds) + " · " + replay(r.longest.id) : "—",
        ),
    ) +
    card("Следующая цель", bar(n(goal) + " игроков", r.players, goal)) +
    hint("Онлайн измеряется раз в минуту. Короткие пики могут не попасть в историю.")
  );
}
