package harness

import (
	"context"
	"errors"
	"image"

	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// Backend is the live side of a build: the game window (or the simulator)
// behind a controller, and the recognition engine the recipe will run on.
// pkg/harness/maabackend implements it with MaaFramework; tests use a fake.
// Coordinates are the recipe's client pixels, the frames Capture returns.
type Backend interface {
	// Connect attaches the controller to the window whose title contains
	// title and returns it once a first frame was captured.
	Connect(ctx context.Context, title string) (Window, error)
	Capture(ctx context.Context) (image.Image, error)
	Click(ctx context.Context, x, y int) error
	Key(ctx context.Context, key string) error
	Scroll(ctx context.Context, x, y, notches int) error
	KeyHold(ctx context.Context, key string, ms int) error
	// Drag presses the left button (a touch) at x1, y1, moves to x2, y2
	// over ms milliseconds and releases there.
	Drag(ctx context.Context, x1, y1, x2, y2, ms int) error
	// Reload loads the recipe directory into the recognition engine; the
	// harness calls it before recognizing or running after the recipe
	// changed on disk.
	Reload(ctx context.Context, dir string) error
	// Recognize runs one ad-hoc recognition on img.
	Recognize(ctx context.Context, img image.Image, r recipe.Recognition) (Recognized, error)
	// MatchFeatures runs FeatureMatch of template on scene with the
	// detector, asking for count keypoints and ignoring pure green
	// template pixels, best hit first: the matcher a minimap leg uses.
	MatchFeatures(ctx context.Context, template, scene image.Image, detector string, count int) ([]nav.FeatureHit, error)
	// TestNodes runs recognition nodes of the loaded recipe on img.
	TestNodes(ctx context.Context, img image.Image, nodes []string) ([]NodeResult, error)
	// Classify names img's screen in the loaded recipe's catalog: a screen,
	// "unknown" or "ambiguous".
	Classify(ctx context.Context, img image.Image) (string, error)
	// RunEntry runs one entry of the loaded recipe live, with its evidence
	// (events, frames, Maa's log) in run. With stopOnBlocker an unresolved
	// blocker fails the run at once instead of pausing.
	RunEntry(ctx context.Context, entry string, stopOnBlocker bool, run *evidence.Run) (EntryRun, error)
	Close() error
}

// A backend whose operations end in native code that ignores contexts
// (MaaFramework's waits) abandons an operation when its context ends or
// its bound passes. ErrBackendTimeout reports the bound; ErrBackendBusy
// refuses later operations while the abandoned one has not returned.
var (
	ErrBackendTimeout = errors.New("backend operation timed out")
	ErrBackendBusy    = errors.New("an abandoned backend operation is still running")
)

// ErrNotConnected is returned by live operations before Connect.
var ErrNotConnected = errors.New("no window connected: call find_window first")

// Window is the connected target.
type Window struct {
	Title  string `json:"title"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// Hit is one result of a recognition: its box and what the algorithm
// reports with it.
type Hit struct {
	Box   [4]int  `json:"box"`
	Text  string  `json:"text,omitempty"`
	Score float64 `json:"score,omitempty"`
	Count int     `json:"count,omitempty"`
}

// Recognized is an ad-hoc recognition's outcome: whether it hit and the
// filtered results (for OCR the texts that matched expected, or all texts
// without it).
type Recognized struct {
	Hit  bool  `json:"hit"`
	Hits []Hit `json:"hits"`
}

// NodeResult is a recipe node's recognition on one frame.
type NodeResult struct {
	Node string `json:"node"`
	Hit  bool   `json:"hit"`
	Hits []Hit  `json:"hits,omitempty"`
	// Screen is AliceScreen's classification when the node is one.
	Screen string `json:"screen,omitempty"`
	Error  string `json:"error,omitempty"`
}

// EntryRun is what one live run of an entry reports. The harness reads
// the screens, events and frames from the run's evidence itself.
type EntryRun struct {
	Success    bool        `json:"success"`
	Status     string      `json:"status,omitempty"`
	Error      string      `json:"error,omitempty"`
	FailedNode string      `json:"failed_node,omitempty"`
	FailedKind string      `json:"failed_kind,omitempty"`
	FailedText string      `json:"failed_text,omitempty"`
	Nodes      []EntryNode `json:"nodes,omitempty"`
}

// EntryNode is one executed node of a run (task.json).
type EntryNode struct {
	Name     string `json:"name"`
	Hit      bool   `json:"hit"`
	Action   string `json:"action,omitempty"`
	ActionOK bool   `json:"action_ok"`
}
