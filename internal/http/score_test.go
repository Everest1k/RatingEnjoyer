package http

import (
	"testing"

	"ratingenjoyer/internal/domain"
)

func TestDisplayRatingBands(t *testing.T) {
	for _, test := range []struct {
		kills int
		adr   float64
		want  ratingCell
	}{
		{0, 99.82, ratingCell{"0,79", "tone-loss"}},
		{0, 101.31, ratingCell{"0,80", "tone-neutral"}},
		{0, 148.51, ratingCell{"1,19", "tone-neutral"}},
		{0, 149.23, ratingCell{"1,20", "tone-win"}},
		{20, 132.15, ratingCell{"1,79", "tone-win"}},
		{20, 133.30, ratingCell{"1,80", "tone-gold"}},
	} {
		stats := domain.Stats{
			Kills: new(test.kills), Deaths: new(10), Assists: new(0), Rounds: new(20), ADR: new(test.adr),
			Double: new(0), Triple: new(0), Quadro: new(0), Penta: new(0),
		}
		if got := displayRating(stats); got != test.want {
			t.Errorf("rating display = %+v, want %+v", got, test.want)
		}
	}
}

func TestKillDeathRatio(t *testing.T) {
	for _, test := range []struct {
		kills, deaths *int
		want          string
	}{
		{new(20), new(15), "1,33"},
		{new(0), new(10), "0,00"},
		{new(3), new(0), "∞"},
		{new(0), new(0), "—"},
		{nil, new(15), "—"},
	} {
		if got := killDeathRatio(domain.Stats{Kills: test.kills, Deaths: test.deaths}); got != test.want {
			t.Errorf("K/D = %q, want %q", got, test.want)
		}
	}
}
