package main

import (
	"context"
	"errors"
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
// planner can ask the user questions first; scripted answers or
// --no-interactive keep automation from blocking on a prompt.
func compile(ctx context.Context, args []string, c config.Config) error {
	fs := flag.NewFlagSet("compile", flag.ContinueOnError)
	input := fs.String("i", "", "prompt file")
	output := fs.String("o", "", "output recipe")
	imgPath := fs.String("image", "", "optional reference screenshot PNG")
	basePath := fs.String("base", "", "optional existing recipe to adapt from the natural-language instructions")
	tapePath := fs.String("tape", "", "reference tape whose checkpoints and segments become the recipe's stages")
	answersPath := fs.String("answers", "", "JSON answers to planner questions: an array of answers, or an object keyed by question id")
	noInteractive := fs.Bool("no-interactive", false, "never prompt; unanswered planner questions fail the compilation")
	if e := fs.Parse(args); e != nil {
		return e
	}
	if *input == "" || *output == "" {
		return fmt.Errorf("compile requires -i and -o")
	}
	p := loop.NewPlanner(c)
	if p == nil {
		return fmt.Errorf("configure ALICELOOP_API_KEY or ALICELOOP_BASE_URL to compile tasks")
	}
	b, e := os.ReadFile(*input)
	if e != nil {
		return e
	}
	options := planner.CompileOptions{}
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
	if *tapePath != "" {
		if *basePath != "" {
			return fmt.Errorf("--tape compiles a complete recipe and cannot be combined with --base")
		}
		tape, e := recipe.LoadTape(*tapePath)
		if e != nil {
			return e
		}
		outDir := filepath.Dir(*output)
		framesDir := recipe.FramesDir(*tapePath)
		options.Tape = &planner.TapeCompile{Tape: tape, Dir: framesDir, Path: relativeTo(outDir, *tapePath), FrameRef: func(file string) string {
			return relativeTo(outDir, filepath.Join(framesDir, file))
		}}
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
	r, e := p.CompileWithOptions(ctx, string(b), options)
	if usage.Requests > 0 {
		fmt.Println("Planner usage:", usage)
	}
	if e != nil {
		var needs *planner.CompilationNeedsInputError
		if errors.As(e, &needs) {
			fmt.Fprint(os.Stderr, formatNeedsInput(needs))
			return fmt.Errorf("compile needs input")
		}
		return e
	}
	if e = recipe.Save(*output, r); e != nil {
		return e
	}
	fmt.Println("Validated recipe written to", *output)
	printPlan(os.Stdout, r.TrackPlan(0, 0, false))
	return nil
}

// relativeTo stores tape paths relative to the recipe so the pair can move
// together; an unrelated location falls back to an absolute path.
func relativeTo(base, target string) string {
	if rel, err := filepath.Rel(base, target); err == nil {
		return filepath.ToSlash(rel)
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return filepath.ToSlash(target)
	}
	return filepath.ToSlash(abs)
}

// formatNeedsInput lays out the planner's reason and each missing item on its
// own line, since the model's lists run long.
func formatNeedsInput(needs *planner.CompilationNeedsInputError) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\nCompile needs input: %s\n", strings.TrimSpace(needs.Reason))
	if len(needs.Missing) > 0 {
		b.WriteString("Missing:\n")
		for _, item := range needs.Missing {
			fmt.Fprintf(&b, "  - %s\n", strings.TrimSpace(item))
		}
	}
	if len(needs.Questions) > 0 {
		b.WriteString("Answer with --answers FILE (a JSON object keyed by question id), or run compile in a terminal to be asked.\n")
	} else {
		b.WriteString("Add the listed items to the task description, then compile again.\n")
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
