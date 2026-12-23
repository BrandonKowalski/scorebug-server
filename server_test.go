package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

const game = "s:20~l:28~e:401873131"

func fixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/live.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func boardOf(t *testing.T) *Board {
	t.Helper()
	board, err := parseBoard(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	return board
}

func eventOf(t *testing.T, board *Board, id string) *Event {
	t.Helper()
	for i := range board.Events {
		if board.Events[i].ID == id {
			return &board.Events[i]
		}
	}
	t.Fatalf("no game %s", id)
	return nil
}

func TestAppliesPushedChanges(t *testing.T) {
	var raw map[string]any
	if err := json.Unmarshal(fixture(t), &raw); err != nil {
		t.Fatal(err)
	}
	err := applyAll(raw, []Operation{
		{"replace", game + "/status/displayClock", "3:33"},
		{"replace", game + "/competitions/0/competitors/0/score", "27"},
		{"remove", game + "/competitions/0/situation/shortDownDistanceText", nil},
		{"add", game + "/competitions/0/broadcasts/0", map[string]any{"names": []any{"FOX"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(raw)
	board, err := parseBoard(data)
	if err != nil {
		t.Fatal(err)
	}
	event := eventOf(t, board, "401873131")
	competition := event.Competitions[0]
	if event.Status.DisplayClock != "3:33" || competition.Competitors[0].Score != "27" {
		t.Fatalf("got %+v", event)
	}
	if competition.Situation.ShortDownDistanceText != "" || competition.Broadcasts[0].Names[0] != "FOX" {
		t.Fatalf("got %+v", competition)
	}
}

func TestReportsUpdatesThatDoNotFit(t *testing.T) {
	for _, operation := range []Operation{
		{"replace", "s:20~l:28~e:999/status/period", 1},
		{"move", game + "/status/period", 1},
		{"replace", game + "/competitions/0/competitors/7/score", "1"},
		{"replace", game, 1},
	} {
		var raw map[string]any
		json.Unmarshal(fixture(t), &raw)
		if applyAll(raw, []Operation{operation}) == nil {
			t.Errorf("%s %s was accepted", operation.Op, operation.Path)
		}
	}
}

func TestNoticesWhenPushFallsBehind(t *testing.T) {
	ours, theirs := boardOf(t), boardOf(t)
	if ours.behind(theirs) {
		t.Fatal("equal boards are not behind")
	}
	eventOf(t, theirs, "401873131").Status.DisplayClock = "3:40"
	if !ours.behind(theirs) || theirs.behind(ours) {
		t.Fatal("expected only the older clock to be behind")
	}
}

func TestDistrustsPushAfterTwoStrikes(t *testing.T) {
	hub := newHub(0)
	dropped := 0
	feed := &Feed{hub: hub, drop: func() { dropped++ }}
	feed.pushUpdate(boardOf(t))
	newer := boardOf(t)
	eventOf(t, newer, "401873131").Status.DisplayClock = "3:00"
	if feed.polled(newer); hub.source != "push" || dropped != 0 {
		t.Fatal("one strike should not switch")
	}
	if feed.polled(newer); hub.source != "polling" || dropped != 1 {
		t.Fatal("two strikes should switch and reconnect")
	}
	feed.pushUpdate(newer)
	if feed.polled(newer); hub.source != "push" {
		t.Fatal("push should be trusted again once it catches up")
	}
}

func TestHoldsUpdatesForTheTVDelay(t *testing.T) {
	start := time.Now()
	hub := newHub(10 * time.Second)
	hub.publish(boardOf(t), "push", start)
	first, _ := hub.current(start)
	changed := boardOf(t)
	changed.Events[0].Status.DisplayClock = "9:99"
	hub.publish(changed, "push", start.Add(time.Second))
	hub.tick(start.Add(10 * time.Second))
	if data, _ := hub.current(start); string(data) != string(first) {
		t.Fatal("shown too early")
	}
	hub.tick(start.Add(11 * time.Second))
	if data, _ := hub.current(start); !strings.Contains(string(data), "9:99") {
		t.Fatal("not shown when due")
	}
	hub.publish(boardOf(t), "push", start.Add(12*time.Second))
	hub.setDelay(0, start.Add(12*time.Second))
	if data, _ := hub.current(start); string(data) != string(first) {
		t.Fatal("lowering the delay should catch up at once")
	}
}

type recorder struct {
	names []string
}

func (r *recorder) RoundTrip(request *http.Request) (*http.Response, error) {
	for name := range request.Header {
		r.names = append(r.names, name)
	}
	return nil, errors.New("recorded")
}

func TestSendsTheHeaderCapitalsESPNInsistsOn(t *testing.T) {
	seen := &recorder{}
	request := httptest.NewRequest(http.MethodGet, "https://example.com", nil)
	request.Header.Set("Sec-WebSocket-Key", "x")
	exactHeaders{seen}.RoundTrip(request)
	if !slices.Contains(seen.names, "Sec-WebSocket-Key") || slices.Contains(seen.names, "Sec-Websocket-Key") {
		t.Fatalf("sent %v", seen.names)
	}
}

func TestKeepsTheTokenOutOfErrors(t *testing.T) {
	err := dialError(&url.Error{Op: "Get", URL: "https://x/?TrafficManager-Token=secret", Err: errors.New("timed out")})
	if strings.Contains(err.Error(), "secret") || !strings.Contains(err.Error(), "timed out") {
		t.Fatal(err)
	}
}

func TestStopsServingStaleScores(t *testing.T) {
	now := time.Now()
	hub := newHub(0)
	hub.publish(boardOf(t), "push", now)
	if _, ok := hub.current(now.Add(staleAfter - time.Second)); !ok {
		t.Fatal("should still be fresh")
	}
	if _, ok := hub.current(now.Add(staleAfter)); ok {
		t.Fatal("should be stale")
	}
}

func TestStreamsChangesAndSavesTheDelay(t *testing.T) {
	hub := newHub(0)
	dir := t.TempDir()
	server := httptest.NewServer((&Server{hub: hub, dir: dir}).routes())
	defer server.Close()
	reply, err := http.Get(server.URL + "/stream")
	if err != nil || reply.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected no scores yet, got %v %v", reply, err)
	}
	hub.publish(boardOf(t), "push", time.Now())
	reply, err = http.Get(server.URL + "/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer reply.Body.Close()
	lines := bufio.NewScanner(reply.Body)
	lines.Buffer(nil, 1<<20)
	if !lines.Scan() || !strings.Contains(lines.Text(), "3rd \\u0026 7") {
		t.Fatalf("first line was %q", lines.Text())
	}
	changed := boardOf(t)
	changed.Events[4].Status.DisplayClock = "4:01"
	hub.publish(changed, "push", time.Now())
	if !lines.Scan() || !strings.Contains(lines.Text(), "4:01") {
		t.Fatalf("second line was %q", lines.Text())
	}
	for body, want := range map[string]int{`{"delaySeconds":12}`: 200, `{"delaySeconds":999}`: 400, `nope`: 400} {
		request, _ := http.NewRequest(http.MethodPut, server.URL+"/delay", strings.NewReader(body))
		reply, err := http.DefaultClient.Do(request)
		if err != nil || reply.StatusCode != want {
			t.Fatalf("%s: got %v %v", body, reply, err)
		}
	}
	if got := loadSettings(dir).DelaySeconds; got != 12 {
		t.Fatalf("saved %d", got)
	}
}
