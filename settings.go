package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type Settings struct {
	DelaySeconds int `json:"delaySeconds"`
}

const maxDelay = 120

func loadSettings(dir string) Settings {
	var settings Settings
	data, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil || json.Unmarshal(data, &settings) != nil {
		return Settings{}
	}
	settings.DelaySeconds = min(max(settings.DelaySeconds, 0), maxDelay)
	return settings
}

func (s Settings) save(dir string) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path+".new", data, 0o644); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}
