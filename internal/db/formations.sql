-- Queue/room capabilities and hidden choices live only as long as a seat.
-- The lobby ready bit remains independent of a locked-in choice on disconnect.
ALTER TABLE seats
    ADD COLUMN formations boolean NOT NULL DEFAULT false,
    ADD COLUMN formation text,
    ADD CONSTRAINT seats_valid_formation CHECK (
        formation IS NULL OR (game_id IS NOT NULL AND NOT ready
            AND formation IN ('classic','attack','fortress'))
    );
