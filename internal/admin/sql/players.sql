, stats as (
 select pid,count(*) games,min(day) first_day,max(day) last_day,max(started_at) last_at,
 count(*) filter(where day=today) today_games,count(*) filter(where won) wins,count(finished_at) finished
 from plays,clock group by pid
), rows as (
 select p.*,s.last_at,coalesce(s.games,0) games,coalesce(s.today_games,0) today_games,s.wins,s.finished,
 count(*) over() total
 from people p left join stats s on s.pid=p.id cross join clock
 where (strpos(lower(name),lower(@q))>0 or p.id::text=@q)
 and case @filter when 'online' then online when 'today' then last_day=today when 'new' then first_day=today
 when 'guest' then guest when 'registered' then not guest when 'one' then games=1 and last_day<today
 when '7' then last_day<=today-7 when '14' then last_day<=today-14 when '30' then last_day<=today-30
 when 'never' then games is null else true end
 order by case @sort when 'games' then coalesce(games,0) when 'rating' then rating when 'today' then today_games end desc nulls last,
 case when @sort='created' then created_at else last_at end desc nulls last,p.id
 limit 25 offset @offset
)
select coalesce(json_agg(rows),'[]') from rows
