SET statement_timeout = 0;
SET lock_timeout = 0;
SET idle_in_transaction_session_timeout = 0;
SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;
SELECT pg_catalog.set_config('search_path', '', false);
SET check_function_bodies = false;
SET xmloption = content;
SET client_min_messages = warning;
SET row_security = off;
CREATE SCHEMA shasti_snapshot;
CREATE FUNCTION shasti_snapshot.can_view(v uuid, owner_id uuid, opponent uuid, is_live boolean) RETURNS boolean
    LANGUAGE sql STABLE
    AS $$
 SELECT v<>owner_id AND v<>opponent AND NOT is_blocked(v,owner_id) AND NOT is_blocked(v,opponent)
 AND NOT EXISTS(SELECT FROM privacy WHERE player_id=opponent
   AND (CASE WHEN is_live THEN live ELSE history END)='nobody')
 AND CASE coalesce((SELECT CASE WHEN is_live THEN live ELSE history END
   FROM privacy WHERE player_id=owner_id),'friends')
 WHEN 'all' THEN true WHEN 'friends' THEN EXISTS(
   SELECT FROM friendships WHERE lo=least(v,owner_id) AND hi=greatest(v,owner_id) AND accepted)
 ELSE false END
$$;
CREATE FUNCTION shasti_snapshot.is_blocked(a uuid, b uuid) RETURNS boolean
    LANGUAGE sql STABLE
    AS $$
 SELECT EXISTS(SELECT FROM blocks WHERE (actor=a AND target=b) OR (actor=b AND target=a))
$$;
CREATE FUNCTION shasti_snapshot.protect_replay() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    RAISE EXCEPTION 'game history is immutable';
END
$$;
SET default_tablespace = '';
SET default_table_access_method = heap;
CREATE TABLE shasti_snapshot.blocks (
    actor uuid NOT NULL,
    target uuid NOT NULL,
    CONSTRAINT blocks_check CHECK ((actor <> target))
);
CREATE TABLE shasti_snapshot.email_codes (
    email text NOT NULL,
    challenge_hash bytea NOT NULL,
    code_hash bytea NOT NULL,
    attempts_left smallint DEFAULT 5 NOT NULL,
    sent_at timestamp with time zone DEFAULT now() NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    CONSTRAINT email_codes_attempts_left_check CHECK (((attempts_left >= 0) AND (attempts_left <= 5))),
    CONSTRAINT email_codes_challenge_hash_check CHECK ((octet_length(challenge_hash) = 32)),
    CONSTRAINT email_codes_check CHECK ((expires_at > sent_at)),
    CONSTRAINT email_codes_code_hash_check CHECK ((octet_length(code_hash) = 32))
);
CREATE TABLE shasti_snapshot.friendships (
    lo uuid NOT NULL,
    hi uuid NOT NULL,
    sender uuid NOT NULL,
    accepted boolean DEFAULT false NOT NULL,
    CONSTRAINT friendships_check CHECK (((lo < hi) AND ((sender = lo) OR (sender = hi))))
);
CREATE TABLE shasti_snapshot.game_steps (
    game_id uuid NOT NULL,
    version integer NOT NULL,
    kind text NOT NULL,
    at timestamp with time zone NOT NULL,
    "position" jsonb NOT NULL,
    CONSTRAINT game_steps_version_check CHECK ((version > 0))
);
CREATE TABLE shasti_snapshot.games (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    status text NOT NULL,
    code text,
    white_id uuid,
    black_id uuid,
    white_rating integer NOT NULL,
    black_rating integer DEFAULT 0 NOT NULL,
    white_delta integer DEFAULT 0 NOT NULL,
    black_delta integer DEFAULT 0 NOT NULL,
    rated boolean DEFAULT false NOT NULL,
    version integer NOT NULL,
    "position" jsonb,
    next_at timestamp with time zone,
    started_at timestamp with time zone,
    finished_at timestamp with time zone,
    room_turn_seconds integer,
    CONSTRAINT games_black_rating_check CHECK ((black_rating >= 0)),
    CONSTRAINT games_check CHECK ((white_id <> black_id)),
    CONSTRAINT games_check1 CHECK (((status = ANY (ARRAY['active'::text, 'finished'::text])) = ("position" IS NOT NULL))),
    CONSTRAINT games_check3 CHECK (((status = 'active'::text) = (next_at IS NOT NULL))),
    CONSTRAINT games_check4 CHECK (((status = 'finished'::text) = (finished_at IS NOT NULL))),
    CONSTRAINT games_code_check CHECK ((code ~ '^[0-9]{8}$'::text)),
    CONSTRAINT games_participants CHECK ((((status <> ALL (ARRAY['waiting'::text, 'active'::text])) OR (white_id IS NOT NULL)) AND ((status <> 'active'::text) OR (black_id IS NOT NULL)) AND (("position" IS NULL) OR (started_at IS NOT NULL)))),
    CONSTRAINT games_room_turn_seconds_check CHECK ((room_turn_seconds = ANY (ARRAY[10, 20]))),
    CONSTRAINT games_status_check CHECK ((status = ANY (ARRAY['waiting'::text, 'active'::text, 'finished'::text, 'canceled'::text]))),
    CONSTRAINT games_version_check CHECK ((version > 0)),
    CONSTRAINT games_white_rating_check CHECK ((white_rating >= 0))
);
CREATE TABLE shasti_snapshot.idle_presence (
    player_id uuid NOT NULL,
    until_at timestamp with time zone NOT NULL
);
CREATE TABLE shasti_snapshot.invitations (
    lo uuid NOT NULL,
    hi uuid NOT NULL,
    sender uuid NOT NULL,
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    expires_at timestamp with time zone DEFAULT (clock_timestamp() + '00:01:00'::interval) NOT NULL,
    turn_seconds integer DEFAULT 20 NOT NULL,
    CONSTRAINT invitations_check CHECK (((sender = lo) OR (sender = hi))),
    CONSTRAINT invitations_turn_seconds_check CHECK ((turn_seconds = ANY (ARRAY[10, 20])))
);
CREATE TABLE shasti_snapshot.online_samples (
    sampled_at timestamp with time zone NOT NULL,
    online integer NOT NULL,
    queued integer NOT NULL,
    active integer NOT NULL,
    CONSTRAINT online_samples_active_check CHECK ((active >= 0)),
    CONSTRAINT online_samples_check CHECK (((queued >= 0) AND (queued <= online))),
    CONSTRAINT online_samples_online_check CHECK ((online >= 0))
);
CREATE TABLE shasti_snapshot.outbox (
    id bigint NOT NULL,
    player_id uuid NOT NULL,
    payload jsonb NOT NULL,
    available_at timestamp with time zone DEFAULT now() NOT NULL,
    watch_id uuid
);
ALTER TABLE shasti_snapshot.outbox ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME shasti_snapshot.outbox_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);
CREATE TABLE shasti_snapshot.player_reports (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    reporter_id uuid NOT NULL,
    target_id uuid NOT NULL,
    target_name text NOT NULL,
    game_id uuid,
    reason text NOT NULL,
    comment text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    status text DEFAULT 'open'::text NOT NULL,
    CONSTRAINT player_reports_check CHECK ((reporter_id <> target_id)),
    CONSTRAINT player_reports_check1 CHECK (((reason <> 'other'::text) OR (length(TRIM(BOTH FROM comment)) > 0))),
    CONSTRAINT player_reports_comment_check CHECK ((char_length(comment) <= 500)),
    CONSTRAINT player_reports_reason_check CHECK ((reason = ANY (ARRAY['abuse'::text, 'inappropriate_name'::text, 'cheating'::text, 'spam'::text, 'other'::text]))),
    CONSTRAINT player_reports_status_check CHECK ((status = ANY (ARRAY['open'::text, 'resolved'::text, 'dismissed'::text])))
);
CREATE TABLE shasti_snapshot.players (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    name text NOT NULL,
    email text,
    is_bot boolean DEFAULT false NOT NULL,
    rating integer DEFAULT 1000 NOT NULL,
    wins integer DEFAULT 0 NOT NULL,
    losses integer DEFAULT 0 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    needs_name boolean DEFAULT false NOT NULL,
    CONSTRAINT players_check CHECK (((NOT is_bot) OR (email IS NULL))),
    CONSTRAINT players_email_check CHECK (((email = lower(email)) AND ((length(email) >= 3) AND (length(email) <= 254)))),
    CONSTRAINT players_losses_check CHECK ((losses >= 0)),
    CONSTRAINT players_name_check CHECK (((char_length(name) >= 3) AND (char_length(name) <= 24))),
    CONSTRAINT players_rating_check CHECK ((rating >= 0)),
    CONSTRAINT players_wins_check CHECK ((wins >= 0))
);
CREATE TABLE shasti_snapshot.privacy (
    player_id uuid NOT NULL,
    live text NOT NULL,
    history text NOT NULL,
    CONSTRAINT privacy_history_check CHECK ((history = ANY (ARRAY['friends'::text, 'all'::text, 'nobody'::text]))),
    CONSTRAINT privacy_live_check CHECK ((live = ANY (ARRAY['friends'::text, 'all'::text, 'nobody'::text])))
);
CREATE TABLE shasti_snapshot.push_devices (
    session_hash bytea NOT NULL,
    token text NOT NULL,
    CONSTRAINT push_devices_token_check CHECK (((length(token) >= 20) AND (length(token) <= 2048)))
);
CREATE TABLE shasti_snapshot.push_jobs (
    invite_id uuid NOT NULL,
    session_hash bytea NOT NULL,
    available_at timestamp with time zone DEFAULT now() NOT NULL
);
CREATE TABLE shasti_snapshot.receipts (
    player_id uuid NOT NULL,
    key text NOT NULL,
    digest bytea NOT NULL,
    response jsonb,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT receipts_digest_check CHECK ((octet_length(digest) = 32)),
    CONSTRAINT receipts_key_check CHECK (((length(key) >= 16) AND (length(key) <= 64)))
);
CREATE TABLE shasti_snapshot.search_outcomes (
    id bigint NOT NULL,
    ended_at timestamp with time zone NOT NULL,
    wait_ms bigint NOT NULL,
    rated boolean NOT NULL,
    outcome text NOT NULL,
    CONSTRAINT search_outcomes_outcome_check CHECK ((outcome = ANY (ARRAY['human'::text, 'bot'::text, 'cancel'::text, 'expired'::text]))),
    CONSTRAINT search_outcomes_wait_ms_check CHECK ((wait_ms >= 0))
);
ALTER TABLE shasti_snapshot.search_outcomes ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME shasti_snapshot.search_outcomes_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);
CREATE TABLE shasti_snapshot.seats (
    player_id uuid NOT NULL,
    game_id uuid,
    rated boolean DEFAULT false NOT NULL,
    entered_at timestamp with time zone DEFAULT now() NOT NULL,
    bot_after timestamp with time zone,
    online_until timestamp with time zone NOT NULL,
    ready boolean DEFAULT false NOT NULL,
    last_emotion timestamp with time zone,
    blitz boolean DEFAULT false NOT NULL,
    formations boolean DEFAULT false NOT NULL,
    formation text,
    CONSTRAINT seats_blitz_unrated CHECK ((NOT (blitz AND rated))),
    CONSTRAINT seats_check CHECK (((game_id IS NULL) = (bot_after IS NOT NULL))),
    CONSTRAINT seats_valid_formation CHECK (((formation IS NULL) OR ((game_id IS NOT NULL) AND (NOT ready) AND (formation = ANY (ARRAY['classic'::text, 'attack'::text, 'fortress'::text])))))
);
CREATE TABLE shasti_snapshot.sessions (
    token_hash bytea NOT NULL,
    player_id uuid NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    CONSTRAINT sessions_token_hash_check CHECK ((octet_length(token_hash) = 32))
);
CREATE TABLE shasti_snapshot.spectators (
    viewer uuid NOT NULL,
    owner_id uuid NOT NULL,
    game_id uuid NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    CONSTRAINT spectators_check CHECK ((viewer <> owner_id))
);
ALTER TABLE ONLY shasti_snapshot.blocks
    ADD CONSTRAINT blocks_pkey PRIMARY KEY (actor, target);
ALTER TABLE ONLY shasti_snapshot.email_codes
    ADD CONSTRAINT email_codes_challenge_hash_key UNIQUE (challenge_hash);
ALTER TABLE ONLY shasti_snapshot.email_codes
    ADD CONSTRAINT email_codes_pkey PRIMARY KEY (email);
ALTER TABLE ONLY shasti_snapshot.friendships
    ADD CONSTRAINT friendships_pkey PRIMARY KEY (lo, hi);
ALTER TABLE ONLY shasti_snapshot.game_steps
    ADD CONSTRAINT game_steps_pkey PRIMARY KEY (game_id, version);
ALTER TABLE ONLY shasti_snapshot.games
    ADD CONSTRAINT games_pkey PRIMARY KEY (id);
ALTER TABLE ONLY shasti_snapshot.idle_presence
    ADD CONSTRAINT idle_presence_pkey PRIMARY KEY (player_id);
ALTER TABLE ONLY shasti_snapshot.invitations
    ADD CONSTRAINT invitations_id_key UNIQUE (id);
ALTER TABLE ONLY shasti_snapshot.invitations
    ADD CONSTRAINT invitations_pkey PRIMARY KEY (lo, hi);
ALTER TABLE ONLY shasti_snapshot.online_samples
    ADD CONSTRAINT online_samples_pkey PRIMARY KEY (sampled_at);
ALTER TABLE ONLY shasti_snapshot.outbox
    ADD CONSTRAINT outbox_pkey PRIMARY KEY (id);
ALTER TABLE ONLY shasti_snapshot.player_reports
    ADD CONSTRAINT player_reports_pkey PRIMARY KEY (id);
ALTER TABLE ONLY shasti_snapshot.players
    ADD CONSTRAINT players_email_key UNIQUE (email);
ALTER TABLE ONLY shasti_snapshot.players
    ADD CONSTRAINT players_pkey PRIMARY KEY (id);
ALTER TABLE ONLY shasti_snapshot.privacy
    ADD CONSTRAINT privacy_pkey PRIMARY KEY (player_id);
ALTER TABLE ONLY shasti_snapshot.push_devices
    ADD CONSTRAINT push_devices_pkey PRIMARY KEY (session_hash);
ALTER TABLE ONLY shasti_snapshot.push_devices
    ADD CONSTRAINT push_devices_token_key UNIQUE (token);
ALTER TABLE ONLY shasti_snapshot.push_jobs
    ADD CONSTRAINT push_jobs_pkey PRIMARY KEY (invite_id, session_hash);
ALTER TABLE ONLY shasti_snapshot.receipts
    ADD CONSTRAINT receipts_pkey PRIMARY KEY (player_id, key);
ALTER TABLE ONLY shasti_snapshot.search_outcomes
    ADD CONSTRAINT search_outcomes_pkey PRIMARY KEY (id);
ALTER TABLE ONLY shasti_snapshot.seats
    ADD CONSTRAINT seats_pkey PRIMARY KEY (player_id);
ALTER TABLE ONLY shasti_snapshot.sessions
    ADD CONSTRAINT sessions_pkey PRIMARY KEY (token_hash);
ALTER TABLE ONLY shasti_snapshot.spectators
    ADD CONSTRAINT spectators_pkey PRIMARY KEY (viewer);
CREATE INDEX black_history ON shasti_snapshot.games USING btree (black_id, finished_at DESC, id DESC) WHERE (status = 'finished'::text);
CREATE INDEX blocks_reverse ON shasti_snapshot.blocks USING btree (target, actor);
CREATE INDEX device_jobs ON shasti_snapshot.push_jobs USING btree (session_hash);
CREATE INDEX directory_prefix ON shasti_snapshot.players USING btree (lower(name) text_pattern_ops) WHERE ((email IS NOT NULL) AND (NOT needs_name));
CREATE INDEX email_codes_expiry ON shasti_snapshot.email_codes USING btree (expires_at);
CREATE INDEX free_bots ON shasti_snapshot.players USING btree (rating) WHERE is_bot;
CREATE INDEX friend_reverse ON shasti_snapshot.friendships USING btree (hi, lo);
CREATE INDEX invitation_expiry ON shasti_snapshot.invitations USING btree (expires_at);
CREATE INDEX occupants ON shasti_snapshot.seats USING btree (game_id);
CREATE INDEX pending_events ON shasti_snapshot.outbox USING btree (available_at, id);
CREATE UNIQUE INDEX players_name_unique ON shasti_snapshot.players USING btree (lower(name));
CREATE INDEX presence_timeout ON shasti_snapshot.seats USING btree (online_until);
CREATE INDEX push_due ON shasti_snapshot.push_jobs USING btree (available_at);
CREATE INDEX queue_fifo ON shasti_snapshot.seats USING btree (entered_at, player_id) WHERE (game_id IS NULL);
CREATE INDEX receipt_expiry ON shasti_snapshot.receipts USING btree (created_at);
CREATE INDEX report_age ON shasti_snapshot.player_reports USING btree (created_at);
CREATE INDEX report_budget ON shasti_snapshot.player_reports USING btree (reporter_id, created_at);
CREATE UNIQUE INDEX report_open ON shasti_snapshot.player_reports USING btree (reporter_id, target_id, reason, game_id) NULLS NOT DISTINCT WHERE (status = 'open'::text);
CREATE INDEX report_subject ON shasti_snapshot.player_reports USING btree (target_id);
CREATE UNIQUE INDEX room_codes ON shasti_snapshot.games USING btree (code) WHERE (status = 'waiting'::text);
CREATE INDEX scheduled ON shasti_snapshot.games USING btree (next_at) WHERE (status = 'active'::text);
CREATE INDEX search_by_time ON shasti_snapshot.search_outcomes USING btree (ended_at);
CREATE INDEX sessions_expiry ON shasti_snapshot.sessions USING btree (expires_at);
CREATE INDEX sessions_player ON shasti_snapshot.sessions USING btree (player_id);
CREATE INDEX viewers ON shasti_snapshot.spectators USING btree (game_id, expires_at);
CREATE INDEX white_history ON shasti_snapshot.games USING btree (white_id, finished_at DESC, id DESC) WHERE (status = 'finished'::text);
CREATE TRIGGER immutable_game_steps BEFORE DELETE OR UPDATE ON shasti_snapshot.game_steps FOR EACH ROW EXECUTE FUNCTION shasti_snapshot.protect_replay();
ALTER TABLE ONLY shasti_snapshot.blocks
    ADD CONSTRAINT blocks_actor_fkey FOREIGN KEY (actor) REFERENCES shasti_snapshot.players(id);
ALTER TABLE ONLY shasti_snapshot.blocks
    ADD CONSTRAINT blocks_target_fkey FOREIGN KEY (target) REFERENCES shasti_snapshot.players(id);
ALTER TABLE ONLY shasti_snapshot.friendships
    ADD CONSTRAINT friendships_hi_fkey FOREIGN KEY (hi) REFERENCES shasti_snapshot.players(id);
ALTER TABLE ONLY shasti_snapshot.friendships
    ADD CONSTRAINT friendships_lo_fkey FOREIGN KEY (lo) REFERENCES shasti_snapshot.players(id);
ALTER TABLE ONLY shasti_snapshot.game_steps
    ADD CONSTRAINT game_steps_game_id_fkey FOREIGN KEY (game_id) REFERENCES shasti_snapshot.games(id);
ALTER TABLE ONLY shasti_snapshot.games
    ADD CONSTRAINT games_black_id_fkey FOREIGN KEY (black_id) REFERENCES shasti_snapshot.players(id);
ALTER TABLE ONLY shasti_snapshot.games
    ADD CONSTRAINT games_white_id_fkey FOREIGN KEY (white_id) REFERENCES shasti_snapshot.players(id);
ALTER TABLE ONLY shasti_snapshot.idle_presence
    ADD CONSTRAINT idle_presence_player_id_fkey FOREIGN KEY (player_id) REFERENCES shasti_snapshot.players(id);
ALTER TABLE ONLY shasti_snapshot.invitations
    ADD CONSTRAINT invitations_lo_hi_fkey FOREIGN KEY (lo, hi) REFERENCES shasti_snapshot.friendships(lo, hi) ON DELETE CASCADE;
ALTER TABLE ONLY shasti_snapshot.outbox
    ADD CONSTRAINT outbox_player_id_fkey FOREIGN KEY (player_id) REFERENCES shasti_snapshot.players(id);
ALTER TABLE ONLY shasti_snapshot.outbox
    ADD CONSTRAINT outbox_watch_id_fkey FOREIGN KEY (watch_id) REFERENCES shasti_snapshot.games(id);
ALTER TABLE ONLY shasti_snapshot.player_reports
    ADD CONSTRAINT player_reports_game_id_fkey FOREIGN KEY (game_id) REFERENCES shasti_snapshot.games(id);
ALTER TABLE ONLY shasti_snapshot.player_reports
    ADD CONSTRAINT player_reports_reporter_id_fkey FOREIGN KEY (reporter_id) REFERENCES shasti_snapshot.players(id) ON DELETE CASCADE;
ALTER TABLE ONLY shasti_snapshot.player_reports
    ADD CONSTRAINT player_reports_target_id_fkey FOREIGN KEY (target_id) REFERENCES shasti_snapshot.players(id) ON DELETE CASCADE;
ALTER TABLE ONLY shasti_snapshot.privacy
    ADD CONSTRAINT privacy_player_id_fkey FOREIGN KEY (player_id) REFERENCES shasti_snapshot.players(id);
ALTER TABLE ONLY shasti_snapshot.push_devices
    ADD CONSTRAINT push_devices_session_hash_fkey FOREIGN KEY (session_hash) REFERENCES shasti_snapshot.sessions(token_hash) ON DELETE CASCADE;
ALTER TABLE ONLY shasti_snapshot.push_jobs
    ADD CONSTRAINT push_jobs_invite_id_fkey FOREIGN KEY (invite_id) REFERENCES shasti_snapshot.invitations(id) ON DELETE CASCADE;
ALTER TABLE ONLY shasti_snapshot.push_jobs
    ADD CONSTRAINT push_jobs_session_hash_fkey FOREIGN KEY (session_hash) REFERENCES shasti_snapshot.push_devices(session_hash) ON DELETE CASCADE;
ALTER TABLE ONLY shasti_snapshot.receipts
    ADD CONSTRAINT receipts_player_id_fkey FOREIGN KEY (player_id) REFERENCES shasti_snapshot.players(id);
ALTER TABLE ONLY shasti_snapshot.seats
    ADD CONSTRAINT seats_game_id_fkey FOREIGN KEY (game_id) REFERENCES shasti_snapshot.games(id);
ALTER TABLE ONLY shasti_snapshot.seats
    ADD CONSTRAINT seats_player_id_fkey FOREIGN KEY (player_id) REFERENCES shasti_snapshot.players(id);
ALTER TABLE ONLY shasti_snapshot.sessions
    ADD CONSTRAINT sessions_player_id_fkey FOREIGN KEY (player_id) REFERENCES shasti_snapshot.players(id) ON DELETE CASCADE;
ALTER TABLE ONLY shasti_snapshot.spectators
    ADD CONSTRAINT spectators_game_id_fkey FOREIGN KEY (game_id) REFERENCES shasti_snapshot.games(id);
ALTER TABLE ONLY shasti_snapshot.spectators
    ADD CONSTRAINT spectators_owner_id_fkey FOREIGN KEY (owner_id) REFERENCES shasti_snapshot.players(id);
ALTER TABLE ONLY shasti_snapshot.spectators
    ADD CONSTRAINT spectators_viewer_fkey FOREIGN KEY (viewer) REFERENCES shasti_snapshot.players(id);
