package arena

import "context"

// READ COMMITTED gives each sample a single snapshot. Multiple workers can
// attempt the same minute, but only one sample will be stored.
func (s *Service) sample(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `insert into online_samples
 select date_trunc('minute',now(),'UTC'),count(*),count(*) filter(where queued),
 (select count(*) from games where status='active')
 from (
 select s.game_id is null as queued from seats s join players p on p.id=s.player_id
 where not p.is_bot and s.online_until>now()
 union all
 select false from idle_presence d join players p on p.id=d.player_id
 where not p.is_bot and d.until_at>now() and not exists(select from seats where player_id=d.player_id)
 ) present on conflict do nothing`)
	return err
}

// Only seats actually removed or claimed by this transaction produce events.
// For abandoned tickets exclude the grace period after presence expired.
const recordSearch = `
 insert into search_outcomes(ended_at,wait_ms,rated,outcome)
 select ended_at,greatest(0,extract(epoch from ended_at-entered_at)*1000)::bigint,rated,outcome from ended`

const cancelSearch = `with ended as (
 delete from seats where game_id is null and player_id=$1
 returning entered_at,statement_timestamp() as ended_at,rated,'cancel' as outcome)` + recordSearch

const expireSearch = `with ended as (
 delete from seats where game_id is null and online_until<=now()-interval '60 seconds'
 returning entered_at,online_until as ended_at,rated,'expired' as outcome)` + recordSearch

const matchSearch = `with ended as (
 update seats set game_id=$3,bot_after=null where player_id in ($1,$2) and game_id is null
 returning entered_at,statement_timestamp() as ended_at,rated,
 case when $4 then 'bot' else 'human' end as outcome)` + recordSearch
