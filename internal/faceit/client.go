package faceit

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"ratingenjoyer/internal/app"
	"ratingenjoyer/internal/domain"
)

const BaseURL = "https://open.faceit.com/data/v4"

type Client struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

func New(baseURL, apiKey string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		http: &http.Client{
			Timeout:       8 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (c *Client) get(ctx context.Context, path string, query url.Values, output any) error {
	endpoint := c.baseURL + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+c.apiKey)
	request.Header.Set("Accept", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return fmt.Errorf("%w: %w", app.ErrUnavailable, err)
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
		if err := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(output); err != nil {
			return fmt.Errorf("%w: decode response: %v", app.ErrUnavailable, err)
		}
		return nil
	case http.StatusNotFound:
		return app.ErrNotFound
	case http.StatusTooManyRequests:
		return app.ErrBusy
	default:
		return fmt.Errorf("%w: HTTP %d", app.ErrUnavailable, response.StatusCode)
	}
}

func (c *Client) Player(ctx context.Context, nickname string) (domain.Player, error) {
	var result struct {
		ID       string `json:"player_id"`
		Nickname string `json:"nickname"`
		Avatar   string `json:"avatar"`
		Games    map[string]struct {
			Elo        *int `json:"faceit_elo"`
			SkillLevel int  `json:"skill_level"`
		} `json:"games"`
	}
	if err := c.get(ctx, "/players", url.Values{"nickname": {nickname}}, &result); err != nil {
		return domain.Player{}, err
	}
	game, ok := result.Games["cs2"]
	if !ok || result.ID == "" || result.Nickname == "" {
		return domain.Player{}, app.ErrNotFound
	}
	player := domain.Player{ID: result.ID, Nickname: result.Nickname, Avatar: result.Avatar, Elo: game.Elo}
	if game.SkillLevel >= 1 && game.SkillLevel <= 10 {
		player.SkillLevel = &game.SkillLevel
	}
	return player, nil
}

func (c *Client) History(ctx context.Context, id string) ([]domain.Match, error) {
	now := time.Now().Unix()
	var matches []domain.Match
	seen := make(map[string]bool)
	for offset := 0; offset <= 1000 && len(matches) < domain.HistoryLimit; offset += 100 {
		var page struct {
			Items []struct {
				ID         string `json:"match_id"`
				BestOf     int    `json:"best_of"`
				Game       string `json:"game"`
				Status     string `json:"status"`
				FinishedAt int64  `json:"finished_at"`
				Teams      map[string]struct {
					ID   string `json:"faction_id"`
					Name string `json:"name"`
				} `json:"teams"`
				Results struct {
					Winner string          `json:"winner"`
					Score  map[string]*int `json:"score"`
				} `json:"results"`
			} `json:"items"`
		}
		query := url.Values{"from": {"0"}, "to": {strconv.FormatInt(now, 10)}, "game": {"cs2"}, "offset": {strconv.Itoa(offset)}, "limit": {"100"}}
		if err := c.get(ctx, "/players/"+url.PathEscape(id)+"/history", query, &page); err != nil {
			return nil, err
		}
		for _, item := range page.Items {
			if item.ID == "" || seen[item.ID] || item.FinishedAt <= 0 || (item.Game != "" && item.Game != "cs2") ||
				(item.Status != "" && !strings.EqualFold(item.Status, "finished")) {
				continue
			}
			match := domain.Match{ID: item.ID, BestOf: item.BestOf, FinishedAt: time.Unix(item.FinishedAt, 0).UTC()}
			for _, side := range []string{"faction1", "faction2"} {
				team, ok := item.Teams[side]
				if !ok {
					continue
				}
				if team.ID == "" {
					team.ID = side
				}
				if item.Results.Winner == side {
					match.WinnerID = team.ID
				}
				match.Teams = append(match.Teams, domain.Team{ID: team.ID, Name: team.Name, Score: item.Results.Score[side]})
			}
			seen[item.ID] = true
			matches = append(matches, match)
		}
		if len(page.Items) < 100 {
			break
		}
	}
	domain.SortMatches(matches)
	return matches[:min(len(matches), domain.HistoryLimit)], nil
}

type fields map[string]json.RawMessage

func (f fields) text(keys ...string) string {
	for _, key := range keys {
		if value := fieldText(f[key]); value != "" {
			return value
		}
	}
	return ""
}

func fieldText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	if raw[0] != '"' {
		return strings.TrimSpace(string(raw))
	}
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return ""
	}
	return strings.TrimSpace(value)
}

func (f fields) integer(keys ...string) *int {
	value, err := strconv.Atoi(f.text(keys...))
	if err != nil {
		return nil
	}
	return &value
}

func (f fields) decimal(keys ...string) *float64 {
	value, err := strconv.ParseFloat(f.text(keys...), 64)
	if err != nil || value != value || value > 1e9 || value < 0 {
		return nil
	}
	return &value
}

func stats(f fields, rounds *int) domain.Stats {
	if rounds == nil {
		rounds = f.integer("Rounds")
	}
	var won *bool
	switch f.text("Result") {
	case "1":
		won = new(true)
	case "0":
		won = new(false)
	}
	return domain.Stats{
		Won: won, Kills: f.integer("Kills"), Deaths: f.integer("Deaths"), Assists: f.integer("Assists"),
		Rounds: rounds, ADR: f.decimal("ADR"),
		Double: f.integer("Double Kills"), Triple: f.integer("Triple Kills"),
		Quadro: f.integer("Quadro Kills", "Quadruple Kills"), Penta: f.integer("Penta Kills"),
	}
}

func (c *Client) PlayerMaps(ctx context.Context, id string, matches []domain.Match) (map[string][]domain.Map, error) {
	result := make(map[string][]domain.Map)
	if len(matches) == 0 {
		return result, nil
	}
	wanted := make(map[string]bool, len(matches))
	for _, match := range matches {
		wanted[match.ID] = true
	}
	seen := make(map[string]map[int]bool)
	for offset := 0; offset <= 200; offset += 100 {
		var page struct {
			Items []struct {
				Stats fields `json:"stats"`
			} `json:"items"`
		}
		query := url.Values{
			"from":   {strconv.FormatInt(matches[len(matches)-1].FinishedAt.Add(-time.Second).UnixMilli(), 10)},
			"to":     {strconv.FormatInt(matches[0].FinishedAt.Add(time.Second).UnixMilli(), 10)},
			"offset": {strconv.Itoa(offset)}, "limit": {"100"},
		}
		if err := c.get(ctx, "/players/"+url.PathEscape(id)+"/games/cs2/stats", query, &page); err != nil {
			return nil, err
		}
		for _, item := range page.Items {
			f := item.Stats
			matchID, name := f.text("Match Id", "Match ID"), f.text("Map")
			if !wanted[matchID] || name == "" {
				continue
			}
			number := 1
			if published := f.integer("Match Round"); published != nil && *published > 0 {
				number = *published
			}
			if seen[matchID] == nil {
				seen[matchID] = make(map[int]bool)
			}
			if seen[matchID][number] {
				continue
			}
			seen[matchID][number] = true
			result[matchID] = append(result[matchID], domain.Map{
				Number: number, Name: name,
				Participants: []domain.Participant{{Player: domain.Player{ID: id}, Stats: stats(f, nil)}},
			})
		}
		if len(page.Items) < 100 {
			break
		}
	}
	return result, nil
}

func (c *Client) MatchMaps(ctx context.Context, id string) ([]domain.Map, error) {
	var response struct {
		Maps []struct {
			Number json.RawMessage `json:"match_round"`
			Stats  fields          `json:"round_stats"`
			Teams  []struct {
				ID      string `json:"team_id"`
				Stats   fields `json:"team_stats"`
				Players []struct {
					ID       string `json:"player_id"`
					Nickname string `json:"nickname"`
					Stats    fields `json:"player_stats"`
				} `json:"players"`
			} `json:"teams"`
		} `json:"rounds"`
	}
	if err := c.get(ctx, "/matches/"+url.PathEscape(id)+"/stats", nil, &response); err != nil {
		return nil, err
	}
	result := make([]domain.Map, 0, len(response.Maps))
	for i, item := range response.Maps {
		number, err := strconv.Atoi(fieldText(item.Number))
		if err != nil || number <= 0 {
			number = i + 1
		}
		m := domain.Map{Number: number, Name: item.Stats.text("Map"), WinnerID: item.Stats.text("Winner")}
		for _, team := range item.Teams {
			if team.ID == "" {
				continue
			}
			m.Teams = append(m.Teams, domain.Team{ID: team.ID, Name: team.Stats.text("Team"), Score: team.Stats.integer("Final Score", "Score")})
			for _, player := range team.Players {
				if player.ID != "" {
					m.Participants = append(m.Participants, domain.Participant{
						Player: domain.Player{ID: player.ID, Nickname: player.Nickname},
						TeamID: team.ID, Stats: stats(player.Stats, item.Stats.integer("Rounds")),
					})
				}
			}
		}
		if m.Name != "" && len(m.Teams) == 2 && len(m.Participants) > 0 {
			result = append(result, m)
		}
	}
	return result, nil
}
