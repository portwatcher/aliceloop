package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/loop"
	"github.com/portwatcher/aliceloop/pkg/planner"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/transport"
)

// compile turns a task description into a validated recipe. On a terminal the
// planner can ask the user questions first; with scripted answers or
// --no-interactive it never waits for a person and records what it assumed
// next to the recipe instead.
func compile(ctx context.Context, args []string, c config.Config) error {
	fs := flag.NewFlagSet("compile", flag.ContinueOnError)
	input := fs.String("i", "", "prompt file")
	output := fs.String("o", "", "output recipe")
	imgPath := fs.String("image", "", "optional reference screenshot PNG")
	basePath := fs.String("base", "", "optional existing recipe to adapt from the natural-language instructions")
	answersPath := fs.String("answers", "", "JSON answers to planner questions: an array of answers, or an object keyed by question id")
	noInteractive := fs.Bool("no-interactive", false, "never prompt; the planner proceeds on recorded assumptions")
	attachDir := fs.String("attach", "", "directory whose manifest.json lists per-game attachments; the planner sees the manifest, never file contents")
	maxOutputTokens := fs.Int("max-output-tokens", planner.DefaultCompileMaxOutputTokens, "maximum tokens per compile response (1..131072, including question and repair rounds)")
	validationRepairRounds := fs.Int("validation-repair-rounds", 0, "additional requests to repair completed but invalid recipe/patch responses (0..3; default off)")
	spendFlags(fs, &c)
	if e := fs.Parse(args); e != nil {
		return e
	}
	if *maxOutputTokens < 1 || *maxOutputTokens > planner.MaxCompileOutputTokens {
		return fmt.Errorf("--max-output-tokens must be in 1..%d", planner.MaxCompileOutputTokens)
	}
	if *validationRepairRounds < 0 || *validationRepairRounds > planner.MaxValidationRepairRounds {
		return fmt.Errorf("--validation-repair-rounds must be in 0..%d", planner.MaxValidationRepairRounds)
	}
	if *input == "" || *output == "" {
		return fmt.Errorf("compile requires -i and -o")
	}
	ctx, reportSpend, e := spendingContext(ctx, fs, c)
	if e != nil {
		return e
	}
	defer reportSpend()
	p := loop.NewPlanner(c)
	if p == nil {
		return fmt.Errorf("configure ALICELOOP_API_KEY or ALICELOOP_BASE_URL to compile tasks")
	}
	b, e := os.ReadFile(*input)
	if e != nil {
		return e
	}
	options := planner.CompileOptions{MaxOutputTokens: *maxOutputTokens, ValidationRepairRounds: *validationRepairRounds}
	if *imgPath != "" {
		if options.Image, e = os.ReadFile(*imgPath); e != nil {
			return e
		}
	}
	if *basePath != "" {
		if options.BaseRecipe, e = recipe.Load(*basePath); e != nil {
			return e
		}
	}
	if *attachDir != "" {
		if options.Attachments, e = loadAttachments(*attachDir, *output); e != nil {
			return e
		}
	}
	switch {
	case *answersPath != "":
		data, e := os.ReadFile(*answersPath)
		if e != nil {
			return e
		}
		answers, e := clarify.ParseAnswers(data)
		if e != nil {
			return fmt.Errorf("read answers: %w", e)
		}
		options.Clarifier = clarify.Scripted{Answers: answers}
	case !*noInteractive && clarify.IsTerminal(os.Stdin):
		options.Clarifier = &clarify.Console{In: os.Stdin, Out: os.Stdout}
	}
	// Report what the compilation spent, failed or not; Chat Completions
	// reports no usage, so nothing is printed for it.
	var usage transport.UsageTotal
	p.OnUsage = usage.Add
	compiled, e := p.CompileTask(ctx, string(b), options)
	if usage.Requests > 0 {
		fmt.Println("Planner usage:", usage)
	}
	if e != nil {
		return e
	}
	if e = recipe.Save(*output, compiled.Recipe); e != nil {
		return e
	}
	fmt.Println("Validated recipe written to", *output)
	// The sidecar is rewritten on every compile, so a stale list never
	// outlives the recipe it describes.
	sidecar := assumptionsPath(*output)
	if e = writeAssumptions(sidecar, compiled.Assumptions); e != nil {
		return e
	}
	fmt.Print(formatAssumptions(compiled.Assumptions, sidecar))
	printPlan(os.Stdout, compiled.Recipe.TrackPlan(0, 0, false))
	return nil
}

// loadAttachments validates an --attach directory and references its files
// relative to the recipe being written, which is how recipe.Load resolves
// template paths.
func loadAttachments(dir, output string) (*planner.Attachments, error) {
	a, err := planner.LoadAttachments(dir)
	if err != nil {
		return nil, err
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	absOut, err := filepath.Abs(filepath.Dir(output))
	if err != nil {
		return nil, err
	}
	if rel, err := filepath.Rel(absOut, absDir); err == nil {
		a.Ref = filepath.ToSlash(rel)
	} else {
		a.Ref = filepath.ToSlash(absDir)
	}
	return a, nil
}

// assumptionsPath puts the list beside the recipe: daily.alice.yaml becomes
// daily.alice.assumptions.json.
func assumptionsPath(output string) string {
	return strings.TrimSuffix(output, filepath.Ext(output)) + ".assumptions.json"
}

func writeAssumptions(path string, assumptions []planner.Assumption) error {
	if assumptions == nil {
		assumptions = []planner.Assumption{}
	}
	data, err := json.MarshalIndent(assumptions, "", "  ")
	if err != nil {
		return err
	}
	return recipe.AtomicWrite(path, append(data, '\n'))
}

// formatAssumptions lists what the planner assumed, one item per line, since
// each one is something the outer loop or the user should check.
func formatAssumptions(assumptions []planner.Assumption, path string) string {
	if len(assumptions) == 0 {
		return "Planner assumptions: none\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Planner assumptions (%d, written to %s):\n", len(assumptions), path)
	for _, a := range assumptions {
		source := a.Basis
		if a.Source != "" {
			source += ", " + a.Source
		}
		fmt.Fprintf(&b, "  - [%s] %s\n        verify: %s\n", source, strings.TrimSpace(a.Assumption), strings.TrimSpace(a.Verify))
	}
	return b.String()
}

// printPlan shows the macro task tracker after compilation and after a run.
func printPlan(w io.Writer, plan []recipe.PlanStatus) {
	if len(plan) == 0 {
		return
	}
	labels := map[string]string{"pending": " ", "in_progress": ">", "completed": "x"}
	fmt.Fprintf(w, "Macro tasks (%d):\n", len(plan))
	for i, row := range plan {
		fmt.Fprintf(w, "  %d. [%s] %s\n", i+1, labels[row.Status], row.Title)
		if row.Evidence != "" {
			fmt.Fprintf(w, "        evidence: %s\n", row.Evidence)
		}
	}
}
