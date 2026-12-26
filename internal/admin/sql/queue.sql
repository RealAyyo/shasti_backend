, searches as (
 select *, (ended_at at time zone 'Europe/Moscow')::date as day from search_outcomes,period
 where (@days::int=0 or ended_at>=since::timestamp at time zone 'Europe/Moscow')
 and case @filter when 'rated' then rated when 'ordinary' then not rated else true end
), samples as (
 select (sampled_at at time zone 'Europe/Moscow')::date as day,max(online) online,max(queued) queued,max(active) active
 from online_samples,period where @days::int=0 or sampled_at>=since::timestamp at time zone 'Europe/Moscow' group by 1
), results as (
 select day,count(*) filter(where outcome='human') human,count(*) filter(where outcome='bot') bot,
 count(*) filter(where outcome='cancel') canceled,count(*) filter(where outcome='expired') expired,
 sum(wait_ms) filter(where outcome in ('human','bot')) ms
 from searches group by day
), hourly as (
 select extract(hour from ended_at at time zone 'Europe/Moscow') hr,count(*) filter(where outcome='human') human,
 count(*) filter(where outcome='bot') bot from searches group by 1 order by 1
), opponents as (
 select least(white_id,black_id) a,greatest(white_id,black_id) b,count(*) n
 from matches,period where day>=since and not bot and not room and white_id is not null and black_id is not null
 and case @filter when 'rated' then rated when 'ordinary' then not rated else true end
 group by 1,2
), daily as (select * from results full join samples using(day) order by day)
select json_build_object(
 'human',(select coalesce(sum(n),0) from opponents),
 'repeats',(select coalesce(sum(n-1),0) from opponents),
 'days',(select json_agg(daily) from daily),'hours',(select json_agg(hourly) from hourly))
