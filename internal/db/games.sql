CREATE TABLE games (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    status text NOT NULL CHECK (status IN ('waiting','active','finished','canceled')),
    code text CHECK (code ~ '^[0-9]{8}$'),
    white_id uuid NOT NULL REFERENCES players,
    black_id uuid REFERENCES players,
    white_rating integer NOT NULL CHECK (white_rating >= 0),
    black_rating integer NOT NULL DEFAULT 0 CHECK (black_rating >= 0),
    white_delta integer NOT NULL DEFAULT 0,
    black_delta integer NOT NULL DEFAULT 0,
    rated boolean NOT NULL DEFAULT false,
    version integer NOT NULL CHECK (version > 0),
    position jsonb,
    next_at timestamptz,
    started_at timestamptz,
    finished_at timestamptz,
    CHECK (white_id <> black_id),
    CHECK ((status IN ('active','finished')) = (position IS NOT NULL)),
    CHECK (position IS NULL OR (black_id IS NOT NULL AND started_at IS NOT NULL)),
    CHECK ((status = 'active') = (next_at IS NOT NULL)),
    CHECK ((status = 'finished') = (finished_at IS NOT NULL))
);
CREATE UNIQUE INDEX room_codes ON games(code) WHERE status = 'waiting';
CREATE INDEX scheduled ON games(next_at) WHERE status = 'active';
CREATE INDEX white_history ON games(white_id,finished_at DESC,id DESC) WHERE status='finished';
CREATE INDEX black_history ON games(black_id,finished_at DESC,id DESC) WHERE status='finished';

-- One row per occupied player, covering both matchmaking and room/game membership.
CREATE TABLE seats (
    player_id uuid PRIMARY KEY REFERENCES players,
    game_id uuid REFERENCES games,
    rated boolean NOT NULL DEFAULT false,
    entered_at timestamptz NOT NULL DEFAULT now(),
    bot_after timestamptz,
    online_until timestamptz NOT NULL,
    ready boolean NOT NULL DEFAULT false,
    last_emotion timestamptz,
    CHECK ((game_id IS NULL) = (bot_after IS NOT NULL))
);
CREATE INDEX occupants ON seats(game_id);
CREATE INDEX queue_fifo ON seats(entered_at,player_id) WHERE game_id IS NULL;
CREATE INDEX presence_timeout ON seats(online_until);

CREATE TABLE receipts (
    player_id uuid NOT NULL REFERENCES players,
    key text NOT NULL CHECK (length(key) BETWEEN 16 AND 64),
    digest bytea NOT NULL CHECK (octet_length(digest)=32),
    response jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (player_id,key)
);
CREATE INDEX receipt_expiry ON receipts(created_at);

CREATE TABLE game_steps (
    game_id uuid NOT NULL REFERENCES games,
    version integer NOT NULL CHECK(version>0),
    kind text NOT NULL,
    at timestamptz NOT NULL,
    position jsonb NOT NULL,
    PRIMARY KEY(game_id,version)
);
CREATE FUNCTION protect_replay() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'game history is immutable';
END
$$;
CREATE TRIGGER immutable_game_steps BEFORE UPDATE OR DELETE ON game_steps
    FOR EACH ROW EXECUTE FUNCTION protect_replay();

CREATE TABLE outbox (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    player_id uuid NOT NULL REFERENCES players,
    payload jsonb NOT NULL,
    available_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX pending_events ON outbox(available_at,id);
CREATE INDEX free_bots ON players(rating) WHERE is_bot;
