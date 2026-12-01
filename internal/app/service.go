package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"ratingenjoyer/internal/domain"
)

var (
	ErrNotFound    = errors.New("not found")
	ErrBusy        = errors.New("FACEIT rate limit")
	ErrUnavailable = errors.New("FACEIT unavailable")
	ErrInvalidLink = errors.New("invalid FACEIT profile URL")
)

type Job struct {
	ID       int64
	Nickname string
	State    string
	PlayerID string
	Message  string
}

type Repository interface {
	Enqueue(context.Context, string) (Job, error)
	Job(context.Context, int64) (Job, error)
	Requeue(context.Context) error
	Claim(context.Context) (Job, error)
	Complete(context.Context, Job, domain.Profile) error
	Fail(context.Context, Job, string) error
	Profile(context.Context, string) (domain.Profile, error)
	Match(context.Context, string) (domain.Match, error)
	SaveDetails(context.Context, domain.Match) error
}

type Source interface {
	Player(context.Context, string) (domain.Player, error)
	History(context.Context, string) ([]domain.Match, error)
	PlayerMaps(context.Context, string, []domain.Match) (map[string][]domain.Map, error)
	MatchMaps(context.Context, string) ([]domain.Map, error)
}

type Service struct {
	Repo        Repository
	Source      Source
	Logger      *slog.Logger
	detailLocks [32]sync.Mutex
}

var nicknamePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
var localePattern = regexp.MustCompile(`^[a-zA-Z]{2}([-_][a-zA-Z]{2})?$`)

func ProfileNickname(link string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(link))
	if err != nil || parsed.Scheme != "https" || parsed.User != nil {
		return "", ErrInvalidLink
	}
	switch strings.ToLower(parsed.Host) {
	case "faceit.com", "www.faceit.com":
	default:
		return "", ErrInvalidLink
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) == 3 && localePattern.MatchString(parts[0]) {
		parts = parts[1:]
	}
	if len(parts) != 2 || parts[0] != "players" || !nicknamePattern.MatchString(parts[1]) {
		return "", ErrInvalidLink
	}
	return parts[1], nil
}

func (s *Service) Enqueue(ctx context.Context, link string) (Job, error) {
	nick, err := ProfileNickname(link)
	if err != nil {
		return Job{}, err
	}
	return s.Repo.Enqueue(ctx, nick)
}

func (s *Service) ImportNext(ctx context.Context) error {
	job, err := s.Repo.Claim(ctx)
	if err != nil {
		return err
	}
	importContext, cancel := context.WithTimeout(ctx, 2*time.Minute)
	profile, err := s.fetchProfile(importContext, job.Nickname)
	cancel()
	if err == nil {
		err = s.Repo.Complete(ctx, job, profile)
	}
	if err == nil || ctx.Err() != nil {
		return err
	}
	message := "Не удалось обновить историю. Попробуйте ещё раз."
	switch {
	case errors.Is(err, ErrNotFound):
		message = "Профиль FACEIT с CS2 не найден."
	case errors.Is(err, ErrBusy):
		message = "FACEIT ограничил частоту запросов. Попробуйте позже."
	case errors.Is(err, ErrUnavailable), errors.Is(err, context.DeadlineExceeded):
		message = "FACEIT временно недоступен. Попробуйте позже."
	}
	if saveErr := s.Repo.Fail(ctx, job, message); saveErr != nil {
		return fmt.Errorf("mark job %d as failed: %w", job.ID, saveErr)
	}
	return fmt.Errorf("import job %d: %w", job.ID, err)
}

func (s *Service) fetchProfile(ctx context.Context, nickname string) (domain.Profile, error) {
	player, err := s.Source.Player(ctx, nickname)
	if err != nil {
		return domain.Profile{}, err
	}
	matches, err := s.Source.History(ctx, player.ID)
	if err != nil {
		return domain.Profile{}, err
	}
	domain.SortMatches(matches)
	matches = matches[:min(len(matches), domain.HistoryLimit)]
	if len(matches) > 0 {
		playerMaps, err := s.Source.PlayerMaps(ctx, player.ID, matches)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return domain.Profile{}, err
		}
		for i := range matches {
			match := &matches[i]
			match.Maps = playerMaps[match.ID]
			if len(match.Maps) == 0 || match.BestOf > 1 {
				if cached, err := s.Repo.Match(ctx, match.ID); err == nil && cached.Detailed {
					continue
				}
				maps, err := s.Source.MatchMaps(ctx, match.ID)
				if err != nil && !errors.Is(err, ErrNotFound) {
					return domain.Profile{}, err
				}
				if len(maps) > 0 {
					match.Maps, match.Detailed = maps, true
				}
			}
		}
	}
	return domain.Profile{Player: player, UpdatedAt: time.Now().UTC(), Matches: matches}, nil
}

func (s *Service) Scoreboard(ctx context.Context, id string) (domain.Match, bool, error) {
	bucket := uint32(0)
	for _, char := range id {
		bucket = bucket*31 + uint32(char)
	}
	lock := &s.detailLocks[bucket%uint32(len(s.detailLocks))]
	lock.Lock()
	defer lock.Unlock()

	match, err := s.Repo.Match(ctx, id)
	if err != nil || match.Detailed {
		return match, match.Detailed, err
	}
	maps, err := s.Source.MatchMaps(ctx, id)
	if err != nil || len(maps) == 0 {
		if err != nil {
			s.Logger.Warn("could not load match details", "id", id, "error", err)
		}
		return match, false, nil
	}
	match.Maps, match.Detailed = maps, true
	if err := s.Repo.SaveDetails(ctx, match); err != nil {
		return domain.Match{}, false, err
	}
	return match, true, nil
}

func (s *Service) Work(ctx context.Context) {
	ticker := time.NewTicker(750 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		err := s.ImportNext(ctx)
		if err == nil {
			continue
		}
		if !errors.Is(err, ErrNotFound) && ctx.Err() == nil {
			s.Logger.Error("import worker", "error", err)
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
}
