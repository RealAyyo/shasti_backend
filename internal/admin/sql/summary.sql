, daily as (
 select day,count(*) games,count(*) filter(where bot) bots,count(*) filter(where finished_at is not null) finished,
        round(sum(seconds)) seconds,round(sum(seconds*case when bot then 1 else 2 end)) spent
 from matches,period where day>=since group by day
), audience as (
 select day,count(*) players,count(*) filter(where first_day=day) as new,
 count(*) filter(where first_day<day) returning_players,sum(games) entries
 from activity,period where day>=since group by day
), series as (
 select day,coalesce(games,0) games,coalesce(bots,0) bots,coalesce(finished,0) finished,
 coalesce(seconds,0) seconds,coalesce(spent,0) spent,coalesce(players,0) players,
 coalesce(new,0) as new,coalesce(returning_players,0) as returning,coalesce(entries,0) entries,
 coalesce(accounts,0) accounts
 from (select since+generate_series(0,today-since) as day from period) dates
 left join daily using(day) left join audience using(day)
 left join (select created as day,count(*) accounts from people group by created) a using(day)
), windows as (
 select today as start_day,today as end_day,'today' as label from period
 union all select today-1,today-1,'yesterday' from period
 union all select since,today,'current' from period
 union all select since-(today-since+1),since-1,'previous' from period
), totals as (
 select label,count(distinct pid) players,count(distinct pid) filter(where first_day>=start_day) as new,
 coalesce(sum(games),0) entries
 from windows left join activity on day between start_day and end_day group by label
), games_by_window as (
 select label,count(id) games,count(id) filter(where bot) bots,round(avg(seconds)) duration
 from windows left join matches on day between start_day and end_day group by label
), heat as (
 select extract(isodow from day) dow,hr,count(*) n from matches,period where day>=since group by 1,2
)
select json_build_object(
 'days',(select json_agg(series order by day) from series),
 'totals',(select json_object_agg(label,t) from (select * from totals join games_by_window using(label)) t),
 'heat',(select json_agg(heat) from heat),
 'accounts',(select count(*) from people),
 'last_start',(select max(started_at) from matches),
 'last_end',(select max(finished_at) from matches),
 'last_new',(select max(first_at) from (select min(started_at) first_at from plays group by pid) a))
