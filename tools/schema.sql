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
CREATE FUNCTION shasti_snapshot.protect_replay() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    RAISE EXCEPTION 'game history is immutable';
END
$$;
SET default_tablespace = '';
SET default_table_access_method = heap;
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
    white_id uuid NOT NULL,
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
    CONSTRAINT games_black_rating_check CHECK ((black_rating >= 0)),
    CONSTRAINT games_check CHECK ((white_id <> black_id)),
    CONSTRAINT games_check1 CHECK (((status = ANY (ARRAY['active'::text, 'finished'::text])) = ("position" IS NOT NULL))),
    CONSTRAINT games_check2 CHECK ((("position" IS NULL) OR ((black_id IS NOT NULL) AND (started_at IS NOT NULL)))),
    CONSTRAINT games_check3 CHECK (((status = 'active'::text) = (next_at IS NOT NULL))),
    CONSTRAINT games_check4 CHECK (((status = 'finished'::text) = (finished_at IS NOT NULL))),
    CONSTRAINT games_code_check CHECK ((code ~ '^[0-9]{8}$'::text)),
    CONSTRAINT games_status_check CHECK ((status = ANY (ARRAY['waiting'::text, 'active'::text, 'finished'::text, 'canceled'::text]))),
    CONSTRAINT games_version_check CHECK ((version > 0)),
    CONSTRAINT games_white_rating_check CHECK ((white_rating >= 0))
);
CREATE TABLE shasti_snapshot.outbox (
    id bigint NOT NULL,
    player_id uuid NOT NULL,
    payload jsonb NOT NULL,
    available_at timestamp with time zone DEFAULT now() NOT NULL
);
ALTER TABLE shasti_snapshot.outbox ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME shasti_snapshot.outbox_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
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
    CONSTRAINT players_check CHECK (((NOT is_bot) OR (email IS NULL))),
    CONSTRAINT players_email_check CHECK (((email = lower(email)) AND ((length(email) >= 3) AND (length(email) <= 254)))),
    CONSTRAINT players_losses_check CHECK ((losses >= 0)),
    CONSTRAINT players_name_check CHECK (((char_length(name) >= 3) AND (char_length(name) <= 24))),
    CONSTRAINT players_rating_check CHECK ((rating >= 0)),
    CONSTRAINT players_wins_check CHECK ((wins >= 0))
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
CREATE TABLE shasti_snapshot.seats (
    player_id uuid NOT NULL,
    game_id uuid,
    rated boolean DEFAULT false NOT NULL,
    entered_at timestamp with time zone DEFAULT now() NOT NULL,
    bot_after timestamp with time zone,
    online_until timestamp with time zone NOT NULL,
    ready boolean DEFAULT false NOT NULL,
    last_emotion timestamp with time zone,
    CONSTRAINT seats_check CHECK (((game_id IS NULL) = (bot_after IS NOT NULL)))
);
CREATE TABLE shasti_snapshot.sessions (
    token_hash bytea NOT NULL,
    player_id uuid NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    CONSTRAINT sessions_token_hash_check CHECK ((octet_length(token_hash) = 32))
);
ALTER TABLE ONLY shasti_snapshot.email_codes
    ADD CONSTRAINT email_codes_challenge_hash_key UNIQUE (challenge_hash);
ALTER TABLE ONLY shasti_snapshot.email_codes
    ADD CONSTRAINT email_codes_pkey PRIMARY KEY (email);
ALTER TABLE ONLY shasti_snapshot.game_steps
    ADD CONSTRAINT game_steps_pkey PRIMARY KEY (game_id, version);
ALTER TABLE ONLY shasti_snapshot.games
    ADD CONSTRAINT games_pkey PRIMARY KEY (id);
ALTER TABLE ONLY shasti_snapshot.outbox
    ADD CONSTRAINT outbox_pkey PRIMARY KEY (id);
ALTER TABLE ONLY shasti_snapshot.players
    ADD CONSTRAINT players_email_key UNIQUE (email);
ALTER TABLE ONLY shasti_snapshot.players
    ADD CONSTRAINT players_pkey PRIMARY KEY (id);
ALTER TABLE ONLY shasti_snapshot.receipts
    ADD CONSTRAINT receipts_pkey PRIMARY KEY (player_id, key);
ALTER TABLE ONLY shasti_snapshot.seats
    ADD CONSTRAINT seats_pkey PRIMARY KEY (player_id);
ALTER TABLE ONLY shasti_snapshot.sessions
    ADD CONSTRAINT sessions_pkey PRIMARY KEY (token_hash);
CREATE INDEX black_history ON shasti_snapshot.games USING btree (black_id, finished_at DESC, id DESC) WHERE (status = 'finished'::text);
CREATE INDEX email_codes_expiry ON shasti_snapshot.email_codes USING btree (expires_at);
CREATE INDEX free_bots ON shasti_snapshot.players USING btree (rating) WHERE is_bot;
CREATE INDEX occupants ON shasti_snapshot.seats USING btree (game_id);
CREATE INDEX pending_events ON shasti_snapshot.outbox USING btree (available_at, id);
CREATE UNIQUE INDEX players_name_unique ON shasti_snapshot.players USING btree (lower(name));
CREATE INDEX presence_timeout ON shasti_snapshot.seats USING btree (online_until);
CREATE INDEX queue_fifo ON shasti_snapshot.seats USING btree (entered_at, player_id) WHERE (game_id IS NULL);
CREATE INDEX receipt_expiry ON shasti_snapshot.receipts USING btree (created_at);
CREATE UNIQUE INDEX room_codes ON shasti_snapshot.games USING btree (code) WHERE (status = 'waiting'::text);
CREATE INDEX scheduled ON shasti_snapshot.games USING btree (next_at) WHERE (status = 'active'::text);
CREATE INDEX sessions_expiry ON shasti_snapshot.sessions USING btree (expires_at);
CREATE INDEX sessions_player ON shasti_snapshot.sessions USING btree (player_id);
CREATE INDEX white_history ON shasti_snapshot.games USING btree (white_id, finished_at DESC, id DESC) WHERE (status = 'finished'::text);
CREATE TRIGGER immutable_game_steps BEFORE DELETE OR UPDATE ON shasti_snapshot.game_steps FOR EACH ROW EXECUTE FUNCTION shasti_snapshot.protect_replay();
ALTER TABLE ONLY shasti_snapshot.game_steps
    ADD CONSTRAINT game_steps_game_id_fkey FOREIGN KEY (game_id) REFERENCES shasti_snapshot.games(id);
ALTER TABLE ONLY shasti_snapshot.games
    ADD CONSTRAINT games_black_id_fkey FOREIGN KEY (black_id) REFERENCES shasti_snapshot.players(id);
ALTER TABLE ONLY shasti_snapshot.games
    ADD CONSTRAINT games_white_id_fkey FOREIGN KEY (white_id) REFERENCES shasti_snapshot.players(id);
ALTER TABLE ONLY shasti_snapshot.outbox
    ADD CONSTRAINT outbox_player_id_fkey FOREIGN KEY (player_id) REFERENCES shasti_snapshot.players(id);
ALTER TABLE ONLY shasti_snapshot.receipts
    ADD CONSTRAINT receipts_player_id_fkey FOREIGN KEY (player_id) REFERENCES shasti_snapshot.players(id);
ALTER TABLE ONLY shasti_snapshot.seats
    ADD CONSTRAINT seats_game_id_fkey FOREIGN KEY (game_id) REFERENCES shasti_snapshot.games(id);
ALTER TABLE ONLY shasti_snapshot.seats
    ADD CONSTRAINT seats_player_id_fkey FOREIGN KEY (player_id) REFERENCES shasti_snapshot.players(id);
ALTER TABLE ONLY shasti_snapshot.sessions
    ADD CONSTRAINT sessions_player_id_fkey FOREIGN KEY (player_id) REFERENCES shasti_snapshot.players(id) ON DELETE CASCADE;
