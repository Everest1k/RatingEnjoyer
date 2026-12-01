package http

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"ratingenjoyer/internal/app"
	"ratingenjoyer/internal/faceit"
	"ratingenjoyer/internal/postgres"
	"ratingenjoyer/migrations"
)

var statsFields = map[string]string{
	"Kills": "20", "Deaths": "15", "Assists": "5", "Rounds": "24", "ADR": "85",
	"Double Kills": "4", "Triple Kills": "0", "Quadro Kills": "0", "Penta Kills": "0",
}

type fixture struct {
	status      atomic.Int32
	newest      atomic.Int32
	detailCalls atomic.Int32
	skillLevel  atomic.Int32
}

func (f *fixture) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	send := func(body any) { _ = json.NewEncoder(w).Encode(body) }
	switch r.URL.Path {
	case "/players":
		name := r.URL.Query().Get("nickname")
		if name == "unknown" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if state := f.status.Load(); state != 0 {
			w.WriteHeader(int(state))
			return
		}
		id, nickname, avatar := "p1", "everest8", "https://avatar.example/profile.png"
		game := map[string]int{"faceit_elo": 1542}
		if name == "noavatar" {
			id, nickname, avatar = "p2", name, ""
		} else {
			game["skill_level"] = int(f.skillLevel.Load())
		}
		send(map[string]any{"player_id": id, "nickname": nickname, "avatar": avatar,
			"games": map[string]any{"cs2": game}})
	case "/players/p1/history":
		if r.URL.Query().Get("from") != "0" || r.URL.Query().Get("game") != "cs2" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		results := map[string]any{"winner": "faction1", "score": map[string]int{"faction1": 13, "faction2": 11}}
		teams := map[string]any{
			"faction1": map[string]string{"faction_id": "blue", "name": "Team Atlas"},
			"faction2": map[string]string{"faction_id": "red", "name": "Team Pulse"},
		}
		items := []map[string]any{{"match_id": "unfinished", "status": "ongoing"}}
		for i := int(f.newest.Load()); i >= 1; i-- {
			bestOf := 1
			if i == 53 {
				bestOf = 3
			}
			items = append(items, map[string]any{"match_id": fmt.Sprintf("m%02d", i), "game": "cs2", "status": "finished",
				"finished_at": oldMatchTime(i).Unix(), "results": results, "teams": teams, "best_of": bestOf})
		}
		send(map[string]any{"items": items})
	case "/players/p2/history":
		send(map[string]any{"items": []string{}})
	case "/players/p1/games/cs2/stats":
		from, err := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
		if err != nil || from < 1_000_000_000_000 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var items []map[string]any
		for i := int(f.newest.Load()); i >= 1; i-- {
			if oldMatchTime(i).UnixMilli() < from {
				continue
			}
			stats := copyStats()
			stats["Match Id"] = fmt.Sprintf("m%02d", i)
			stats["Map"] = "de_mirage"
			stats["Result"] = "1"
			switch i {
			case 55:
				stats["Kills"], stats["Deaths"], stats["Assists"], stats["ADR"] = "27", "9", "6", "105"
			case 54:
				stats["Result"], stats["Kills"], stats["Deaths"], stats["Assists"], stats["ADR"] = "0", "5", "16", "0", "45"
			case 51:
				stats["Kills"], stats["Deaths"], stats["ADR"] = "15", "16", "65"
			case 49:
				stats["Map"] = "de_dust2"
			}
			items = append(items, map[string]any{"stats": stats})
		}
		send(map[string]any{"items": items})
	default:
		if !strings.HasPrefix(r.URL.Path, "/matches/") || !strings.HasSuffix(r.URL.Path, "/stats") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		f.detailCalls.Add(1)
		if state := f.status.Load(); state != 0 {
			w.WriteHeader(int(state))
			return
		}
		gameMap := func(number int, name string) map[string]any {
			withoutADR := copyStats()
			delete(withoutADR, "ADR")
			winner, rounds, blueScore, redScore := "blue", "24", "13", "11"
			blue := []map[string]any{
				{"player_id": "p1", "nickname": "everest8", "player_stats": copyStats()},
				{"player_id": "p3", "nickname": "Teammate", "player_stats": withoutADR},
			}
			red := []map[string]any{{"player_id": "p4", "nickname": "Opponent", "player_stats": copyStats()}}
			secondReason := strings.Contains(r.URL.Path, "/m52/")
			if number == 2 || secondReason {
				winner, rounds, blueScore, redScore = "red", "20", "7", "13"
				base := copyStats()
				base["ADR"] = "71"
				blue[0]["player_stats"], blue[1]["player_stats"] = base, base
				weak := copyStats()
				weak["ADR"], weak["Deaths"] = "44", "19"
				if secondReason {
					weak["Kills"] = "16"
				}
				blue = append(blue, map[string]any{"player_id": "p5", "nickname": "LowADR", "player_stats": weak})
				reference := copyStats()
				reference["Kills"], reference["Assists"], reference["Deaths"] = "10", "0", "10"
				red[0]["player_stats"] = reference
				incomplete := copyStats()
				delete(incomplete, "Assists")
				red = append(red, map[string]any{"player_id": "p6", "nickname": "MissingStats", "player_stats": incomplete})
			} else if strings.Contains(r.URL.Path, "/m53/") {
				red = append(red,
					map[string]any{"player_id": "p7", "nickname": "Anchor", "player_stats": copyStats()},
					map[string]any{"player_id": "p8", "nickname": "Support", "player_stats": copyStats()},
				)
			}
			var matchRound any = number
			if number == 2 {
				matchRound = strconv.Itoa(number)
			}
			return map[string]any{"match_round": matchRound,
				"round_stats": map[string]string{"Map": name, "Rounds": rounds, "Winner": winner},
				"teams": []map[string]any{
					{"team_id": "blue", "team_stats": map[string]string{"Final Score": blueScore}, "players": blue},
					{"team_id": "red", "team_stats": map[string]string{"Final Score": redScore}, "players": red},
				},
			}
		}
		if strings.Contains(r.URL.Path, "/m53/") {
			// Keep the response out of order to test explicit round numbers rather than their positions.
			send(map[string]any{"rounds": []map[string]any{gameMap(2, "de_nuke"), gameMap(1, "de_mirage")}})
		} else if strings.Contains(r.URL.Path, "/m49/") {
			send(map[string]any{"rounds": []map[string]any{gameMap(1, "de_dust2")}})
		} else {
			send(map[string]any{"rounds": []map[string]any{gameMap(1, "de_mirage")}})
		}
	}
}

func copyStats() map[string]string {
	result := make(map[string]string)
	for key, value := range statsFields {
		result[key] = value
	}
	return result
}

func oldMatchTime(i int) time.Time {
	return time.Date(2026, 5, 1, 17, 0, 0, 0, time.UTC).Add(time.Duration(i) * time.Hour)
}

func newFlow(t *testing.T) (*app.Service, http.Handler, *fixture, *sql.DB) {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("set TEST_DATABASE_URL to run PostgreSQL tests")
	}
	dsn, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("pgx", dsn.String())
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("test_%d", time.Now().UnixNano())
	if _, err := db.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec("DROP SCHEMA " + schema + " CASCADE"); _ = db.Close() })
	query := dsn.Query()
	query.Set("search_path", schema)
	dsn.RawQuery = query.Encode()
	isolated, err := sql.Open("pgx", dsn.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = isolated.Close() })
	if err := migrations.Apply(t.Context(), isolated); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(t.Context(), isolated); err != nil {
		t.Fatal(err)
	}
	fixtures := &fixture{}
	fixtures.newest.Store(55)
	fixtures.skillLevel.Store(8)
	upstream := httptest.NewServer(http.HandlerFunc(fixtures.serve))
	t.Cleanup(upstream.Close)
	logs := slog.New(slog.NewTextHandler(t.Output(), nil))
	service := &app.Service{Repo: &postgres.Store{DB: isolated}, Source: faceit.New(upstream.URL, "test-key"), Logger: logs}
	handler, err := New(service, logs)
	if err != nil {
		t.Fatal(err)
	}
	return service, handler, fixtures, isolated
}

func invoke(handler http.Handler, method, path, profile string) *httptest.ResponseRecorder {
	body := strings.NewReader(url.Values{"profile_url": {profile}}.Encode())
	r := httptest.NewRequest(method, path, body)
	if method == "POST" {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, r)
	return response
}

func requirePage(t *testing.T, response *httptest.ResponseRecorder, status int, contains ...string) {
	t.Helper()
	if response.Code != status {
		t.Fatalf("HTTP %d, want %d: %s", response.Code, status, response.Body.String())
	}
	for _, part := range contains {
		if !strings.Contains(response.Body.String(), part) {
			t.Errorf("missing page text %q", part)
		}
	}
}

const profileLinkText = "https://www.faceit.com/ru/players/everest8"

func TestImportAndScoreboard(t *testing.T) {
	ctx := t.Context()
	service, handler, upstream, db := newFlow(t)
	requirePage(t, invoke(handler, "POST", "/imports", "https://unrelated.example/en/players/everest8"), 400, "Введите ссылку")
	var posts [2]*httptest.ResponseRecorder
	var posting sync.WaitGroup
	for i := range posts {
		posting.Go(func() { posts[i] = invoke(handler, "POST", "/imports", profileLinkText) })
	}
	posting.Wait()
	for _, response := range posts {
		requirePage(t, response, 303)
	}
	jobPath := posts[0].Header().Get("Location")
	if jobPath != posts[1].Header().Get("Location") {
		t.Fatal("duplicate active job")
	}
	requirePage(t, invoke(handler, "GET", jobPath, ""), 200, "Ожидаем импорт")
	if err := service.ImportNext(ctx); err != nil {
		t.Fatal(err)
	}
	redirect := invoke(handler, "GET", jobPath, "")
	requirePage(t, redirect, 303)
	if got := redirect.Header().Get("Location"); got != "/players/p1" {
		t.Fatalf("profile route: %s", got)
	}
	initial, err := service.Repo.Profile(ctx, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if len(initial.Matches) != 50 || initial.Matches[0].ID != "m55" || initial.Matches[49].ID != "m06" {
		t.Fatalf("wrong 50-match window")
	}
	if initial.SkillLevel == nil || *initial.SkillLevel != 8 {
		t.Fatal("expected FACEIT level 8 after import")
	}
	requirePage(t, invoke(handler, "GET", "/players/p1", ""), 200, "everest8", "Форма по картам", "https://avatar.example/profile.png",
		`aria-label="Уровень FACEIT 8">8</span>`, `<td class="tone-win">Победа</td>`, `<td class="tone-loss">Поражение</td>`,
		`<td class="rating tone-win">1,28</td>`, `>K/D</th>`, `<td>1,33</td>`)
	requirePage(t, invoke(handler, "GET", "/players/p1/form", ""), 200, "Форма по картам", "Dust II", "Мало данных", "/matches/m49")
	requirePage(t, invoke(handler, "GET", "/matches/m53?map=2&player=p1", ""), 200,
		"<h1>Nuke</h1>", "Team Atlas", "Team Pulse", "Teammate", "Opponent", "class=\"selected\"", "<td class=\"rating\">—</td>")
	before := upstream.detailCalls.Load()
	requirePage(t, invoke(handler, "GET", "/matches/m54?player=p1", ""), 200, "Teammate", "Opponent")
	requirePage(t, invoke(handler, "GET", "/matches/m54?player=p1", ""), 200, "Opponent")
	if upstream.detailCalls.Load() != before+1 {
		t.Fatal("scoreboard was not cached")
	}
	requirePage(t, invoke(handler, "GET", "/matches/unknown?player=p1", ""), 404, "Страница не найдена")
	upstream.skillLevel.Store(0)
	requirePage(t, invoke(handler, "POST", "/imports", profileLinkText), 303)
	if err := service.ImportNext(ctx); err != nil {
		t.Fatal(err)
	}
	requirePage(t, invoke(handler, "GET", "/players/p1", ""), 200, `<strong>1542</strong>`, "История матчей", "/matches/m55",
		`aria-label="Уровень FACEIT неизвестен">—</span>`)
	upstream.skillLevel.Store(9)
	upstream.newest.Store(56)
	requirePage(t, invoke(handler, "POST", "/imports", profileLinkText), 303)
	if err := service.ImportNext(ctx); err != nil {
		t.Fatal(err)
	}
	updated, err := service.Repo.Profile(ctx, "p1")
	if err != nil || len(updated.Matches) != 50 || updated.Matches[0].ID != "m56" || updated.Matches[49].ID != "m07" {
		t.Fatalf("refresh window, got %d rows; error %v", len(updated.Matches), err)
	}
	requirePage(t, invoke(handler, "GET", "/players/p1", ""), 200, `aria-label="Уровень FACEIT 9">9</span>`)
	var matchCount, presence int
	if err := db.QueryRow("SELECT count(*) FROM matches").Scan(&matchCount); err != nil || matchCount != 51 {
		t.Fatalf("matches=%d: %v", matchCount, err)
	}
	if err := db.QueryRow("SELECT count(*) FROM player_history").Scan(&presence); err != nil || presence != 50 {
		t.Fatalf("history=%d: %v", presence, err)
	}
	for _, status := range []int{429, 503} {
		upstream.status.Store(int32(status))
		failed := invoke(handler, "POST", "/imports", profileLinkText)
		requirePage(t, failed, 303)
		if err := service.ImportNext(ctx); err == nil {
			t.Fatal("wanted upstream error")
		}
		requirePage(t, invoke(handler, "GET", failed.Header().Get("Location"), ""), 200, "Импорт остановлен", "К сохранённой истории")
		saved, err := service.Repo.Profile(ctx, "p1")
		if err != nil || !saved.UpdatedAt.Equal(updated.UpdatedAt) || len(saved.Matches) != 50 {
			t.Fatalf("lost saved profile: %v", err)
		}
		requirePage(t, invoke(handler, "GET", "/players/p1", ""), 200, "История матчей", `aria-label="Уровень FACEIT 9">9</span>`)
	}
	upstream.status.Store(0)
	unknown := invoke(handler, "POST", "/imports", "https://faceit.com/players/unknown")
	if err := service.ImportNext(ctx); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("expected missing player; got %v", err)
	}
	requirePage(t, invoke(handler, "GET", unknown.Header().Get("Location"), ""), 200, "Профиль FACEIT с CS2 не найден")
	requirePage(t, invoke(handler, "POST", "/imports", "https://faceit.com/players/noavatar"), 303)
	if err := service.ImportNext(ctx); err != nil {
		t.Fatal(err)
	}
	requirePage(t, invoke(handler, "GET", "/players/p2", ""), 200, "Аватар отсутствует", "пока нет матчей", `<strong>1542</strong>`,
		`aria-label="Уровень FACEIT неизвестен">—</span>`)
}

func TestMapReviewAndKAST(t *testing.T) {
	service, handler, upstream, _ := newFlow(t)
	requirePage(t, invoke(handler, "POST", "/imports", profileLinkText), 303)
	if err := service.ImportNext(t.Context()); err != nil {
		t.Fatal(err)
	}
	const firstMap = "/matches/m53?map=1&player=p1"
	const secondMap = "/matches/m53?map=2&player=p1"
	requirePage(t, invoke(handler, "GET", firstMap, ""), 200, "<h1>Mirage</h1>", "Явного отставания нет.")
	second := invoke(handler, "GET", secondMap, "")
	requirePage(t, second, 200, "<h1>Nuke</h1>", "<h3>LowADR</h3>", "ADR <strong>44,0</strong> против <strong>71,0</strong>",
		"−27,0 ADR", `<td class="kast">68,7</td>`, `<td class="kast">—</td>`, `<strong class="tone-loss">7</strong>`, `<strong class="tone-win">13</strong>`, `>K/D</th>`)
	if page := second.Body.String(); strings.Contains(page, "Убийств за раунд") || strings.Count(page, "≈ KAST, %") != 2 {
		t.Fatal("expected one review reason and a KAST column for each team")
	}
	requirePage(t, invoke(handler, "GET", "/matches/m52?player=p1", ""), 200,
		"<h3>LowADR</h3>", "−27,0 ADR", "Убийств за раунд <strong>0,80</strong> против <strong>1,00</strong>")
	requirePage(t, invoke(handler, "GET", "/matches/m49?player=p1", ""), 200,
		"Недостаточно статистики для сравнения игроков команды.", "Team Pulse", "Opponent")

	before := upstream.detailCalls.Load()
	upstream.status.Store(http.StatusServiceUnavailable)
	cached := invoke(handler, "GET", secondMap, "")
	if calls := upstream.detailCalls.Load(); calls != before || cached.Body.String() != second.Body.String() {
		t.Fatal("cached map review changed or requested FACEIT")
	}
}

func TestImportRecoversRunningJob(t *testing.T) {
	service, handler, _, _ := newFlow(t)
	response := invoke(handler, "POST", "/imports", profileLinkText)
	requirePage(t, response, 303)
	job, err := service.Repo.Claim(t.Context())
	if err != nil || job.State != "running" {
		t.Fatalf("claim = %+v: %v", job, err)
	}
	if err := service.Repo.Requeue(t.Context()); err != nil {
		t.Fatal(err)
	}
	requirePage(t, invoke(handler, "GET", response.Header().Get("Location"), ""), 200, "Ожидаем импорт")
	if err := service.ImportNext(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestBrowserFlow(t *testing.T) {
	if os.Getenv("RATINGENJOYER_BROWSER") != "1" {
		t.Skip("set RATINGENJOYER_BROWSER=1 to run the browser check")
	}
	service, handler, _, db := newFlow(t)
	if _, err := db.ExecContext(t.Context(), `INSERT INTO players (id, nickname, elo, skill_level, updated_at)
		SELECT 'badge-' || level, 'Player ' || level, 1542, NULLIF(level, 0), now() FROM generate_series(0, 10) AS level`); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); service.Work(ctx) }()
	defer func() { cancel(); <-done }()
	cmd := exec.CommandContext(ctx, "node", "testdata/browser.cjs", server.URL)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Run(); err != nil {
		t.Fatalf("browser check: %v\n%s", err, output.String())
	}
	_, _ = io.Copy(t.Output(), &output)
}
