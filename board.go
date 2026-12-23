package main

import (
	"encoding/json"
	"strconv"
	"strings"
)

type Board struct {
	Week   Week    `json:"week"`
	Events []Event `json:"events"`
}

type Week struct {
	Number int `json:"number"`
}

type Event struct {
	ID           string        `json:"id"`
	Date         string        `json:"date"`
	ShortName    string        `json:"shortName,omitempty"`
	Status       Status        `json:"status"`
	Competitions []Competition `json:"competitions"`
}

type Status struct {
	Period       int        `json:"period"`
	DisplayClock string     `json:"displayClock"`
	Type         StatusType `json:"type"`
}

type StatusType struct {
	Name        string `json:"name"`
	State       string `json:"state"`
	ShortDetail string `json:"shortDetail"`
}

type Competition struct {
	TimeValid   *bool        `json:"timeValid,omitempty"`
	Broadcasts  []Broadcast  `json:"broadcasts,omitempty"`
	Situation   *Situation   `json:"situation,omitempty"`
	Competitors []Competitor `json:"competitors"`
}

type Broadcast struct {
	Names []string `json:"names"`
}

type Situation struct {
	Possession            string    `json:"possession,omitempty"`
	ShortDownDistanceText string    `json:"shortDownDistanceText,omitempty"`
	PossessionText        string    `json:"possessionText,omitempty"`
	IsRedZone             bool      `json:"isRedZone,omitempty"`
	HomeTimeouts          *int      `json:"homeTimeouts,omitempty"`
	AwayTimeouts          *int      `json:"awayTimeouts,omitempty"`
	LastPlay              *LastPlay `json:"lastPlay,omitempty"`
}

type LastPlay struct {
	ID   string   `json:"id"`
	Text string   `json:"text"`
	Type PlayType `json:"type"`
	Team *TeamRef `json:"team,omitempty"`
}

type PlayType struct {
	Text string `json:"text"`
}

type TeamRef struct {
	ID string `json:"id"`
}

type Competitor struct {
	ID       string   `json:"id"`
	HomeAway string   `json:"homeAway"`
	Score    string   `json:"score"`
	Records  []Record `json:"records,omitempty"`
	Team     Team     `json:"team"`
}

type Record struct {
	Summary string `json:"summary"`
}

type Team struct {
	Abbreviation string `json:"abbreviation"`
}

func parseBoard(data []byte) (*Board, error) {
	var board Board
	if err := json.Unmarshal(data, &board); err != nil {
		return nil, err
	}
	for i := range board.Events {
		for j := range board.Events[i].Competitions {
			trim(&board.Events[i].Competitions[j])
		}
	}
	return &board, nil
}

func trim(competition *Competition) {
	if len(competition.Broadcasts) > 1 {
		competition.Broadcasts = competition.Broadcasts[:1]
	}
	for i := range competition.Competitors {
		if records := competition.Competitors[i].Records; len(records) > 1 {
			competition.Competitors[i].Records = records[:1]
		}
	}
}

func (b *Board) live() int {
	count := 0
	for _, event := range b.Events {
		if event.Status.Type.State == "in" {
			count++
		}
	}
	return count
}

func seconds(clock string) int {
	minutes, rest, found := strings.Cut(clock, ":")
	if !found {
		minutes, rest = "0", clock
	}
	whole, _, _ := strings.Cut(rest, ".")
	m, _ := strconv.Atoi(minutes)
	s, _ := strconv.Atoi(whole)
	return m*60 + s
}

var phases = map[string]int{"pre": 0, "in": 1, "post": 2}

const behindSeconds = 20

func (b *Board) behind(other *Board) bool {
	mine := map[string]Status{}
	for _, event := range b.Events {
		mine[event.ID] = event.Status
	}
	for _, event := range other.Events {
		theirs := event.Status
		ours, found := mine[event.ID]
		if !found || phases[theirs.Type.State] > phases[ours.Type.State] {
			return true
		}
		if theirs.Type.State != "in" || ours.Type.State != "in" {
			continue
		}
		if theirs.Period > ours.Period {
			return true
		}
		if theirs.Period == ours.Period && seconds(theirs.DisplayClock)+behindSeconds < seconds(ours.DisplayClock) {
			return true
		}
	}
	return false
}
