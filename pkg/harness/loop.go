package harness

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/spend"
	"github.com/portwatcher/aliceloop/pkg/transport"
)

var errTimeoutCap = errors.New("the cook's --timeout ran out")

// Window bounds: the newest rounds travel in full; when windowMax rounds
// are in full, the oldest windowStep move into the summary at once, so the
// request prefix stays stable between moves.
const (
	windowMax  = 16
	windowStep = 8
)

// Run drives the loop until the build ends and returns its status. The
// session is saved after every model reply and every tool call, and
// cook.json is written at the end.
func (b *Build) Run(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeoutCause(transport.WithSpendGuard(ctx, b.guard), b.caps.Timeout, errTimeoutCap)
	defer cancel()
	defer func() {
		b.S.Counters.WallSeconds += time.Since(b.started).Seconds()
		b.S.save(b.Dir)
	}()
	b.printf("cook session %s (%s)", b.S.ID, b.Dir)
	if b.resumed && b.S.Window != "" {
		// The controller does not survive a restart; reconnect to the
		// window the build had, or leave it to find_window.
		if w, err := b.backend.Connect(ctx, b.S.Window); err != nil {
			b.printf("resume: window %q not found (%v); the model must call find_window", b.S.Window, err)
			b.S.Window = ""
		} else {
			b.printf("resume: reconnected to %s %dx%d", w.Title, w.Width, w.Height)
			if _, err := b.scaleFrames(ctx); err != nil {
				b.printf("resume: %v", err)
			}
		}
	}
	for !b.finished {
		if report := b.done(); report.Verified && b.recipe != nil {
			b.end(StatusVerified, "", "every done criterion holds")
			break
		}
		if capName := b.capReached(); capName != "" {
			b.end(StatusCapped, capName, "")
			break
		}
		if err := b.round(ctx); err != nil {
			b.endOnError(ctx, err)
			break
		}
	}
	report := b.done()
	b.printf("cook %s%s: %s", b.S.Status, capSuffix(b.S.Cap), firstNonEmpty(b.S.Reason, report.String()))
	err := b.S.save(b.Dir)
	if err == nil {
		err = b.writeRecord(report)
	}
	b.emit(Event{Kind: EventEnd})
	return b.S.Status, err
}

func capSuffix(c string) string {
	if c == "" {
		return ""
	}
	return " (" + c + ")"
}

// end records the outcome; the loop stops before its next step.
func (b *Build) end(status, capName, reason string) {
	b.S.Status, b.S.Cap, b.S.Reason = status, capName, reason
	b.finished = true
}

func (b *Build) endOnError(ctx context.Context, err error) {
	switch {
	case errors.Is(context.Cause(ctx), errTimeoutCap):
		b.end(StatusCapped, CapTimeout, "")
	case errors.Is(err, spend.ErrBudget):
		b.end(StatusCapped, CapBudget, err.Error())
	case ctx.Err() != nil:
		b.end(StatusStopped, "", "interrupted")
	default:
		b.end(StatusStopped, "", err.Error())
	}
}

// capReached names the first reached cap, or "".
func (b *Build) capReached() string {
	switch {
	case b.S.Counters.ToolCalls >= b.caps.MaxToolCalls:
		return CapToolCalls
	case b.S.Counters.SpentUSD >= b.caps.BudgetUSD:
		return CapBudget
	}
	return ""
}

// round sends one request and executes the calls it returns.
func (b *Build) round(ctx context.Context) error {
	if err := b.storeUploads(); err != nil {
		return err
	}
	if len(b.S.Rounds)-b.S.WindowStart >= windowMax {
		b.S.WindowStart += windowStep
	}
	req, err := b.request()
	if err != nil {
		return err
	}
	before, _ := b.guard.Snapshot(ctx)
	reply, turnErr := b.model.Turn(ctx, req)
	after, snapErr := b.guard.Snapshot(context.WithoutCancel(ctx))
	cost := 0.0
	if snapErr == nil {
		cost = after.ChargedUSD - before.ChargedUSD
	}
	b.S.Counters.SpentUSD += cost
	b.S.Counters.Requests++
	if turnErr != nil {
		b.printf("request failed after $%.4f: %v", cost, turnErr)
		return turnErr
	}
	round := Round{N: len(b.S.Rounds) + 1, At: time.Now().UTC(), Text: reply.Text, Usage: reply.Usage, SpendUSD: cost}
	seq := b.S.lastCall()
	for _, c := range reply.Calls {
		seq++
		round.Calls = append(round.Calls, Call{ID: c.ID, Seq: seq, Name: c.Name, Args: c.Arguments})
	}
	b.S.Rounds = append(b.S.Rounds, round)
	if err := b.S.save(b.Dir); err != nil {
		return err
	}
	r := &b.S.Rounds[len(b.S.Rounds)-1]
	b.emit(Event{Kind: EventRound, Round: r})
	if text := strings.TrimSpace(reply.Text); text != "" {
		b.printf("r%02d model: %s", r.N, shorten(text, 160))
	}
	if len(r.Calls) == 0 {
		b.end(StatusStopped, "", "the model replied without a tool call: "+shorten(reply.Text, 300))
		return nil
	}
	for i := range r.Calls {
		c := &r.Calls[i]
		if b.finished || b.capReached() != "" {
			c.Executed, c.Refused = true, true
			c.Result = `{"refused":"not executed: the cook ended before this call"}`
			c.Summary = "not executed"
			continue
		}
		b.show = nil
		err := b.execute(ctx, c)
		c.Images = b.show
		b.S.Counters.ToolCalls++
		b.record(*c)
		b.emit(Event{Kind: EventCall, Call: c})
		spent := ""
		if i == 0 {
			spent = fmt.Sprintf("  round $%.4f", r.SpendUSD)
		}
		b.printf("r%02d #%04d %s %s → %s%s  · $%.2f/$%.2f · calls %d/%d · inputs %d/%d", r.N, c.Seq, c.Name, shorten(c.Args, 70), shorten(c.Summary, 110), spent,
			b.S.Counters.SpentUSD, b.caps.BudgetUSD, b.S.Counters.ToolCalls, b.caps.MaxToolCalls, b.S.Counters.Inputs, b.caps.MaxInputs)
		if saveErr := b.S.save(b.Dir); saveErr != nil {
			return saveErr
		}
		if err != nil {
			return err
		}
		if b.S.Counters.Inputs >= b.caps.MaxInputs && b.caps.MaxInputs > 0 && b.isInput(c.Name) {
			b.end(StatusCapped, CapInputs, "")
		}
	}
	return nil
}

// isInput says whether a tool is one the input gate covers: every tool that
// counts against --max-inputs, a stitch's pans included.
func (b *Build) isInput(name string) bool {
	t := b.byName[name]
	return t != nil && t.input
}

// request assembles the next model request (docs/contract.md C2).
func (b *Build) request() (transport.TurnRequest, error) {
	req := transport.TurnRequest{System: Guide, Tools: b.functionTools(), MaxOutputTokens: b.caps.MaxOutputTokens}
	task := b.S.TaskBook
	if strings.TrimSpace(task) == "" {
		task = "(no task book was given: ask the user what the recipe should do)"
	}
	if b.S.From != nil {
		req.System += deriveGuide
		task = fmt.Sprintf("Derive this recipe from %s and change what follows.\n%s", b.S.From.Name, task)
	}
	if len(b.S.Imported) > 0 {
		req.System += reviseGuide
	}
	first := transport.TurnMessage{Role: "user", Text: fmt.Sprintf("Task book:\n%s\n\nRecipe directory: %s%s", task, b.S.RecipeDir, b.attachmentsText())}
	if len(b.S.Rounds) == 0 {
		// Attached reference images travel with the first request; later
		// the model fetches them by id with show_image.
		for _, a := range b.S.Attachments {
			if a.Kind == AttachImage && a.Stored != "" {
				img, err := b.turnImage(a.Stored)
				if err != nil {
					return req, err
				}
				first.Images = append(first.Images, img)
			}
		}
	}
	req.Messages = append(req.Messages, first)
	if b.S.WindowStart > 0 {
		var lines []string
		for _, r := range b.S.Rounds[:b.S.WindowStart] {
			for _, c := range r.Calls {
				lines = append(lines, fmt.Sprintf("r%02d %s %s %s → %s", r.N, c.Evidence(), c.Name, shorten(c.Args, 120), shorten(c.Summary, 160)))
			}
		}
		req.Messages = append(req.Messages, transport.TurnMessage{Role: "user", Text: "Earlier rounds, one line per call (their images can be shown again with show_image):\n" + strings.Join(lines, "\n")})
	}
	window := b.S.Rounds[b.S.WindowStart:]
	// Pixels travel only for the two newest image-bearing rounds.
	withImages := map[int]bool{}
	for i := len(window) - 1; i >= 0 && len(withImages) < 2; i-- {
		for _, c := range window[i].Calls {
			if len(c.Images) > 0 {
				withImages[i] = true
			}
		}
	}
	for i, r := range window {
		calls := make([]transport.ToolCall, len(r.Calls))
		for j, c := range r.Calls {
			calls[j] = transport.ToolCall{ID: c.ID, Name: c.Name, Arguments: c.Args}
		}
		req.Messages = append(req.Messages, transport.TurnMessage{Role: "assistant", Text: r.Text, Calls: calls})
		var imgs []transport.TurnImage
		for _, c := range r.Calls {
			result := c.Result
			if !c.Executed {
				result = `{"refused":"not executed"}`
			}
			req.Messages = append(req.Messages, transport.TurnMessage{Role: "tool", CallID: c.ID, Text: result})
			if !withImages[i] {
				continue
			}
			for _, key := range c.Images {
				img, err := b.turnImage(key)
				if err != nil {
					return req, err
				}
				imgs = append(imgs, img)
			}
		}
		if len(imgs) > 0 {
			req.Messages = append(req.Messages, transport.TurnMessage{Role: "user", Text: fmt.Sprintf("Images from round %d:", r.N), Images: imgs})
		}
	}
	req.Messages = append(req.Messages, transport.TurnMessage{Role: "user", Text: b.status()})
	return req, nil
}

// turnImage loads "img-0003" or "img-0003@x,y,w,h" for the model.
func (b *Build) turnImage(key string) (transport.TurnImage, error) {
	id, rect, cropped := strings.Cut(key, "@")
	var crop *[4]int
	if cropped {
		var r [4]int
		if _, err := fmt.Sscanf(rect, "%d,%d,%d,%d", &r[0], &r[1], &r[2], &r[3]); err != nil {
			return transport.TurnImage{}, err
		}
		crop = &r
	}
	url, w, h, err := b.images.dataURL(id, crop)
	if err != nil {
		return transport.TurnImage{}, err
	}
	info, _ := b.images.info(id)
	label := fmt.Sprintf("%s (%s, frame %dx%d, shown at %dx%d; coordinates are full-frame pixels)", id, info.Source, info.Width, info.Height, w, h)
	if crop != nil {
		label = fmt.Sprintf("%s crop %v (frame %dx%d, shown at %dx%d; add the crop's x, y for full-frame pixels)", id, *crop, info.Width, info.Height, w, h)
	}
	return transport.TurnImage{Label: label, DataURL: url}, nil
}
