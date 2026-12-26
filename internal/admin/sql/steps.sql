select json_build_object('game',m,'frames',(
 select json_agg(json_build_object('kind',kind,'at',at,'board',position->'board',
 'turn',position->'turn','move',position->'move_number','dice',position->'dice') order by version)
 from game_steps where game_id=m.id))
from matches m left join privacy w on w.player_id=m.white_id left join privacy b on b.player_id=m.black_id
where m.id=@id::uuid
and (wb or case when m.finished_at is null then w.live else w.history end='all')
and (bb or case when m.finished_at is null then b.live else b.history end='all')
