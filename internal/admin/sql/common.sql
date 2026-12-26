-- Unused CTEs are skipped. Project only analytics fields, never session or contact data.
with clock as (select (now() at time zone 'Europe/Moscow')::date today),
people as not materialized (
 select p.id,p.name,p.rating,p.email is null guest,p.created_at,
        (p.created_at at time zone 'Europe/Moscow')::date created,
        coalesce(s.online_until,d.until_at,'-infinity')>now() online,
        s.player_id is not null and s.game_id is null and s.online_until>now() queued,
        s.entered_at,s.game_id
 from players p left join seats s on s.player_id=p.id left join idle_presence d on d.player_id=p.id
 where not p.is_bot
),
matches as not materialized (
 select g.id,g.started_at,g.finished_at,g.white_id,g.black_id,g.rated,
        g.white_rating,g.black_rating,g.white_delta,g.black_delta,
        (g.started_at at time zone 'Europe/Moscow')::date as day,
        extract(hour from g.started_at at time zone 'Europe/Moscow')::int hr,
        coalesce(w.name,'Игрок удалён') white,coalesce(b.name,'Игрок удалён') black,
        coalesce(w.is_bot,false) wb,coalesce(b.is_bot,false) bb,
        coalesce(w.is_bot or b.is_bot,false) bot,
        g.room_turn_seconds is not null room,
        g.position->>'winner' winner,g.position->>'reason' reason,(g.position->>'move_number')::int moves,
        extract(epoch from (g.finished_at-g.started_at)) seconds
 from games g left join players w on w.id=g.white_id left join players b on b.id=g.black_id
 where g.status in ('active','finished')
),
plays as not materialized (
 select m.*,side.pid,side.peer,side.opponent,side.color,side.rating,side.delta,
        m.winner=side.color won
 from matches m cross join lateral (values
 (white_id,black_id,black,'white',white_rating,white_delta,wb),
 (black_id,white_id,white,'black',black_rating,black_delta,bb)
 ) side(pid,peer,opponent,color,rating,delta,is_bot)
 where not side.is_bot and side.pid is not null
),
activity as (
 select pid,day,count(*) games,min(day) over(partition by pid) first_day
 from plays group by pid,day
),
period as (
 select today,case when @days::int=0 then least((select min(created) from people),
 (select min(day) from matches),today) else today-@days::int+1 end since from clock
)
