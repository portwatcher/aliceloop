package clarify

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// Console asks on a terminal. Numbers pick options, text is a free answer,
// and an empty line skips the question.
type Console struct {
	In  io.Reader
	Out io.Writer

	reader *bufio.Reader
}

// IsTerminal reports whether prompts can wait for a person on this stream.
func IsTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func (c *Console) Ask(ctx context.Context, req Request) ([]Answer, error) {
	if c.reader == nil {
		c.reader = bufio.NewReader(c.In)
	}
	fmt.Fprintf(c.Out, "\nClarification needed (round %d)", req.Round)
	if req.Reason != "" {
		fmt.Fprintf(c.Out, ": %s", req.Reason)
	}
	fmt.Fprintln(c.Out)
	answers := make([]Answer, 0, len(req.Questions))
	for i, q := range req.Questions {
		a, err := c.askOne(ctx, i+1, len(req.Questions), q)
		if err != nil {
			return nil, err
		}
		answers = append(answers, a)
	}
	return Normalize(req, answers), nil
}

func (c *Console) askOne(ctx context.Context, n, total int, q Question) (Answer, error) {
	header := ""
	if q.Header != "" {
		header = "[" + q.Header + "] "
	}
	fmt.Fprintf(c.Out, "\n%d/%d %s%s\n", n, total, header, q.Question)
	for i, o := range q.Options {
		if o.Description != "" {
			fmt.Fprintf(c.Out, "  %d) %s — %s\n", i+1, o.Label, o.Description)
		} else {
			fmt.Fprintf(c.Out, "  %d) %s\n", i+1, o.Label)
		}
	}
	if q.Kind == KindPath {
		return c.askPath(ctx, q)
	}
	switch {
	case len(q.Options) > 0 && q.MultiSelect:
		fmt.Fprintln(c.Out, "  Enter numbers separated by commas, or type an answer. Empty skips.")
	case len(q.Options) > 0:
		fmt.Fprintln(c.Out, "  Enter one number, or type an answer. Empty skips.")
	default:
		fmt.Fprintln(c.Out, "  Type an answer. Empty skips.")
	}
	for {
		fmt.Fprint(c.Out, "> ")
		line, err := c.readLine(ctx)
		if err != nil {
			return Answer{}, err
		}
		line = strings.TrimSpace(line)
		if line == "" {
			return Answer{ID: q.ID, Skipped: true}, nil
		}
		selected, numeric, ok := pickOptions(q, line)
		if !numeric {
			return Answer{ID: q.ID, Text: line}, nil
		}
		if ok {
			return Answer{ID: q.ID, Selected: selected}, nil
		}
		if q.MultiSelect {
			fmt.Fprintf(c.Out, "  Use numbers 1–%d separated by commas.\n", len(q.Options))
		} else {
			fmt.Fprintf(c.Out, "  Use one number 1–%d.\n", len(q.Options))
		}
	}
}

// askPath re-prompts until the answer names an existing file. Surrounding
// quotes, which Windows' "Copy as path" adds, are removed.
func (c *Console) askPath(ctx context.Context, q Question) (Answer, error) {
	fmt.Fprintln(c.Out, "  Type the full path of the file. Empty skips.")
	for {
		fmt.Fprint(c.Out, "> ")
		line, err := c.readLine(ctx)
		if err != nil {
			return Answer{}, err
		}
		path := strings.Trim(strings.TrimSpace(line), `"'`)
		if path == "" {
			return Answer{ID: q.ID, Skipped: true}, nil
		}
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return Answer{ID: q.ID, Text: path}, nil
		}
		fmt.Fprintf(c.Out, "  No such file: %s\n", path)
	}
}

// pickOptions maps "2" or "1,3" to option labels. It reports whether the input
// was numeric at all, and whether every number was a valid, allowed choice.
func pickOptions(q Question, line string) (labels []string, numeric, ok bool) {
	if len(q.Options) == 0 {
		return nil, false, false
	}
	fields := strings.FieldsFunc(line, func(r rune) bool { return r == ',' || r == ' ' || r == '，' })
	seen := map[int]bool{}
	for _, f := range fields {
		n, err := strconv.Atoi(f)
		if err != nil {
			return nil, false, false
		}
		numeric = true
		if n < 1 || n > len(q.Options) || seen[n] {
			return nil, true, false
		}
		seen[n] = true
		labels = append(labels, q.Options[n-1].Label)
	}
	if !numeric {
		return nil, false, false
	}
	if !q.MultiSelect && len(labels) != 1 {
		return nil, true, false
	}
	return labels, true, true
}

// readLine waits for input without ignoring cancellation. A read left behind
// by cancellation ends with the process, which is the CLI's lifetime anyway.
func (c *Console) readLine(ctx context.Context) (string, error) {
	type result struct {
		line string
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		line, err := c.reader.ReadString('\n')
		if err == io.EOF && line != "" {
			err = nil
		}
		ch <- result{line, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case r := <-ch:
		if r.err == io.EOF {
			return "", fmt.Errorf("input closed before the question was answered")
		}
		return r.line, r.err
	}
}
