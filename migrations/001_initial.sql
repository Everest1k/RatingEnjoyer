CREATE TABLE players (
    id text PRIMARY KEY,
    nickname text NOT NULL,
    avatar text NOT NULL DEFAULT '',
    elo integer,
    updated_at timestamptz
);
CREATE INDEX players_nickname ON players (lower(nickname), updated_at DESC);

CREATE TABLE matches (
    id text PRIMARY KEY,
    finished_at timestamptz NOT NULL,
    teams jsonb NOT NULL,
    winner_id text NOT NULL DEFAULT '',
    detailed boolean NOT NULL DEFAULT false
);

CREATE TABLE match_maps (
    match_id text NOT NULL REFERENCES matches(id) ON DELETE CASCADE,
    number integer NOT NULL CHECK (number > 0),
    name text NOT NULL,
    teams jsonb NOT NULL,
    winner_id text NOT NULL DEFAULT '',
    PRIMARY KEY (match_id, number)
);

CREATE TABLE performances (
    match_id text NOT NULL,
    map_number integer NOT NULL,
    player_id text NOT NULL REFERENCES players(id),
    team_id text NOT NULL DEFAULT '',
    stats jsonb NOT NULL,
    PRIMARY KEY (match_id, map_number, player_id),
    FOREIGN KEY (match_id, map_number) REFERENCES match_maps(match_id, number) ON DELETE CASCADE
);

CREATE TABLE player_history (
    player_id text NOT NULL REFERENCES players(id),
    match_id text NOT NULL REFERENCES matches(id),
    position integer NOT NULL CHECK (position BETWEEN 0 AND 49),
    PRIMARY KEY (player_id, match_id),
    UNIQUE (player_id, position)
);

CREATE TABLE import_jobs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    nickname text NOT NULL,
    nickname_key text NOT NULL,
    state text NOT NULL CHECK (state IN ('queued', 'running', 'succeeded', 'failed')),
    player_id text REFERENCES players(id),
    message text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX imports_active ON import_jobs (nickname_key) WHERE state IN ('queued', 'running');
CREATE INDEX imports_pending ON import_jobs (id) WHERE state = 'queued';
