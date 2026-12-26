 , first_games as (
 select distinct on(pid) pid,finished_at,bot from plays order by pid,started_at,id
), cohorts as (
 select pid,first_day,today-first_day age,sum(games) n,
 bool_or(day=first_day+1) d1,bool_or(day=first_day+7) d7,bool_or(day=first_day+30) d30,
 max(day) last_day
 from activity,clock group by pid,first_day,today
), weekly as (
 select date_trunc('week',first_day::timestamp)::date as week,count(*) players,
 count(*) filter(where age>1) eligible1,count(*) filter(where age>1 and d1) d1,
 count(*) filter(where age>7) eligible7,count(*) filter(where age>7 and d7) d7,
 count(*) filter(where age>30) eligible30,count(*) filter(where age>30 and d30) d30
 from cohorts group by 1
), totals as (
 select count(*) players,count(*) filter(where n>=2) as second,count(*) filter(where n>=5) fifth,
 count(*) filter(where n>=10) tenth,count(*) filter(where last_day=today) dau,
 count(*) filter(where last_day>today-7) wau,count(*) filter(where last_day>today-30) mau,
 count(*) filter(where last_day<=today-30) inactive,
 count(*) filter(where age>1) eligible1,count(*) filter(where age>1 and d1) d1,
 count(*) filter(where age>7) eligible7,count(*) filter(where age>7 and d7) d7,
 count(*) filter(where age>30) eligible30,count(*) filter(where age>30 and d30) d30
 from cohorts,clock
)
select to_jsonb(totals)||jsonb_build_object('accounts',(select count(*) from people),
 'first_finished',(select count(*) from first_games where finished_at is not null),
 'boteligible',(select count(*) from cohorts join first_games using(pid) where bot and age>1),
 'botreturned',(select count(*) from cohorts join first_games using(pid) where bot and age>1 and d1),
 'weekly',(select json_agg(weekly order by week desc) from weekly)) from totals
