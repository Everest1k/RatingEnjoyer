package http

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"ratingenjoyer/internal/app"
	"ratingenjoyer/internal/domain"
	"ratingenjoyer/web"
)

type Server struct {
	service   *app.Service
	logger    *slog.Logger
	templates *template.Template
}

type page struct {
	View, Title, Message string
	Profile              domain.Profile
	Job                  app.Job
	Match                domain.Match
	Maps                 []string
	MatchRows            []historyRow
	Forms                []domain.MapForm
	SelectedMap          string
	GameMap              domain.Map
	MapReview            domain.MapReview
	Highlight            string
	Teams                []scoreTeam
	Score                *mapScore
	Detailed             bool
	Refresh              bool
}

type historyRow struct {
	MatchID string
	Map     domain.Map
	Date    time.Time
	Stats   domain.Stats
	Outcome string
}

type scoreTeam struct {
	domain.Team
	Winner  bool
	Players []domain.Participant
}

type scoreSide struct {
	domain.Team
	Tone string
}

type mapScore struct{ Left, Right scoreSide }

type ratingCell struct{ Value, Tone string }

func New(service *app.Service, logger *slog.Logger) (http.Handler, error) {
	funcs := template.FuncMap{
		"integer": func(i *int) string {
			if i == nil {
				return "—"
			}
			return strconv.Itoa(*i)
		},
		"adr": func(n *float64) string {
			if n == nil {
				return "—"
			}
			return formatNumber(*n, 1)
		},
		"rating":      displayRating,
		"ratingValue": displayRatingValue,
		"kd":          killDeathRatio,
		"initials": func(name string) string {
			name = strings.TrimPrefix(strings.TrimPrefix(name, "team_"), "Team ")
			letters := []rune(strings.TrimSpace(name))
			return strings.ToUpper(string(letters[:min(len(letters), 2)]))
		},
		"kast": func(s domain.Stats) string {
			if n, ok := domain.EstimateKAST(s); ok {
				return formatNumber(n, 1)
			}
			return "—"
		},
		"number": formatNumber,
		"diff": func(s domain.Stats) string {
			if s.Kills == nil || s.Deaths == nil {
				return "—"
			}
			return fmt.Sprintf("%+d", *s.Kills-*s.Deaths)
		},
		"period": func(p domain.Period) string {
			if p.Count == 0 {
				return "—"
			}
			return formatNumber(p.Mean, 2)
		},
		"delta": func(f domain.MapForm) string {
			return strings.ReplaceAll(fmt.Sprintf("%+.2f", f.Recent.Mean-f.Earlier.Mean), ".", ",")
		},
		"date": func(t time.Time) string {
			return t.In(time.FixedZone("МСК", 3*60*60)).Format("02.01.2006 · 15:04 МСК")
		},
		"mapName": func(s string) string {
			s = strings.TrimPrefix(s, "de_")
			switch strings.ToLower(s) {
			case "dust2":
				return "Dust II"
			case "":
				return "Карта неизвестна"
			default:
				return strings.ToUpper(s[:1]) + s[1:]
			}
		},
		"profileLink": func(id string) string { return "/players/" + url.PathEscape(id) },
		"matchLink":   matchLink,
		"playerURL":   func(nick string) string { return "https://www.faceit.com/en/players/" + url.PathEscape(nick) },
		"httpImage": func(raw string) bool {
			u, err := url.Parse(raw)
			return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
		},
	}
	templates, err := template.New("layout").Funcs(funcs).ParseFS(web.Files, "templates/*.html")
	if err != nil {
		return nil, err
	}
	server := &Server{service: service, logger: logger, templates: templates}
	assets, err := fs.Sub(web.Files, "static")
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(assets)))
	mux.HandleFunc("GET /{$}", server.home)
	mux.HandleFunc("POST /imports", server.enqueue)
	mux.HandleFunc("GET /imports/{id}", server.job)
	mux.HandleFunc("GET /players/{id}", server.profile)
	mux.HandleFunc("GET /players/{id}/form", server.form)
	mux.HandleFunc("GET /matches/{id}", server.match)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		server.render(w, http.StatusNotFound, page{View: "error", Title: "Страница не найдена", Message: "Проверьте адрес или вернитесь к поиску."})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; img-src 'self' https:; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		mux.ServeHTTP(w, r)
	}), nil
}

func formatNumber(value float64, precision int) string {
	return strings.ReplaceAll(strconv.FormatFloat(value, 'f', precision, 64), ".", ",")
}

func displayRating(stats domain.Stats) ratingCell {
	number, ok := domain.Rating(stats)
	if !ok {
		return ratingCell{Value: "—"}
	}
	return displayRatingValue(number)
}

func displayRatingValue(number float64) ratingCell {
	displayed := strconv.FormatFloat(number, 'f', 2, 64)
	value, _ := strconv.ParseFloat(displayed, 64)
	tone := "tone-neutral"
	switch {
	case value >= 1.80:
		tone = "tone-gold"
	case value >= 1.20:
		tone = "tone-win"
	case value < 0.80:
		tone = "tone-loss"
	}
	return ratingCell{Value: strings.ReplaceAll(displayed, ".", ","), Tone: tone}
}

func killDeathRatio(stats domain.Stats) string {
	if stats.Kills == nil || stats.Deaths == nil || *stats.Kills < 0 || *stats.Deaths < 0 {
		return "—"
	}
	if *stats.Deaths == 0 {
		if *stats.Kills > 0 {
			return "∞"
		}
		return "—"
	}
	return formatNumber(float64(*stats.Kills)/float64(*stats.Deaths), 2)
}

func displayMapScore(teams []scoreTeam, hasMapScores bool) *mapScore {
	if len(teams) != 2 {
		return nil
	}
	left, right := scoreSide{Team: teams[0].Team}, scoreSide{Team: teams[1].Team}
	if !hasMapScores {
		left.Score, right.Score = nil, nil
	} else if left.Score != nil && right.Score != nil {
		switch {
		case teams[0].Winner && *left.Score > *right.Score:
			left.Tone, right.Tone = "tone-win", "tone-loss"
		case teams[1].Winner && *right.Score > *left.Score:
			right.Tone, left.Tone = "tone-win", "tone-loss"
		}
	}
	return &mapScore{Left: left, Right: right}
}

func matchLink(id string, number int, player string) string {
	query := url.Values{}
	if number > 0 {
		query.Set("map", strconv.Itoa(number))
	}
	if player != "" {
		query.Set("player", player)
	}
	path := "/matches/" + url.PathEscape(id)
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	return path
}

func (s *Server) render(w http.ResponseWriter, status int, data page) {
	var content bytes.Buffer
	if err := s.templates.ExecuteTemplate(&content, "layout", data); err != nil {
		s.logger.Error("render page", "view", data.View, "error", err)
		http.Error(w, "Не удалось открыть страницу.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(content.Bytes())
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	if errors.Is(err, app.ErrNotFound) {
		s.render(w, http.StatusNotFound, page{View: "error", Title: "Страница не найдена", Message: "Запись отсутствует. Вернитесь к поиску игрока."})
		return
	}
	s.logger.Error("load page", "error", err)
	s.render(w, http.StatusInternalServerError, page{View: "error", Title: "Не удалось открыть страницу", Message: "Попробуйте ещё раз."})
}

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusOK, page{View: "home", Title: "Анализ матчей CS2"})
}

func (s *Server) enqueue(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		s.render(w, http.StatusBadRequest, page{View: "home", Title: "Анализ матчей CS2", Message: "Не удалось прочитать ссылку."})
		return
	}
	job, err := s.service.Enqueue(r.Context(), r.PostForm.Get("profile_url"))
	if errors.Is(err, app.ErrInvalidLink) {
		s.render(w, http.StatusBadRequest, page{View: "home", Title: "Анализ матчей CS2", Message: "Введите ссылку на профиль FACEIT, например https://www.faceit.com/en/players/nickname."})
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	http.Redirect(w, r, "/imports/"+strconv.FormatInt(job.ID, 10), http.StatusSeeOther)
}

func (s *Server) job(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		s.fail(w, app.ErrNotFound)
		return
	}
	job, err := s.service.Repo.Job(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if job.State == "succeeded" {
		http.Redirect(w, r, "/players/"+url.PathEscape(job.PlayerID), http.StatusSeeOther)
		return
	}
	s.render(w, http.StatusOK, page{View: "job", Title: "Импорт · " + job.Nickname, Job: job, Refresh: job.State != "failed"})
}

func (s *Server) profile(w http.ResponseWriter, r *http.Request) {
	profile, err := s.service.Repo.Profile(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	data := page{View: "profile", Title: profile.Nickname, Profile: profile, SelectedMap: r.URL.Query().Get("map")}
	maps := make(map[string]bool)
	for _, match := range profile.Matches {
		if len(match.Maps) == 0 && data.SelectedMap == "" {
			data.MatchRows = append(data.MatchRows, historyRow{MatchID: match.ID, Date: match.FinishedAt})
		}
		for _, gameMap := range match.Maps {
			maps[gameMap.Name] = true
			if data.SelectedMap != "" && gameMap.Name != data.SelectedMap {
				continue
			}
			row := historyRow{MatchID: match.ID, Map: gameMap, Date: match.FinishedAt}
			for _, participant := range gameMap.Participants {
				if participant.ID != profile.ID {
					continue
				}
				row.Stats = participant.Stats
				if participant.Stats.Won != nil || (participant.TeamID != "" && gameMap.WinnerID != "") {
					row.Outcome = "Поражение"
					if (participant.Stats.Won != nil && *participant.Stats.Won) || (participant.TeamID != "" && participant.TeamID == gameMap.WinnerID) {
						row.Outcome = "Победа"
					}
				}
			}
			data.MatchRows = append(data.MatchRows, row)
		}
	}
	for name := range maps {
		data.Maps = append(data.Maps, name)
	}
	sort.Strings(data.Maps)
	s.render(w, http.StatusOK, data)
}

func (s *Server) form(w http.ResponseWriter, r *http.Request) {
	profile, err := s.service.Repo.Profile(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, http.StatusOK, page{View: "form", Title: "Форма · " + profile.Nickname, Profile: profile, Forms: domain.Form(profile.Matches, profile.ID)})
}

func (s *Server) match(w http.ResponseWriter, r *http.Request) {
	match, detailed, err := s.service.Scoreboard(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	data := page{View: "match", Title: "Разбор матча", Match: match, Detailed: detailed, Highlight: r.URL.Query().Get("player")}
	if len(match.Maps) > 0 {
		sort.Slice(match.Maps, func(i, j int) bool { return match.Maps[i].Number < match.Maps[j].Number })
		data.GameMap = match.Maps[0]
		if selected, err := strconv.Atoi(r.URL.Query().Get("map")); err == nil {
			for _, gameMap := range match.Maps {
				if gameMap.Number == selected {
					data.GameMap = gameMap
					break
				}
			}
		}
		data.Match = match
	}
	data.MapReview = domain.ReviewMap(data.GameMap)
	sourceTeams := slices.Clone(data.GameMap.Teams)
	winner := data.GameMap.WinnerID
	if len(sourceTeams) == 0 {
		sourceTeams, winner = match.Teams, match.WinnerID
	}
	for i, team := range sourceTeams {
		for _, saved := range match.Teams {
			if team.Name == "" && saved.ID == team.ID {
				team.Name = saved.Name
			}
		}
		if team.Name == "" {
			team.Name = fmt.Sprintf("Команда %d", i+1)
		}
		rows := scoreTeam{Team: team, Winner: team.ID == winner}
		for _, player := range data.GameMap.Participants {
			if player.TeamID == team.ID {
				rows.Players = append(rows.Players, player)
			}
		}
		sort.SliceStable(rows.Players, func(i, j int) bool {
			a, aOK := domain.Rating(rows.Players[i].Stats)
			b, bOK := domain.Rating(rows.Players[j].Stats)
			if aOK != bOK {
				return aOK
			}
			if a != b {
				return a > b
			}
			return rows.Players[i].Nickname < rows.Players[j].Nickname
		})
		data.Teams = append(data.Teams, rows)
	}
	data.Score = displayMapScore(data.Teams, len(data.GameMap.Teams) != 0)
	if !detailed && data.Highlight != "" {
		known := make([]domain.Participant, 0, 1)
		for _, player := range data.GameMap.Participants {
			if player.ID == data.Highlight && player.TeamID == "" {
				known = append(known, player)
			}
		}
		if len(known) > 0 {
			data.Teams = append(data.Teams, scoreTeam{Team: domain.Team{Name: "Доступная статистика"}, Players: known})
		}
	}
	s.render(w, http.StatusOK, data)
}
