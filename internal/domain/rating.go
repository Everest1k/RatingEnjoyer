package domain

import (
	"math"
	"sort"
	"strings"
	"time"
)

// Rating applies the FaceitPerf approximation of HLTV Rating 2.0 to CS2 data.
func Rating(s Stats) (float64, bool) {
	kpr, apr, dpr, ok := combatRates(s)
	if !ok || s.ADR == nil || math.IsNaN(*s.ADR) || math.IsInf(*s.ADR, 0) || *s.ADR < 0 {
		return 0, false
	}
	for _, value := range []*int{s.Double, s.Triple, s.Quadro, s.Penta} {
		if value == nil || *value < 0 {
			return 0, false
		}
	}
	multi := *s.Double + *s.Triple + *s.Quadro + *s.Penta
	if multi > *s.Rounds {
		return 0, false
	}

	adr := min(*s.ADR, 150)
	score := 0.879 + 0.751*kpr + 0.272*apr - 0.887*dpr +
		0.000417*adr + 0.0000314*adr*adr + 0.0574*float64(multi)/float64(*s.Rounds)
	return max(0, score), true
}

// EstimateKAST applies the FaceitPerf model and returns a percentage in [0, 100].
func EstimateKAST(s Stats) (float64, bool) {
	kpr, apr, dpr, ok := combatRates(s)
	if !ok {
		return 0, false
	}
	return min(100, max(0, 80.7+20.2*kpr+33.8*apr-44.2*dpr)), true
}

func combatRates(s Stats) (kpr, apr, dpr float64, ok bool) {
	if s.Rounds == nil || *s.Rounds <= 0 {
		return 0, 0, 0, false
	}
	for _, value := range []*int{s.Kills, s.Assists, s.Deaths} {
		if value == nil || *value < 0 {
			return 0, 0, 0, false
		}
	}
	rounds := float64(*s.Rounds)
	return float64(*s.Kills) / rounds, float64(*s.Assists) / rounds, float64(*s.Deaths) / rounds, true
}

type FormMatch struct {
	ID, Map string
	Number  int
	Date    time.Time
}

type Period struct {
	Count int
	Mean  float64
}

type MapForm struct {
	Name            string
	Recent, Earlier Period
	Matches         []FormMatch
}

func (f MapForm) Comparable() bool { return f.Recent.Count >= 3 && f.Earlier.Count >= 3 }

func SortMatches(matches []Match) {
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].FinishedAt.Equal(matches[j].FinishedAt) {
			return matches[i].ID < matches[j].ID
		}
		return matches[i].FinishedAt.After(matches[j].FinishedAt)
	})
}

func Form(matches []Match, playerID string) []MapForm {
	matches = append([]Match(nil), matches...)
	SortMatches(matches)
	matches = matches[:min(len(matches), HistoryLimit)]
	forms := make(map[string]*MapForm)
	for i, match := range matches {
		type mapRating struct {
			name   string
			number int
			sum    float64
			count  int
		}
		ratings := make(map[string]mapRating)
		for _, gameMap := range match.Maps {
			key := strings.ToLower(gameMap.Name)
			if key == "" {
				continue
			}
			row := ratings[key]
			if row.name == "" {
				row.name, row.number = gameMap.Name, gameMap.Number
			}
			for _, participant := range gameMap.Participants {
				if participant.ID != playerID {
					continue
				}
				if score, ok := Rating(participant.Stats); ok {
					row.sum += score
					row.count++
				}
				break
			}
			ratings[key] = row
		}
		for key, rating := range ratings {
			form := forms[key]
			if form == nil {
				form = &MapForm{Name: rating.name}
				forms[key] = form
			}
			form.Matches = append(form.Matches, FormMatch{ID: match.ID, Map: rating.name, Number: rating.number, Date: match.FinishedAt})
			if rating.count == 0 {
				continue
			}
			period := &form.Earlier
			if i < (len(matches)+1)/2 {
				period = &form.Recent
			}
			period.Count++
			period.Mean += (rating.sum/float64(rating.count) - period.Mean) / float64(period.Count)
		}
	}
	result := make([]MapForm, 0, len(forms))
	for _, form := range forms {
		result = append(result, *form)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}
