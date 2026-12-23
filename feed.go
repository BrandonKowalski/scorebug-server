package main

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"
)

const (
	pollAddress = "https://site.api.espn.com/apis/site/v2/sports/%/scoreboard"
	checkEvery  = 30 * time.Second
	recheck     = 5 * time.Second
	pollLive    = 5 * time.Second
	maxBackoff  = time.Minute
	settled     = 2 * time.Minute
)

type Feed struct {
	league  string
	hub     *Hub
	mu      sync.Mutex
	pushed  *Board
	strikes int
	drop    context.CancelFunc
}

func (f *Feed) topic() string {
	return "scoreboard-" + strings.ReplaceAll(f.league, "/", "-")
}

func (f *Feed) run(ctx context.Context) {
	go f.poll(ctx)
	backoff := time.Second
	for ctx.Err() == nil {
		started := time.Now()
		connection, cancel := context.WithCancel(ctx)
		f.mu.Lock()
		f.drop = cancel
		f.mu.Unlock()
		err := followPush(connection, f.topic(), f.pushUpdate)
		cancel()
		f.mu.Lock()
		f.pushed = nil
		f.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > settled {
			backoff = time.Second
		}
		log.Printf("push: %v, retrying in %s", err, backoff)
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

func (f *Feed) pushUpdate(board *Board) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pushed == nil {
		log.Printf("push: following %s, %d games, %d live", f.topic(), len(board.Events), board.live())
	}
	f.pushed = board
	if f.strikes < 2 {
		f.hub.publish(board, "push", time.Now())
	}
}

func (f *Feed) polled(board *Board) time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pushed != nil {
		if !f.pushed.behind(board) {
			f.strikes = 0
			f.hub.publish(f.pushed, "push", time.Now())
			return checkEvery
		}
		f.strikes++
		if f.strikes < 2 {
			return recheck
		}
		if f.strikes == 2 {
			log.Print("push: fell behind polling, reconnecting")
			f.drop()
		}
	} else {
		f.strikes = 0
	}
	f.hub.publish(board, "polling", time.Now())
	if board.live() > 0 {
		return pollLive
	}
	return checkEvery
}

func (f *Feed) poll(ctx context.Context) {
	address := strings.Replace(pollAddress, "%", f.league, 1)
	for ctx.Err() == nil {
		wait := recheck
		data, err := fetch(ctx, address)
		var board *Board
		if err == nil {
			board, err = parseBoard(data)
		}
		if err == nil {
			wait = f.polled(board)
		} else if ctx.Err() == nil {
			log.Printf("poll: %v", err)
			f.mu.Lock()
			if f.pushed != nil {
				f.hub.confirm(time.Now())
			}
			f.mu.Unlock()
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}
