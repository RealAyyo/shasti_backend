, mine as (select * from plays where pid=@id::uuid),
 rivals as (select opponent,peer,count(*) n from mine where peer is not null and not bot group by 1,2 order by n desc,opponent limit 8),
 ratings as (select finished_at,rating+delta rating from mine where rated and finished_at is not null order by finished_at desc limit 365),
 sides as (
 select bot,count(*) games,count(*) filter(where won) wins,count(*) filter(where winner='') draws
 from mine where finished_at is not null group by bot
)
select to_jsonb(p)||jsonb_build_object(
 'games',(select count(*) from mine),'days',(select count(distinct day) from mine),
 'first_at',(select min(started_at) from mine),'last_at',(select max(started_at) from mine),
 'seconds',(select sum(seconds) from mine),'rivals',(select json_agg(rivals) from rivals),
 'ratings',(select json_agg(ratings order by finished_at) from ratings),
 'sides',(select json_agg(sides) from sides),
 'friends',(select json_agg(json_build_object('id',f.id,'name',f.name) order by f.name)
 from friendships x join players f on f.id=case when lo=p.id then hi else lo end
 where accepted and p.id in(lo,hi)),
 'reports',(select count(*) from player_reports where target_id=p.id))
 from people p where p.id=@id::uuid
