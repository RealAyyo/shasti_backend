, rows as (
 select m.*,count(*) over() total from matches m
 where (@id='' or @id in (white_id::text,black_id::text))
 and (strpos(lower(white),lower(@q))>0 or strpos(lower(black),lower(@q))>0 or id::text=@q)
 and case @filter when 'bot' then bot when 'human' then not bot when 'active' then finished_at is null
 when 'room' then room when 'rated' then rated when 'ordinary' then not rated and not room else true end
 order by started_at desc,id limit 25 offset @offset
)
select coalesce(json_agg(rows),'[]') from rows
