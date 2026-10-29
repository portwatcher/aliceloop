package harness

import (
	"errors"

	"github.com/portwatcher/aliceloop/pkg/launch"
)

// GameStore keeps the executable chosen for each game.id in games.json
// (~/.aliceloop/games.json), so a game is asked for once per machine. It is
// the file `run - RECIPE` reads (launch.Games), in the same format.
type GameStore struct {
	Path string
}

// Get returns the stored executable of a game, if any.
func (g *GameStore) Get(id string) (string, error) {
	if g == nil {
		return "", nil
	}
	return launch.Games{Path: g.Path}.Remembered(id)
}

// Set stores exe for a game.
func (g *GameStore) Set(id, exe string) error {
	if g == nil {
		return errors.New("no games store")
	}
	return launch.Games{Path: g.Path}.Remember(id, exe)
}
