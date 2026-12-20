-- Once a player is erased, the other participant keeps the result and moves.
-- Live games still require both participants. The old check also required a
-- black player in finished games, so replace it without rewriting rows.
-- The API maps absent participants to a non-identifying, non-null object.
ALTER TABLE games
    -- squawk-ignore ban-drop-not-null
    ALTER COLUMN white_id DROP NOT NULL,
    -- squawk-ignore ban-drop-constraint
    DROP CONSTRAINT games_check2,
    ADD CONSTRAINT games_participants CHECK (
        (status NOT IN ('waiting','active') OR white_id IS NOT NULL)
        AND (status <> 'active' OR black_id IS NOT NULL)
        AND (position IS NULL OR started_at IS NOT NULL)
    ) NOT VALID;

CREATE TABLE player_reports (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    reporter_id uuid NOT NULL REFERENCES players ON DELETE CASCADE,
    target_id uuid NOT NULL REFERENCES players ON DELETE CASCADE,
    target_name text NOT NULL,
    game_id uuid REFERENCES games,
    reason text NOT NULL CHECK (reason IN ('abuse','inappropriate_name','cheating','spam','other')),
    comment text NOT NULL DEFAULT '' CHECK (char_length(comment) <= 500),
    created_at timestamptz NOT NULL DEFAULT now(),
    status text NOT NULL DEFAULT 'open' CHECK (status IN ('open','resolved','dismissed')),
    CHECK (reporter_id <> target_id),
    CHECK (reason <> 'other' OR length(trim(comment)) > 0)
);
CREATE UNIQUE INDEX report_open ON player_reports (reporter_id,target_id,reason,game_id)
    NULLS NOT DISTINCT WHERE status='open';
CREATE INDEX report_budget ON player_reports (reporter_id,created_at);
CREATE INDEX report_subject ON player_reports (target_id);
CREATE INDEX report_age ON player_reports (created_at);
