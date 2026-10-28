package launch

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Games remembers each game's executable by the recipe's game.id, in one
// JSON file (~/.aliceloop/games.json), so `run - RECIPE` reuses the path
// given once.
type Games struct {
	Path string
}

type gameEntry struct {
	Path    string `json:"path"`
	Updated string `json:"updated"`
}

// Remembered is the path saved for id, or "".
func (g Games) Remembered(id string) (string, error) {
	all, err := g.load()
	return all[id].Path, err
}

// Resolve returns the executable for the GAME argument: "-" is the path
// remembered for id; any other value must be an existing file and is
// remembered as an absolute path.
func (g Games) Resolve(id, arg string) (string, error) {
	if arg == "-" {
		path, err := g.Remembered(id)
		if err != nil {
			return "", err
		}
		if path == "" {
			return "", fmt.Errorf("no executable remembered for %s in %s: give the game's path once instead of -", id, g.Path)
		}
		return path, nil
	}
	path, err := filepath.Abs(arg)
	if err != nil {
		return "", err
	}
	if err := checkExecutable(path); err != nil {
		return "", err
	}
	return path, g.remember(id, path)
}

func (g Games) load() (map[string]gameEntry, error) {
	all := map[string]gameEntry{}
	raw, err := os.ReadFile(g.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return all, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, fmt.Errorf("%s: %w", g.Path, err)
	}
	return all, nil
}

func (g Games) remember(id, path string) error {
	all, err := g.load()
	if err != nil {
		return err
	}
	if all[id].Path == path {
		return nil
	}
	all[id] = gameEntry{Path: path, Updated: time.Now().UTC().Format(time.RFC3339)}
	raw, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(g.Path), 0o700); err != nil {
		return err
	}
	tmp := g.Path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, g.Path)
}
