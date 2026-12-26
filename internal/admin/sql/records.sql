, daily as (select day,count(*) n from matches group by day order by n desc,day limit 1),
 newcomers as (select day,count(*) n from activity where day=first_day group by day order by n desc,day limit 1),
 avid as (select pid,sum(games) n from activity group by pid order by n desc,pid limit 1),
 runs as (select pid,won,count(*) filter(where won is not true) over(partition by pid order by started_at,id) run
 from plays where finished_at is not null),
 streak as (select pid,count(*) n from runs where won group by pid,run order by n desc,pid limit 1)
select json_build_object(
 'games',(select count(*) from matches),'players',(select count(distinct pid) from activity),
 'spent',(select sum(seconds*case when bot then 1 else 2 end) from matches),
 'peak',(select row_to_json(s) from online_samples s order by online desc,sampled_at limit 1),
 'daily',(select row_to_json(daily) from daily),'newcomers',(select row_to_json(newcomers) from newcomers),
 'avid',(select json_build_object('id',pid,'name',name,'n',n) from avid join players on players.id=pid),
 'streak',(select json_build_object('id',pid,'name',name,'n',n) from streak join players on players.id=pid),
 'longest',(select row_to_json(m) from matches m where finished_at is not null order by seconds desc limit 1))
