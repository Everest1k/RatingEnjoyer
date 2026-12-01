package domain

import "time"

const HistoryLimit = 50

type Player struct {
	ID         string
	Nickname   string
	Avatar     string
	Elo        *int
	SkillLevel *int
}

type Stats struct {
	Kills, Deaths, Assists        *int
	Rounds                        *int
	Double, Triple, Quadro, Penta *int
	Won                           *bool
	ADR                           *float64
}

type Participant struct {
	Player
	TeamID string
	Stats  Stats
}

type Team struct {
	ID    string
	Name  string
	Score *int
}

type Map struct {
	Number       int
	Name         string
	WinnerID     string
	Teams        []Team
	Participants []Participant
}

type Match struct {
	ID         string
	FinishedAt time.Time
	Teams      []Team
	WinnerID   string
	Maps       []Map
	Detailed   bool
	BestOf     int
}

type Profile struct {
	Player
	UpdatedAt time.Time
	Matches   []Match
}
