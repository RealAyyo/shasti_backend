, rows as (
 select r.created_at,r.reason,r.status,r.comment,r.target_id,r.reporter_id,r.game_id,
 a.name reporter,b.name target,count(*) over() total
 from player_reports r join players a on a.id=r.reporter_id join players b on b.id=r.target_id
 where (@filter='' or status=@filter) and (@id='' or r.target_id::text=@id)
 order by r.created_at desc,r.id limit 25 offset @offset
)
select coalesce(json_agg(rows),'[]') from rows
