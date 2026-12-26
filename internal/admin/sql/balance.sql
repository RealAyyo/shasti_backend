, selected as (
 select m.* from matches m,period where (@id='' and day>=since) or @id in (white_id::text,black_id::text)
), openings as (
 select s.id,side.color,side.winner,
 case when position->'board'->>side.edge<>'' then 'attack'
 when position->'board'->>side.home<>'' then 'fortress' else 'classic' end formation
 from selected s join game_steps gs on gs.game_id=s.id and gs.kind='start'
 cross join lateral (values('white',13,6,s.white_id,s.wb,s.winner='white'),
 ('black',50,57,s.black_id,s.bb,s.winner='black')) side(color,edge,home,pid,bot,winner)
 where not side.bot and (@id='' or side.pid::text=@id) and finished_at is not null
 and jsonb_array_length(position->'board')=64
), forms as (
 select formation,count(*) n,count(*) filter(where winner) wins from openings group by formation order by n desc
), reasons as (
 select reason,count(*) n from selected where finished_at is not null group by reason order by n desc
), ratings as (
 select (rating/100)*100 rating,count(*) n from people where exists(select from plays where pid=people.id) group by 1 order by 1
), totals as (
 select count(*) games,count(finished_at) finished,count(*) filter(where winner='white') white,
 count(*) filter(where winner='black') black,count(*) filter(where rated) rated,count(*) filter(where room) room,
 count(*) filter(where bot and finished_at is not null) bots,
 count(*) filter(where wb and winner='black' or bb and winner='white') human_wins,
 round(avg(moves) filter(where finished_at is not null),1) moves,round(avg(seconds)) duration
 from selected
)
select to_jsonb(totals)||jsonb_build_object('forms',(select json_agg(forms) from forms),
 'reasons',(select json_agg(reasons) from reasons),'ratings',(select json_agg(ratings) from ratings)) from totals
