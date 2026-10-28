package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"text/tabwriter"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

const recipeUsage = "usage: aliceloop recipe check DIR | generate DIR | pack DIR [-o FILE.zip] | install FILE.zip [--force] | list | remove NAME"

// recipeCommand checks, regenerates, packs, installs, lists or removes
// recipes.
func recipeCommand(args []string) error {
	if len(args) == 0 {
		return errors.New(recipeUsage)
	}
	fs := flag.NewFlagSet("recipe "+args[0], flag.ContinueOnError)
	out := fs.String("o", "", "pack: the zip to write (default NAME.zip)")
	force := fs.Bool("force", false, "install: replace an installed recipe of the same name")
	pos, err := parseInterspersed(fs, args[1:])
	if err != nil {
		return err
	}
	want := map[string]int{"check": 1, "generate": 1, "pack": 1, "install": 1, "list": 0, "remove": 1}
	if n, ok := want[args[0]]; !ok || len(pos) != n {
		return errors.New(recipeUsage)
	}
	switch args[0] {
	case "check":
		l, err := recipe.Load(pos[0])
		if err != nil {
			return err
		}
		fmt.Printf("recipe %s (%s): %d nodes, %d screens, %d attachments, %d entries, entry %s\npipeline: %s\n", l.Name, l.Game.Title, len(l.Nodes), len(l.Screens), len(l.Attachments), len(l.Entries), l.Entry,
			filepath.Join(l.Dir, "pipeline", l.Name+".json"))
		return nil
	case "generate":
		return recipeGenerate(pos[0])
	case "pack":
		return recipePack(pos[0], *out)
	case "install":
		in, err := library().Install(pos[0], *force)
		if err != nil {
			return err
		}
		fmt.Printf("installed %s (%s): %s\n", in.Name, in.Recipe.Game.Title, in.Dir)
		return nil
	case "list":
		return recipeList(os.Stdout)
	}
	if err := library().Remove(pos[0]); err != nil {
		return err
	}
	fmt.Println("removed", pos[0])
	return nil
}

// recipePack writes DIR as a zip, by default NAME.zip in the current
// directory.
func recipePack(dir, out string) error {
	target := out
	if target == "" {
		target = "."
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".aliceloop-pack-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	l, err := recipe.Pack(dir, tmp)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if out == "" {
		out = l.Name + ".zip"
	}
	if err := os.Rename(tmp.Name(), out); err != nil {
		return err
	}
	fmt.Printf("packed %s: %s\n", l.Name, out)
	return nil
}

// recipeList prints the installed recipes.
func recipeList(w io.Writer) error {
	lib := library()
	list, err := lib.List()
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintf(w, "no recipes installed in %s\n", lib.Root)
		return nil
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tGAME\tWINDOW\tENTRIES\tINSTALLED")
	for _, in := range list {
		installed := in.InstalledAt.Local().Format("2006-01-02 15:04")
		if in.Err != nil {
			fmt.Fprintf(tw, "%s\t(invalid: %v)\t\t\t%s\n", in.Name, in.Err, installed)
			continue
		}
		r := in.Recipe
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\n", in.Name, r.Game.Title, r.Game.WindowTitle, len(r.Entries), installed)
	}
	return tw.Flush()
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
