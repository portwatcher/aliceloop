package harness

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// GameStore keeps the executable chosen for each game.id in games.json
// (~/.aliceloop/games.json), so a game is asked for once per machine.
type GameStore struct {
	Path string
	mu   sync.Mutex
}

// GameRecord is one game's entry.
type GameRecord struct {
	Exe     string    `json:"exe"`
	Updated time.Time `json:"updated"`
}

type gamesFile struct {
	Version int                   `json:"version"`
	Games   map[string]GameRecord `json:"games"`
}

func (g *GameStore) read() (gamesFile, error) {
	f := gamesFile{Version: 1, Games: map[string]GameRecord{}}
	b, err := os.ReadFile(g.Path)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	if err := json.Unmarshal(b, &f); err != nil || f.Version != 1 {
		return f, fmt.Errorf("%s is not a games file: %v", g.Path, err)
	}
	if f.Games == nil {
		f.Games = map[string]GameRecord{}
	}
	return f, nil
}

// Get returns the stored executable of a game, if any.
func (g *GameStore) Get(id string) (string, error) {
	if g == nil {
		return "", nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	f, err := g.read()
	return f.Games[id].Exe, err
}

// Set stores exe for a game.
func (g *GameStore) Set(id, exe string) error {
	if g == nil {
		return errors.New("no games store")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	f, err := g.read()
	if err != nil {
		return err
	}
	f.Games[id] = GameRecord{Exe: exe, Updated: time.Now().UTC()}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(g.Path), 0o700); err != nil {
		return err
	}
	tmp := g.Path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, g.Path)
}
