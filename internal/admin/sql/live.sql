, events as (
 (select created_at as at,'account' kind,name title,id player,null::uuid game from people order by created_at desc limit 25)
 union all
 (select started_at,'start',white||' · '||black,null,id from matches order by started_at desc limit 25)
 union all
 (select finished_at,'end',white||' · '||black||case winner when 'white' then ' — победа белых'
 when 'black' then ' — победа чёрных' else ' — ничья' end,null,id from matches where finished_at is not null order by finished_at desc limit 25)
 union all
 (select entered_at,'queue',name,id,null from people where queued order by entered_at desc limit 25)
)
select json_build_object(
 'online',(select count(*) from people where online),
 'queued',(select count(*) from people where queued),
 'active',(select count(*) from games where status='active'),
 'events',(select json_agg(e) from (select * from events order by at desc limit 25) e),
 'games',(select json_agg(g) from (select * from matches where finished_at is null order by started_at desc limit 50) g))
