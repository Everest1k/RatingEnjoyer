package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"ratingenjoyer/internal/app"
	"ratingenjoyer/internal/domain"
)

type Store struct{ DB *sql.DB }

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return app.ErrNotFound
	}
	return err
}

func scanJob(row *sql.Row) (app.Job, error) {
	var job app.Job
	err := row.Scan(&job.ID, &job.Nickname, &job.State, &job.PlayerID, &job.Message)
	return job, notFound(err)
}

func (s *Store) Enqueue(ctx context.Context, nickname string) (app.Job, error) {
	return scanJob(s.DB.QueryRowContext(ctx, `
		INSERT INTO import_jobs (nickname, nickname_key, state)
		VALUES ($1, $2, 'queued')
		ON CONFLICT (nickname_key) WHERE state IN ('queued','running')
		DO UPDATE SET nickname_key=EXCLUDED.nickname_key
		RETURNING id, nickname, state, COALESCE(player_id,''), message`, nickname, strings.ToLower(nickname)))
}

func (s *Store) Job(ctx context.Context, id int64) (app.Job, error) {
	return scanJob(s.DB.QueryRowContext(ctx, `SELECT j.id, j.nickname, j.state,
		COALESCE(j.player_id, (SELECT p.id FROM players p WHERE lower(p.nickname)=j.nickname_key
			AND p.updated_at IS NOT NULL ORDER BY p.updated_at DESC LIMIT 1), ''), j.message
		FROM import_jobs j WHERE j.id=$1`, id))
}

func (s *Store) Claim(ctx context.Context) (app.Job, error) {
	return scanJob(s.DB.QueryRowContext(ctx, `UPDATE import_jobs SET state='running'
		WHERE id=(SELECT id FROM import_jobs WHERE state='queued' ORDER BY id FOR UPDATE SKIP LOCKED LIMIT 1)
		RETURNING id, nickname, state, COALESCE(player_id,''), message`))
}

func (s *Store) Requeue(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE import_jobs SET state='queued' WHERE state='running'")
	return err
}

func (s *Store) Fail(ctx context.Context, job app.Job, message string) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE import_jobs SET state='failed', message=$2 WHERE id=$1", job.ID, message)
	return err
}

func (s *Store) Complete(ctx context.Context, job app.Job, profile domain.Profile) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO players (id, nickname, avatar, elo, skill_level, updated_at) VALUES ($1,$2,$3,$4,$5,$6)
		ON CONFLICT (id) DO UPDATE SET nickname=EXCLUDED.nickname, avatar=EXCLUDED.avatar,
		elo=EXCLUDED.elo, skill_level=EXCLUDED.skill_level, updated_at=EXCLUDED.updated_at`,
		profile.ID, profile.Nickname, profile.Avatar, profile.Elo, profile.SkillLevel, profile.UpdatedAt); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM player_history WHERE player_id=$1", profile.ID); err != nil {
		return err
	}
	for index, match := range profile.Matches {
		if err := saveMatch(ctx, tx, match); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO player_history (player_id, match_id, position) VALUES ($1,$2,$3)",
			profile.ID, match.ID, index); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE import_jobs SET state='succeeded', player_id=$2, message='' WHERE id=$1", job.ID, profile.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SaveDetails(ctx context.Context, match domain.Match) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := saveMatch(ctx, tx, match); err != nil {
		return err
	}
	return tx.Commit()
}

func saveMatch(ctx context.Context, tx *sql.Tx, match domain.Match) error {
	teams, err := json.Marshal(match.Teams)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO matches (id, finished_at, teams, winner_id, detailed) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (id) DO UPDATE SET finished_at=EXCLUDED.finished_at,
		teams=COALESCE(NULLIF(EXCLUDED.teams, 'null'), matches.teams),
		winner_id=COALESCE(NULLIF(EXCLUDED.winner_id,''), matches.winner_id),
		detailed=matches.detailed OR EXCLUDED.detailed`, match.ID, match.FinishedAt, teams, match.WinnerID, match.Detailed); err != nil {
		return err
	}
	var detailed bool
	if err := tx.QueryRowContext(ctx, "SELECT detailed FROM matches WHERE id=$1", match.ID).Scan(&detailed); err != nil {
		return err
	}
	if detailed && !match.Detailed {
		return nil
	}
	for _, gameMap := range match.Maps {
		if err := saveMap(ctx, tx, match.ID, gameMap); err != nil {
			return err
		}
	}
	if match.Detailed {
		var numbers []int32
		for _, gameMap := range match.Maps {
			numbers = append(numbers, int32(gameMap.Number))
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM match_maps WHERE match_id=$1 AND NOT (number = ANY($2))", match.ID, numbers); err != nil {
			return err
		}
	}
	return nil
}

func saveMap(ctx context.Context, tx *sql.Tx, matchID string, gameMap domain.Map) error {
	teams, err := json.Marshal(gameMap.Teams)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO match_maps (match_id, number, name, teams, winner_id) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (match_id,number) DO UPDATE SET name=EXCLUDED.name, teams=EXCLUDED.teams, winner_id=EXCLUDED.winner_id`,
		matchID, gameMap.Number, gameMap.Name, teams, gameMap.WinnerID); err != nil {
		return err
	}
	for _, player := range gameMap.Participants {
		if _, err := tx.ExecContext(ctx, `INSERT INTO players (id, nickname) VALUES ($1,$2)
			ON CONFLICT (id) DO UPDATE SET nickname=EXCLUDED.nickname
			WHERE players.updated_at IS NULL AND EXCLUDED.nickname <> ''`, player.ID, player.Nickname); err != nil {
			return err
		}
		stats, err := json.Marshal(player.Stats)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO performances (match_id,map_number,player_id,team_id,stats)
			VALUES ($1,$2,$3,$4,$5) ON CONFLICT (match_id,map_number,player_id)
			DO UPDATE SET team_id=COALESCE(NULLIF(EXCLUDED.team_id,''), performances.team_id),
			stats=performances.stats || jsonb_strip_nulls(EXCLUDED.stats)`, matchID, gameMap.Number, player.ID, player.TeamID, stats); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Profile(ctx context.Context, id string) (domain.Profile, error) {
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return domain.Profile{}, err
	}
	defer tx.Rollback()
	var profile domain.Profile
	err = tx.QueryRowContext(ctx, `SELECT id,nickname,avatar,elo,skill_level,updated_at FROM players
		WHERE id=$1 AND updated_at IS NOT NULL`, id).Scan(&profile.ID, &profile.Nickname, &profile.Avatar,
		&profile.Elo, &profile.SkillLevel, &profile.UpdatedAt)
	if err != nil {
		return domain.Profile{}, notFound(err)
	}
	rows, err := tx.QueryContext(ctx, `SELECT m.id,m.finished_at,m.teams,m.winner_id,m.detailed FROM player_history h
		JOIN matches m ON m.id=h.match_id WHERE h.player_id=$1 ORDER BY h.position`, id)
	if err != nil {
		return domain.Profile{}, err
	}
	for rows.Next() {
		match, err := readMatch(rows)
		if err != nil {
			rows.Close()
			return domain.Profile{}, err
		}
		profile.Matches = append(profile.Matches, match)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return domain.Profile{}, err
	}

	index := make(map[string]int, len(profile.Matches))
	for i, match := range profile.Matches {
		index[match.ID] = i
	}
	details, err := tx.QueryContext(ctx, `
		SELECT mm.match_id, mm.number, mm.name, mm.winner_id, mm.teams, p.team_id, p.stats
		FROM player_history h JOIN match_maps mm USING(match_id)
		LEFT JOIN performances p ON p.match_id=mm.match_id AND p.map_number=mm.number AND p.player_id=h.player_id
		WHERE h.player_id=$1 ORDER BY h.position, mm.number`, id)
	if err != nil {
		return domain.Profile{}, err
	}
	defer details.Close()
	for details.Next() {
		var matchID string
		var gameMap domain.Map
		var teams, stats []byte
		var teamID sql.NullString
		if err := details.Scan(&matchID, &gameMap.Number, &gameMap.Name, &gameMap.WinnerID, &teams, &teamID, &stats); err != nil {
			return domain.Profile{}, err
		}
		if err := json.Unmarshal(teams, &gameMap.Teams); err != nil {
			return domain.Profile{}, err
		}
		if len(stats) > 0 {
			participant := domain.Participant{Player: profile.Player, TeamID: teamID.String}
			if err := json.Unmarshal(stats, &participant.Stats); err != nil {
				return domain.Profile{}, err
			}
			gameMap.Participants = []domain.Participant{participant}
		}
		match := &profile.Matches[index[matchID]]
		match.Maps = append(match.Maps, gameMap)
	}
	if err := details.Err(); err != nil {
		return domain.Profile{}, err
	}
	return profile, tx.Commit()
}

func (s *Store) Match(ctx context.Context, id string) (domain.Match, error) {
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return domain.Match{}, err
	}
	defer tx.Rollback()
	match, err := readMatch(tx.QueryRowContext(ctx, `SELECT id,finished_at,teams,winner_id,detailed FROM matches WHERE id=$1`, id))
	if err != nil {
		return domain.Match{}, notFound(err)
	}
	match.Maps, err = loadMaps(ctx, tx, id)
	if err != nil {
		return domain.Match{}, err
	}
	return match, tx.Commit()
}

type scanner interface{ Scan(...any) error }

func readMatch(row scanner) (domain.Match, error) {
	var match domain.Match
	var teams []byte
	err := row.Scan(&match.ID, &match.FinishedAt, &teams, &match.WinnerID, &match.Detailed)
	if err != nil {
		return domain.Match{}, err
	}
	return match, json.Unmarshal(teams, &match.Teams)
}

func loadMaps(ctx context.Context, db queryer, id string) ([]domain.Map, error) {
	rows, err := db.QueryContext(ctx, `SELECT m.number,m.name,m.teams,m.winner_id,p.id,p.nickname,r.team_id,r.stats
		FROM match_maps m LEFT JOIN performances r ON r.match_id=m.match_id AND r.map_number=m.number
		LEFT JOIN players p ON p.id=r.player_id WHERE m.match_id=$1 ORDER BY m.number,p.nickname,p.id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var maps []domain.Map
	for rows.Next() {
		var number int
		var name, winner string
		var teams, stats []byte
		var playerID, nickname, teamID sql.NullString
		if err := rows.Scan(&number, &name, &teams, &winner, &playerID, &nickname, &teamID, &stats); err != nil {
			return nil, err
		}
		if len(maps) == 0 || maps[len(maps)-1].Number != number {
			gameMap := domain.Map{Number: number, Name: name, WinnerID: winner}
			if err := json.Unmarshal(teams, &gameMap.Teams); err != nil {
				return nil, err
			}
			maps = append(maps, gameMap)
		}
		if playerID.Valid {
			player := domain.Participant{Player: domain.Player{ID: playerID.String, Nickname: nickname.String}, TeamID: teamID.String}
			if err := json.Unmarshal(stats, &player.Stats); err != nil {
				return nil, err
			}
			gameMap := &maps[len(maps)-1]
			gameMap.Participants = append(gameMap.Participants, player)
		}
	}
	return maps, rows.Err()
}
