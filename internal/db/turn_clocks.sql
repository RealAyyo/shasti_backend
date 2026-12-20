-- Already running games use the clock policy in position, including preparation.
ALTER TABLE games ADD COLUMN room_turn_seconds integer CHECK (room_turn_seconds IN (10, 20));
UPDATE games SET room_turn_seconds = 20 WHERE status = 'waiting';

ALTER TABLE invitations ADD COLUMN turn_seconds integer NOT NULL DEFAULT 20 CHECK (turn_seconds IN (10, 20));

-- Stop old matchmakers before this migration. Keep the column for the rollout.
DELETE FROM seats WHERE game_id IS NULL AND blitz;
