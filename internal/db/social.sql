ALTER TABLE players ADD COLUMN needs_name boolean NOT NULL DEFAULT false;
CREATE INDEX directory_prefix ON players(lower(name) text_pattern_ops)
    WHERE email IS NOT NULL AND NOT needs_name;
CREATE TABLE friendships (
    lo uuid NOT NULL REFERENCES players,
    hi uuid NOT NULL REFERENCES players,
    sender uuid NOT NULL,
    accepted boolean NOT NULL DEFAULT false,
    PRIMARY KEY(lo,hi),
    CHECK(lo<hi AND sender IN (lo,hi))
);
CREATE INDEX friend_reverse ON friendships(hi,lo);
CREATE TABLE blocks (
    actor uuid NOT NULL REFERENCES players,
    target uuid NOT NULL REFERENCES players,
    PRIMARY KEY(actor,target),
    CHECK(actor<>target)
);
CREATE INDEX blocks_reverse ON blocks(target,actor);
CREATE TABLE invitations (
    lo uuid NOT NULL,
    hi uuid NOT NULL,
    sender uuid NOT NULL,
    id uuid NOT NULL UNIQUE DEFAULT gen_random_uuid(),
    expires_at timestamptz NOT NULL DEFAULT (clock_timestamp()+interval '60 seconds'),
    PRIMARY KEY(lo,hi),
    FOREIGN KEY(lo,hi) REFERENCES friendships ON DELETE CASCADE,
    CHECK(sender IN (lo,hi))
);
CREATE INDEX invitation_expiry ON invitations(expires_at);
CREATE TABLE idle_presence (
    player_id uuid PRIMARY KEY REFERENCES players,
    until_at timestamptz NOT NULL
);
CREATE TABLE privacy (
    player_id uuid PRIMARY KEY REFERENCES players,
    live text NOT NULL CHECK(live IN ('friends','all','nobody')),
    history text NOT NULL CHECK(history IN ('friends','all','nobody'))
);
CREATE TABLE spectators (
    viewer uuid PRIMARY KEY REFERENCES players,
    owner_id uuid NOT NULL REFERENCES players,
    game_id uuid NOT NULL REFERENCES games,
    expires_at timestamptz NOT NULL,
    CHECK(viewer<>owner_id)
);
CREATE INDEX viewers ON spectators(game_id,expires_at);
ALTER TABLE outbox ADD COLUMN watch_id uuid REFERENCES games;
CREATE FUNCTION is_blocked(a uuid,b uuid) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS(SELECT FROM blocks WHERE (actor=a AND target=b) OR (actor=b AND target=a))
$$;
CREATE FUNCTION can_view(v uuid,owner_id uuid,opponent uuid,is_live boolean)
RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT v<>owner_id AND v<>opponent AND NOT is_blocked(v,owner_id) AND NOT is_blocked(v,opponent)
 AND NOT EXISTS(SELECT FROM privacy WHERE player_id=opponent
   AND (CASE WHEN is_live THEN live ELSE history END)='nobody')
 AND CASE coalesce((SELECT CASE WHEN is_live THEN live ELSE history END
   FROM privacy WHERE player_id=owner_id),'friends')
 WHEN 'all' THEN true WHEN 'friends' THEN EXISTS(
   SELECT FROM friendships WHERE lo=least(v,owner_id) AND hi=greatest(v,owner_id) AND accepted)
 ELSE false END
$$;

CREATE TABLE push_devices (
    session_hash bytea PRIMARY KEY REFERENCES sessions(token_hash) ON DELETE CASCADE,
    token text NOT NULL UNIQUE CHECK(length(token) BETWEEN 20 AND 2048)
);
CREATE TABLE push_jobs (
    invite_id uuid NOT NULL REFERENCES invitations(id) ON DELETE CASCADE,
    session_hash bytea NOT NULL REFERENCES push_devices(session_hash) ON DELETE CASCADE,
    available_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(invite_id,session_hash)
);
CREATE INDEX push_due ON push_jobs(available_at);
CREATE INDEX device_jobs ON push_jobs(session_hash);
