package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// connection tells the other tokendot commands how to reach the running core.
// It lies in the data directory, readable by the user only.
type connection struct {
	Port    int    `json:"port"`
	Token   string `json:"token"`
	PID     int    `json:"pid"`
	Version string `json:"version"`
}

func connectionPath(dataDir string) string { return filepath.Join(dataDir, "serve.json") }

func (c connection) write(dataDir string) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	// A new file each time: an existing one would keep its permissions.
	tmp, err := os.CreateTemp(dataDir, "serve-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), connectionPath(dataDir))
}

func readConnection(dataDir string) (connection, error) {
	var c connection
	b, err := os.ReadFile(connectionPath(dataDir))
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(b, &c)
}

// remove deletes the file unless a newer process has written its own.
func (c connection) remove(dataDir string) {
	if now, err := readConnection(dataDir); err == nil && now.PID == c.PID {
		_ = os.Remove(connectionPath(dataDir))
	}
}
