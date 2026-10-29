package harness

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// Event is what a build reports to its observer (the console) as it goes:
// each model reply ("round", its calls not run yet), each executed call
// ("call", with its result and images), each image a user uploaded
// ("image") and the end ("end"). Counters and caps travel with every event.
type Event struct {
	Kind     string     `json:"kind"`
	Round    *Round     `json:"round,omitempty"`
	Call     *Call      `json:"call,omitempty"`
	Image    *ImageInfo `json:"image,omitempty"`
	Counters Counters   `json:"counters"`
	Caps     CapsView   `json:"caps"`
	Status   string     `json:"status"`
	Cap      string     `json:"cap,omitempty"`
	Reason   string     `json:"reason,omitempty"`
}

// Event kinds.
const (
	EventRound = "round"
	EventCall  = "call"
	EventImage = "image"
	EventEnd   = "end"
)

// CapsView is Caps as JSON.
type CapsView struct {
	BudgetUSD       float64 `json:"budget_usd"`
	MaxToolCalls    int     `json:"max_tool_calls"`
	MaxInputs       int     `json:"max_inputs"`
	TimeoutS        float64 `json:"timeout_s"`
	MaxOutputTokens int     `json:"max_output_tokens"`
}

// View is c as JSON.
func (c Caps) View() CapsView {
	return CapsView{BudgetUSD: c.BudgetUSD, MaxToolCalls: c.MaxToolCalls, MaxInputs: c.MaxInputs, TimeoutS: c.Timeout.Seconds(), MaxOutputTokens: c.MaxOutputTokens}
}

// emit sends one event to the observer. Rounds and calls are copied, so
// the observer may keep them while the loop goes on.
func (b *Build) emit(e Event) {
	if b.observe == nil {
		return
	}
	e.Counters, e.Caps = b.S.Counters, b.caps.View()
	e.Status, e.Cap, e.Reason = b.S.Status, b.S.Cap, b.S.Reason
	if e.Round != nil {
		r := *e.Round
		r.Calls = append([]Call(nil), r.Calls...)
		e.Round = &r
	}
	if e.Call != nil {
		c := *e.Call
		c.Images = append([]string(nil), c.Images...)
		e.Call = &c
	}
	b.observe(e)
}

// upload is an image the user gave, waiting for the loop to store it.
type upload struct {
	img  image.Image
	name string
}

type uploads struct {
	mu      sync.Mutex
	pending []upload
}

var uploadName = regexp.MustCompile(`[^\p{L}\p{N}_.-]+`)

// Upload queues a screenshot the user took. The loop stores it before its
// next request as an image of source "upload:<name>" that is not live:
// ocr, test_node and the other observe tools work on it, but it measures
// and confirms nothing. Upload is safe to call while the loop runs, also
// while it waits for an answer.
func (b *Build) Upload(img image.Image, name string) error {
	if img == nil || img.Bounds().Empty() {
		return errors.New("empty image")
	}
	if b := img.Bounds(); b.Dx() > 8192 || b.Dy() > 8192 {
		return fmt.Errorf("image %dx%d is larger than 8192 pixels on a side", b.Dx(), b.Dy())
	}
	name = shorten(uploadName.ReplaceAllString(name, "_"), 60)
	if name == "" {
		name = "screenshot"
	}
	b.uploads.mu.Lock()
	defer b.uploads.mu.Unlock()
	if len(b.uploads.pending) >= 16 {
		return errors.New("16 uploads are waiting already")
	}
	b.uploads.pending = append(b.uploads.pending, upload{img: img, name: name})
	return nil
}

// storeUploads stores the queued uploads; the loop calls it before each
// request.
func (b *Build) storeUploads() error {
	b.uploads.mu.Lock()
	pending := b.uploads.pending
	b.uploads.pending = nil
	b.uploads.mu.Unlock()
	for _, u := range pending {
		info, err := b.images.add(u.img, "upload:"+u.name, false)
		if err != nil {
			return err
		}
		b.printf("upload %s %dx%d (%s)", info.ID, info.Width, info.Height, u.name)
		b.emit(Event{Kind: EventImage, Image: &info})
	}
	return nil
}

// uploadedImages lists the user's uploads for the status message.
func (b *Build) uploadedImages() []string {
	var out []string
	for _, i := range b.S.Images {
		if name, ok := strings.CutPrefix(i.Source, "upload:"); ok {
			out = append(out, fmt.Sprintf("%s %dx%d (%s)", i.ID, i.Width, i.Height, name))
		}
	}
	return out
}

// Item is one done criterion's subject: an entry, a screen or a node, and
// whether it holds now.
type Item struct {
	Name     string `json:"name"`
	OK       bool   `json:"ok"`
	Evidence string `json:"evidence,omitempty"`
	Image    string `json:"image,omitempty"`
	Note     string `json:"note,omitempty"`
}

// Inspection is a session's state as saved: the recipe, the done report
// and each entry, screen and frame-space node with its verification.
type Inspection struct {
	Session     *Session       `json:"-"`
	Recipe      *recipe.Recipe `json:"recipe"`
	Report      Report         `json:"report"`
	Entries     []Item         `json:"entries"`
	Screens     []Item         `json:"screens"`
	Nodes       []Item         `json:"nodes"`
	Assumptions []Assumption   `json:"assumptions"`
}

// Inspect reads a session directory and its recipe from disk; it is safe
// while the build runs, because both files are replaced atomically.
func Inspect(sessionDir string) (*Inspection, error) {
	s, err := LoadSession(sessionDir)
	if err != nil {
		return nil, err
	}
	in := &Inspection{Session: s, Entries: []Item{}, Screens: []Item{}, Nodes: []Item{}, Assumptions: s.Assumptions}
	if in.Assumptions == nil {
		in.Assumptions = []Assumption{}
	}
	raw, err := os.ReadFile(filepath.Join(s.RecipeDir, recipe.ManifestFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		var r recipe.Recipe
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, fmt.Errorf("%s: %w", recipe.ManifestFile, err)
		}
		in.Recipe = &r
	}
	in.Report = evaluate(s, in.Recipe)
	r := in.Recipe
	if r == nil {
		return in, nil
	}
	seen := map[string]bool{}
	for _, e := range r.Entries {
		if seen[e.Name] {
			continue
		}
		seen[e.Name] = true
		it := Item{Name: e.Name}
		p, ok := s.Passes[e.Name]
		switch {
		case !ok:
			it.Note = "no passing run"
		case p.Digest != entryDigest(r, e.Name):
			it.Evidence, it.Note = p.Run, "stale: a node it reaches changed"
		case p.ObserveOnly && len(inputNodes(r, e.Name)) > 0:
			it.Evidence, it.Note = p.Run, "passed observe_only only"
		default:
			it.OK, it.Evidence = true, p.Run
		}
		in.Entries = append(in.Entries, it)
	}
	cat := catalogDigest(r)
	for _, sc := range r.Screens {
		c, ok := s.Confirmations["screen:"+sc.Name]
		in.Screens = append(in.Screens, confirmItem(sc.Name, c, ok, cat))
	}
	for _, n := range r.Nodes {
		if needsConfirmation(r, n) {
			c, ok := s.Confirmations["node:"+n.Name]
			in.Nodes = append(in.Nodes, confirmItem(n.Name, c, ok, nodeDigest(r, n.Name)))
		}
	}
	return in, nil
}

func confirmItem(name string, c Confirmation, ok bool, digest string) Item {
	it := Item{Name: name}
	switch {
	case !ok:
		it.Note = "not confirmed on a live frame"
	case c.Digest != digest:
		it.Evidence, it.Image, it.Note = c.Evidence, c.Image, "stale: changed since it was confirmed"
	default:
		it.OK, it.Evidence, it.Image = true, c.Evidence, c.Image
	}
	return it
}
