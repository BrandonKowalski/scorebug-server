package main

import (
	_ "embed"
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"
)

//go:embed index.html
var page []byte

const (
	heartbeat    = 5 * time.Second
	writeTimeout = 10 * time.Second
)

type Server struct {
	hub  *Hub
	dir  string
	save sync.Mutex
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, s.hub.status(time.Now()))
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		if _, ok := s.hub.current(time.Now()); !ok {
			http.Error(w, "no fresh scores", http.StatusServiceUnavailable)
		}
	})
	mux.HandleFunc("GET /scoreboard", s.scoreboard)
	mux.HandleFunc("GET /stream", s.stream)
	mux.HandleFunc("PUT /delay", s.setDelay)
	return mux
}

func reply(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(value)
}

func (s *Server) scoreboard(w http.ResponseWriter, _ *http.Request) {
	data, ok := s.hub.current(time.Now())
	if !ok {
		http.Error(w, "no fresh scores", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(data)
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	changed, leave := s.hub.watch()
	defer leave()
	data, ok := s.hub.current(time.Now())
	if !ok {
		http.Error(w, "no fresh scores", http.StatusServiceUnavailable)
		return
	}
	log.Printf("screen %s joined", r.RemoteAddr)
	defer log.Printf("screen %s left", r.RemoteAddr)
	w.Header().Set("Content-Type", "application/x-ndjson")
	control := http.NewResponseController(w)
	beat := time.NewTicker(heartbeat)
	defer beat.Stop()
	for {
		control.SetWriteDeadline(time.Now().Add(writeTimeout))
		if _, err := w.Write(append(data[:len(data):len(data)], '\n')); err != nil || control.Flush() != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-changed:
			data, ok = s.hub.current(time.Now())
		case <-beat.C:
			_, ok = s.hub.current(time.Now())
			data = nil
		}
		if !ok {
			return
		}
	}
}

func (s *Server) setDelay(w http.ResponseWriter, r *http.Request) {
	var settings Settings
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&settings); err != nil {
		http.Error(w, "expected {\"delaySeconds\": 10}", http.StatusBadRequest)
		return
	}
	if settings.DelaySeconds < 0 || settings.DelaySeconds > maxDelay {
		http.Error(w, "delay must be 0 to 120 seconds", http.StatusBadRequest)
		return
	}
	s.save.Lock()
	defer s.save.Unlock()
	if err := settings.save(s.dir); err != nil {
		log.Printf("settings: %v", err)
		http.Error(w, "could not save the delay", http.StatusInternalServerError)
		return
	}
	s.hub.setDelay(time.Duration(settings.DelaySeconds)*time.Second, time.Now())
	reply(w, s.hub.status(time.Now()))
}
