CREATE TABLE players (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL CHECK (char_length(name) BETWEEN 3 AND 24),
    email text UNIQUE CHECK (email = lower(email) AND length(email) BETWEEN 3 AND 254),
    is_bot boolean NOT NULL DEFAULT false,
    rating integer NOT NULL DEFAULT 1000 CHECK (rating >= 0),
    wins integer NOT NULL DEFAULT 0 CHECK (wins >= 0),
    losses integer NOT NULL DEFAULT 0 CHECK (losses >= 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (NOT is_bot OR email IS NULL)
);
CREATE UNIQUE INDEX players_name_unique ON players (lower(name));

CREATE TABLE sessions (
    token_hash bytea PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    player_id uuid NOT NULL REFERENCES players(id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL
);
CREATE INDEX sessions_player ON sessions (player_id);
CREATE INDEX sessions_expiry ON sessions (expires_at);

CREATE TABLE email_codes (
    email text PRIMARY KEY,
    challenge_hash bytea UNIQUE NOT NULL CHECK (octet_length(challenge_hash) = 32),
    code_hash bytea NOT NULL CHECK (octet_length(code_hash) = 32),
    attempts_left smallint NOT NULL DEFAULT 5 CHECK (attempts_left BETWEEN 0 AND 5),
    sent_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    CHECK (expires_at > sent_at)
);
CREATE INDEX email_codes_expiry ON email_codes (expires_at);
