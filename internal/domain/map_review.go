package domain

import (
	"cmp"
	"slices"
)

type MapReviewState string

const (
	MapReviewReady        MapReviewState = "ready"
	MapReviewNoStandout   MapReviewState = "no-standout"
	MapReviewDraw         MapReviewState = "draw"
	MapReviewUnknown      MapReviewState = "unknown-outcome"
	MapReviewInsufficient MapReviewState = "insufficient-stats"
)

type MapReview struct {
	State   MapReviewState
	Players []MapReviewPlayer
}

type MapReviewPlayer struct {
	Player
	Rating, ADR, KPR MapComparison
}

type MapComparison struct {
	Value, Median float64
}

func (c MapComparison) Gap() float64 { return c.Median - c.Value }

const (
	ratingGapThreshold = 0.20
	adrGapThreshold    = 15.0
	kprGapThreshold    = 0.15
	ratingTieMargin    = 0.05
	comparisonEpsilon  = 1e-9 // Decimal thresholds may be inexact as float64 values.
)

func (p MapReviewPlayer) LowADR() bool { return p.ADR.Gap() >= adrGapThreshold-comparisonEpsilon }
func (p MapReviewPlayer) LowKPR() bool { return p.KPR.Gap() >= kprGapThreshold-comparisonEpsilon }

// ReviewMap identifies unusually low performances on the map's losing team.
func ReviewMap(gameMap Map) MapReview {
	if len(gameMap.Teams) != 2 || gameMap.Teams[0].ID == "" || gameMap.Teams[1].ID == "" ||
		gameMap.Teams[0].ID == gameMap.Teams[1].ID {
		return MapReview{State: MapReviewUnknown}
	}
	winner, loser := gameMap.Teams[0], gameMap.Teams[1]
	if winner.Score != nil && loser.Score != nil && *winner.Score == *loser.Score {
		return MapReview{State: MapReviewDraw}
	}
	if loser.ID == gameMap.WinnerID {
		winner, loser = loser, winner
	}
	if winner.ID != gameMap.WinnerID || (winner.Score != nil && loser.Score != nil && *winner.Score < *loser.Score) {
		return MapReview{State: MapReviewUnknown}
	}

	var players []mapPerformance
	for _, participant := range gameMap.Participants {
		if participant.TeamID != loser.ID {
			continue
		}
		rating, ok := Rating(participant.Stats)
		if !ok {
			return MapReview{State: MapReviewInsufficient}
		}
		stats := participant.Stats
		players = append(players, mapPerformance{
			Player: participant.Player, rating: rating, adr: *stats.ADR,
			kpr: float64(*stats.Kills) / float64(*stats.Rounds),
		})
	}
	if len(players) < 3 {
		return MapReview{State: MapReviewInsufficient}
	}
	candidates := selectMapCandidates(players)
	if len(candidates) == 0 {
		return MapReview{State: MapReviewNoStandout}
	}
	return MapReview{State: MapReviewReady, Players: candidates}
}

type mapPerformance struct {
	Player
	rating, adr, kpr float64
}

func selectMapCandidates(players []mapPerformance) []MapReviewPlayer {
	var candidates []MapReviewPlayer
	ratings := make([]float64, 0, len(players)-1)
	adrs := make([]float64, 0, len(players)-1)
	kprs := make([]float64, 0, len(players)-1)
	for i, player := range players {
		ratings, adrs, kprs = ratings[:0], adrs[:0], kprs[:0]
		for j, teammate := range players {
			if i != j {
				ratings = append(ratings, teammate.rating)
				adrs = append(adrs, teammate.adr)
				kprs = append(kprs, teammate.kpr)
			}
		}
		candidate := MapReviewPlayer{
			Player: player.Player,
			Rating: MapComparison{Value: player.rating, Median: median(ratings)},
			ADR:    MapComparison{Value: player.adr, Median: median(adrs)},
			KPR:    MapComparison{Value: player.kpr, Median: median(kprs)},
		}
		if candidate.Rating.Gap() >= ratingGapThreshold-comparisonEpsilon && (candidate.LowADR() || candidate.LowKPR()) {
			candidates = append(candidates, candidate)
		}
	}
	slices.SortFunc(candidates, func(a, b MapReviewPlayer) int {
		if order := cmp.Compare(b.Rating.Gap(), a.Rating.Gap()); order != 0 {
			return order
		}
		if order := cmp.Compare(a.Nickname, b.Nickname); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})
	for index, candidate := range candidates {
		if candidates[0].Rating.Gap()-candidate.Rating.Gap() > ratingTieMargin+comparisonEpsilon {
			return candidates[:index]
		}
	}
	return candidates
}

func median(values []float64) float64 {
	slices.Sort(values)
	middle := len(values) / 2
	if len(values)%2 != 0 {
		return values[middle]
	}
	return (values[middle-1] + values[middle]) / 2
}
