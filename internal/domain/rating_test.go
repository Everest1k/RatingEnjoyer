package domain

import (
	"math"
	"testing"
	"time"
)

func sampleStats() Stats {
	return Stats{Kills: new(20), Deaths: new(15), Assists: new(5), Rounds: new(24),
		Double: new(4), Triple: new(0), Quadro: new(0), Penta: new(0), ADR: new(85.0)}
}

func TestRating(t *testing.T) {
	tests := []struct {
		name string
		edit func(*Stats)
		want float64
		ok   bool
	}{
		{"FaceitPerf reference", func(*Stats) {}, 1.28, true},
		{"zero multikills", func(s *Stats) { *s.Double = 0 }, 1.27, true},
		{"unknown double kills", func(s *Stats) { s.Double = nil }, 0, false},
		{"unknown ADR", func(s *Stats) { s.ADR = nil }, 0, false},
		{"zero rounds", func(s *Stats) { *s.Rounds = 0 }, 0, false},
		{"high damage", func(s *Stats) { *s.ADR = 200 }, 1.79, true},
		{"rating floor", func(s *Stats) { *s.Kills = 0; *s.Deaths = 30; *s.ADR = 0; *s.Assists = 0 }, 0, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			input := sampleStats()
			tc.edit(&input)
			got, ok := Rating(input)
			if ok != tc.ok || math.Round(got*100)/100 != tc.want {
				t.Fatalf("Rating = %.4f, %t; want %.2f, %t", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestForm(t *testing.T) {
	tests := []struct {
		name        string
		count, dust int
		missing     bool
		recent, old int
	}{
		{"ten Mirage", 10, -1, false, 5, 5},
		{"one Dust", 10, 7, false, 5, 4},
		{"one match", 1, -1, false, 1, 0},
		{"odd history", 9, -1, false, 5, 4},
		{"missing rating", 10, -1, true, 4, 5},
		{"empty", 0, -1, false, 0, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var history []Match
			for i := range tc.count {
				name := "Mirage"
				if i == tc.dust {
					name = "Dust II"
				}
				stats := sampleStats()
				if tc.missing && i == 0 {
					stats.Double = nil
				}
				history = append(history, Match{
					ID: time.Unix(int64(i+1), 0).String(), FinishedAt: time.Unix(int64(tc.count-i), 0),
					Maps: []Map{{Number: 1, Name: name, Participants: []Participant{{Player: Player{ID: "p"}, Stats: stats}}}},
				})
			}
			form := Form(history, "p")
			if tc.count == 0 {
				if len(form) != 0 {
					t.Fatal("unexpected cards for empty form")
				}
				return
			}
			mirage := form[len(form)-1]
			if mirage.Name != "Mirage" || mirage.Recent.Count != tc.recent || mirage.Earlier.Count != tc.old ||
				mirage.Comparable() != (tc.recent >= 3 && tc.old >= 3) {
				t.Fatalf("Mirage: %+v", mirage)
			}
			if tc.dust >= 0 && (form[0].Comparable() || len(form[0].Matches) != 1) {
				t.Fatalf("Dust II: %+v", form[0])
			}
		})
	}
}
