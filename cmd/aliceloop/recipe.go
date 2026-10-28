package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

const recipeUsage = "usage: aliceloop recipe check DIR | aliceloop recipe generate DIR"

// recipeCommand checks a recipe directory or regenerates its pipeline.
func recipeCommand(args []string) error {
	if len(args) != 2 {
		return errors.New(recipeUsage)
	}
	switch args[0] {
	case "check":
		l, err := recipe.Load(args[1])
		if err != nil {
			return err
		}
		fmt.Printf("recipe %s (%s): %d nodes, %d screens, %d attachments, %d entries, entry %s\npipeline: %s\n", l.Name, l.Game.Title, len(l.Nodes), len(l.Screens), len(l.Attachments), len(l.Entries), l.Entry,
			filepath.Join(l.Dir, "pipeline", l.Name+".json"))
		return nil
	case "generate":
		return recipeGenerate(args[1])
	}
	return errors.New(recipeUsage)
}

// recipeGenerate rewrites pipeline/<name>.json from a hand-edited
// recipe.json after validating it; Load refuses a stale pipeline.
func recipeGenerate(dir string) error {
	raw, err := os.ReadFile(filepath.Join(dir, recipe.ManifestFile))
	if err != nil {
		return err
	}
	var b recipe.Recipe
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&b); err != nil {
		return fmt.Errorf("%s: %w", recipe.ManifestFile, err)
	}
	if err := b.Write(dir); err != nil {
		return err
	}
	fmt.Println("pipeline:", filepath.Join(dir, "pipeline", b.Name+".json"))
	return nil
}
