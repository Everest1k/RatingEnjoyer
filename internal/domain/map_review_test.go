package domain

import (
	"slices"
	"testing"
)

func TestMapReviewThresholds(t *testing.T) {
	for _, tc := range []struct {
		name             string
		rating, adr, kpr float64
		wantADR, wantKPR bool
	}{
		{"exact ADR and rating", 0.8, 56, 0.70, true, false},
		{"exact KPR and rating", 0.8, 71, 0.55, false, true},
		{"both reasons", 0.75, 44, 0.40, true, true},
		{"rating below threshold", 0.80001, 44, 0.40, false, false},
		{"both secondary gaps below threshold", 0.7, 56.00001, 0.55001, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			players := []mapPerformance{
				{Player: Player{ID: "candidate"}, rating: tc.rating, adr: tc.adr, kpr: tc.kpr},
				{rating: 1, adr: 71, kpr: 0.70},
				{rating: 1, adr: 71, kpr: 0.70},
			}
			result := selectMapCandidates(players)
			if !tc.wantADR && !tc.wantKPR {
				if len(result) != 0 {
					t.Fatalf("expected no candidate, got %+v", result)
				}
				return
			}
			if len(result) != 1 || result[0].ID != "candidate" || result[0].LowADR() != tc.wantADR || result[0].LowKPR() != tc.wantKPR {
				t.Fatalf("unexpected candidates: %+v", result)
			}
			if tc.adr == 44 && result[0].ADR.Gap() != 27 {
				t.Fatalf("ADR gap = %v, want 27", result[0].ADR.Gap())
			}
		})
	}
}

func TestMapReviewTieMargin(t *testing.T) {
	players := []mapPerformance{
		{Player: Player{ID: "second"}, rating: 0.65, adr: 44, kpr: 0.40},
		{Player: Player{ID: "third"}, rating: 0.65001, adr: 44, kpr: 0.40},
		{Player: Player{ID: "first"}, rating: 0.60, adr: 44, kpr: 0.40},
		{rating: 1, adr: 71, kpr: 0.70},
		{rating: 1, adr: 71, kpr: 0.70},
		{rating: 1, adr: 71, kpr: 0.70},
		{rating: 1, adr: 71, kpr: 0.70},
	}
	var ids []string
	for _, result := range selectMapCandidates(players) {
		ids = append(ids, result.ID)
	}
	if !slices.Equal(ids, []string{"first", "second"}) {
		t.Fatalf("candidates in rank order: %v", ids)
	}
}

func TestReviewMap(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Map)
		want MapReviewState
	}{
		{"losing team only", func(*Map) {}, MapReviewReady},
		{"no standout", func(m *Map) { m.Participants[1].Stats = sampleStats() }, MapReviewNoStandout},
		{"unknown outcome", func(m *Map) { m.WinnerID = "" }, MapReviewUnknown},
		{"conflicting outcome", func(m *Map) { m.WinnerID = "losing" }, MapReviewUnknown},
		{"draw", func(m *Map) { m.Teams[1].Score = new(13) }, MapReviewDraw},
		{"incomplete stats", func(m *Map) { m.Participants[2].Stats.ADR = nil }, MapReviewInsufficient},
		{"only one teammate", func(m *Map) { m.Participants = m.Participants[:3] }, MapReviewInsufficient},
	} {
		t.Run(tc.name, func(t *testing.T) {
			weak := sampleStats()
			weak.ADR, weak.Kills = new(44.0), new(8)
			gameMap := Map{
				WinnerID: "winning",
				Teams:    []Team{{ID: "winning", Score: new(13)}, {ID: "losing", Score: new(10)}},
				Participants: []Participant{
					{Player: Player{ID: "winner"}, TeamID: "winning", Stats: weak},
					{Player: Player{ID: "candidate"}, TeamID: "losing", Stats: weak},
					{Player: Player{ID: "teammate1"}, TeamID: "losing", Stats: sampleStats()},
					{Player: Player{ID: "teammate2"}, TeamID: "losing", Stats: sampleStats()},
				},
			}
			tc.edit(&gameMap)
			review := ReviewMap(gameMap)
			if review.State != tc.want {
				t.Fatalf("state = %q, want %q", review.State, tc.want)
			}
			if tc.want == MapReviewReady {
				if len(review.Players) != 1 || review.Players[0].ID != "candidate" {
					t.Fatalf("unexpected candidates: %+v", review.Players)
				}
			} else if len(review.Players) != 0 {
				t.Fatalf("unexpected players for %q: %+v", tc.want, review.Players)
			}
		})
	}
}
