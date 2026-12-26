CREATE TABLE online_samples (
    sampled_at timestamptz PRIMARY KEY,
    online integer NOT NULL CHECK (online >= 0),
    queued integer NOT NULL CHECK (queued >= 0 AND queued <= online),
    active integer NOT NULL CHECK (active >= 0)
);

CREATE TABLE search_outcomes (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    ended_at timestamptz NOT NULL,
    wait_ms bigint NOT NULL CHECK (wait_ms >= 0),
    rated boolean NOT NULL,
    outcome text NOT NULL CHECK (outcome IN ('human','bot','cancel','expired'))
);
CREATE INDEX search_by_time ON search_outcomes (ended_at);
