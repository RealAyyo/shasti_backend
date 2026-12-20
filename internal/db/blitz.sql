ALTER TABLE seats
    ADD COLUMN blitz boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT seats_blitz_unrated CHECK (NOT (blitz AND rated));
