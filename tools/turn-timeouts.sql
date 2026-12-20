-- Run with psql -v since=... -v until=... on a reporting replica.
-- Filter on completion time, not on the time of the previous snapshot.
WITH completed AS (
    SELECT s.game_id, (prev.position->>'move_number')::integer AS move_number,
           CASE WHEN g.room_turn_seconds IS NOT NULL THEN 'private'
                WHEN g.rated THEN 'rated' ELSE 'casual' END AS mode,
           (prev.position->>'turn_seconds')::integer AS seconds,
           CASE WHEN prev.position->>'turn' = 'white' THEN b.is_bot ELSE w.is_bot END AS opponent_bot,
           s.kind = 'timeout' AS missed,
           prev.position->'dice' = '[0,0]'::jsonb AS awaiting_roll
    FROM game_steps s
    JOIN game_steps prev ON prev.game_id = s.game_id AND prev.version = s.version - 1
    JOIN games g ON g.id = s.game_id
    LEFT JOIN players w ON w.id = g.white_id
    LEFT JOIN players b ON b.id = g.black_id
    WHERE s.at >= :'since'::timestamptz AND s.at < :'until'::timestamptz
      AND prev.position->>'clock_version' = '2'
      AND (s.kind = 'timeout' OR (s.kind = 'move' AND s.position->>'forced_from' = ''))
      -- Deleted accounts are human. Bot accounts cannot be erased by players.
      AND NOT coalesce(CASE WHEN prev.position->>'turn' = 'white' THEN w.is_bot ELSE b.is_bot END, false)
)
SELECT mode, seconds, CASE WHEN opponent_bot THEN 'bot' ELSE 'human' END AS opponent,
       count(*) AS turns, count(*) FILTER (WHERE missed) AS timeouts,
       count(*) FILTER (WHERE missed AND awaiting_roll) AS roll_timeouts,
       count(*) FILTER (WHERE missed AND NOT awaiting_roll) AS move_timeouts,
       round(100.0 * count(*) FILTER (WHERE missed) / nullif(count(*), 0), 2) AS timeout_pct
FROM completed
GROUP BY 1, 2, 3
ORDER BY 1, 2, 3;
