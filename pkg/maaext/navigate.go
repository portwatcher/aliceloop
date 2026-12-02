package maaext

import (
	"context"
	"errors"
	"fmt"
	"image"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/adb"
	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/map3d"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/node"
)

// NavigationData resolves AliceNavigate's per-game references.
type NavigationData interface {
	Route(id string) (node.Route, error)
	// MapFrame and WorldMap serve the minimap localizer: a map_frame
	// attachment and its world_map image, decoded once per session.
	MapFrame(id string) (node.MapFrame, error)
	WorldMap(id string) (image.Image, error)
	// Android selects Android key codes for steering input; otherwise
	// steering sends Windows virtual-key codes.
	Android() bool
}

type navigateDetail struct {
	Result node.LegResult `json:"result"`
}

// navigate is AliceNavigate. The pipeline is blocked for the whole leg;
// every observation is a fresh controller capture.
func (c *Components) navigate(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	defer c.noteAction(arg.CurrentTaskName)
	var p node.NavigateParams
	err := decode(arg.CustomActionParam, &p)
	if err == nil {
		c.calibrate(arg.CurrentTaskName, &p)
		err = p.Validate()
	}
	// a hud_marker leg steers by the screen alone: no route or map data
	marker := err == nil && p.Target.Kind == node.TargetHUDMarker
	if err == nil && c.Navigation == nil && !marker {
		err = errors.New("no navigation data is configured for this session")
	}
	var route node.Route
	io := &maaLeg{ctx: ctx, data: c.Navigation, map3d: c.Map3D, android: c.Android}
	if err == nil && c.Navigation != nil {
		io.android = c.Navigation.Android()
	}
	if err == nil && (p.Steering == nav.SteeringFollow || marker) {
		defer io.close()
		run := c.followLeg
		if marker {
			run = c.markerLeg
		}
		err := run(arg.CurrentTaskName, p, io)
		var ran ranError
		if err != nil && !errors.As(err, &ran) {
			// failed before its loop: say why, as a leg failing to start does
			c.record(node.Navigate, arg.CurrentTaskName, false, nil, err, nil)
		}
		return err == nil
	}
	if err == nil {
		route, err = c.legRoute(p, io)
	}
	if err != nil {
		c.record(node.Navigate, arg.CurrentTaskName, false, nil, err, nil)
		return false
	}
	defer io.close()
	result, err := node.RunLeg(c.context(), p, route, io, func(s node.LegStep) {
		c.record(node.Navigate+".step", arg.CurrentTaskName, true, s, nil, nil)
	})
	c.record(node.Navigate, arg.CurrentTaskName, err == nil, navigateDetail{Result: node.LegResult{Reached: result.Reached}}, err, io.lastFrame)
	return err == nil
}

// maaLeg implements node.LegIO through the tasker's controller and recipe
// nodes, and node.MapIO through the recipe's map attachments and Maa's
// FeatureMatch.
type maaLeg struct {
	ctx       *maa.Context
	data      NavigationData
	android   bool
	lastFrame image.Image
	// map3d serves map3d legs; closers end what the leg opened.
	map3d   *map3d.Pool
	closers []func() error
}

func (l *maaLeg) close() {
	for _, c := range l.closers {
		_ = c()
	}
}

func (l *maaLeg) MapFrame(id string) (node.MapFrame, error) { return l.data.MapFrame(id) }

func (l *maaLeg) WorldMap(id string) (image.Image, error) { return l.data.WorldMap(id) }

func (l *maaLeg) FeatureMatcher(detector string, minInliers int) nav.FeatureMatcher {
	return featureMatcher{ctx: l.ctx, detector: detector, count: minInliers}
}

// FindTemplate is the minimap anchor's TemplateMatch of a recipe template
// (a name under image/) on the frame.
func (l *maaLeg) FindTemplate(img image.Image, template string, threshold float64) (image.Rectangle, bool, error) {
	b := img.Bounds()
	d, err := l.ctx.RunRecognitionDirect(maa.RecognitionTypeTemplateMatch, &maa.TemplateMatchParam{
		ROI:       maa.NewTargetRect(maa.Rect{0, 0, b.Dx(), b.Dy()}),
		Template:  maa.StringList{template},
		Threshold: []float64{threshold},
		OrderBy:   maa.TemplateMatchOrderByScore,
	}, img)
	if err != nil || d == nil || !d.Hit {
		return image.Rectangle{}, false, err
	}
	return image.Rect(d.Box.X(), d.Box.Y(), d.Box.X()+d.Box.Width(), d.Box.Y()+d.Box.Height()), true, nil
}

func (l *maaLeg) Observe(_ context.Context, readings []node.Reading) (nav.Frame, time.Time, error) {
	img, err := freshFrame(l.ctx)
	if err != nil {
		return nav.Frame{}, time.Time{}, err
	}
	at := time.Now()
	l.lastFrame = img
	f := nav.Frame{Image: img, Readings: map[string]string{}, Blocks: map[string][]bridge.TextBlock{}}
	o := frameObserver{l.ctx, img}
	for _, r := range readings {
		obs, err := o.Observe(r.Node)
		if err != nil {
			return f, at, fmt.Errorf("reading %s: %w", r.Name, err)
		}
		f.Readings[r.Name] = obs.Value(r.Kind)
		for _, b := range obs.Boxes {
			f.Blocks[r.Name] = append(f.Blocks[r.Name], bridge.TextBlock{Text: b.Text, Confidence: 1, X: b.X, Y: b.Y, W: b.W, H: b.H})
		}
	}
	return f, at, nil
}

// Reflex runs the first handler whose recognition hits as a sub-task; its
// own next chain closes the popup.
func (l *maaLeg) Reflex(_ context.Context, f nav.Frame, nodes []string) (string, error) {
	for _, name := range nodes {
		d, err := l.ctx.RunRecognition(name, f.Image)
		if err != nil {
			return "", fmt.Errorf("reflex %s: %w", name, err)
		}
		if d == nil || !d.Hit {
			continue
		}
		if err := l.runTask(name); err != nil {
			return "", fmt.Errorf("reflex %s: %w", name, err)
		}
		return name, nil
	}
	return "", nil
}

func (l *maaLeg) Arrive(_ context.Context, w node.RouteWaypoint) error {
	if w.Action == "" {
		return nil
	}
	return l.runTask(w.Action)
}

func (l *maaLeg) runTask(name string) error {
	detail, err := l.ctx.RunTask(name)
	if err != nil {
		return err
	}
	if detail == nil || !detail.Status.Success() {
		return fmt.Errorf("sub-task %s did not succeed", name)
	}
	return nil
}

// Execute sends ground steering's macro: key holds, key taps, relative
// mouse moves and waits. Held keys are released even when the leg is
// canceled mid-hold.
func (l *maaLeg) Execute(ctx context.Context, c nav.Choice) error {
	ctrl := l.ctx.GetTasker().GetController()
	if ctrl == nil {
		return errors.New("no controller bound")
	}
	for _, s := range c.Steps {
		var err error
		switch s.Action {
		case "key_hold":
			err = l.hold(ctx, ctrl, s.Key, s.DurationMS)
		case "key_tap":
			for i := 0; i < max(1, s.Repeat) && err == nil; i++ {
				if i > 0 {
					err = bridge.Wait(ctx, time.Duration(s.IntervalMS)*time.Millisecond)
				}
				if err == nil {
					err = l.key(ctrl, s.Key, ctrl.PostClickKey)
				}
			}
		case "key_down":
			err = l.key(ctrl, s.Key, ctrl.PostKeyDown)
		case "key_up":
			err = l.key(ctrl, s.Key, ctrl.PostKeyUp)
		case "mouse_move_rel":
			err = wait(ctrl.PostRelativeMove(int32(s.DX), int32(s.DY)))
		case "wait":
			err = bridge.Wait(ctx, time.Duration(s.DurationMS)*time.Millisecond)
		default:
			err = fmt.Errorf("steering step %s is not supported by the Maa leg", s.Action)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (l *maaLeg) hold(ctx context.Context, ctrl *maa.Controller, key string, ms int) error {
	if err := l.key(ctrl, key, ctrl.PostKeyDown); err != nil {
		return err
	}
	held := bridge.Wait(ctx, time.Duration(ms)*time.Millisecond)
	return errors.Join(held, l.key(ctrl, key, ctrl.PostKeyUp))
}

func (l *maaLeg) key(ctrl *maa.Controller, key string, post func(int32) (*maa.Job, error)) error {
	lookup := win32.KeyCode
	if l.android {
		lookup = adb.KeyCode
	}
	code, err := lookup(key)
	if err != nil {
		return err
	}
	return wait(post(int32(code)))
}

func wait(job *maa.Job, err error) error {
	if err != nil {
		return err
	}
	if !job.Wait().Success() {
		return fmt.Errorf("controller input failed: %v", job.Error())
	}
	return nil
}

// calibrate puts the machine's calibration in place of the leg's values
// and records what it changed.
func (c *Components) calibrate(task string, p *node.NavigateParams) {
	if c.Calibration == nil {
		return
	}
	if changed := p.Calibrate(*c.Calibration); len(changed) > 0 {
		c.record(node.Navigate+".calibration", task, true, map[string]any{"game": c.Calibration.Game, "changed": changed}, nil, nil)
	}
}
