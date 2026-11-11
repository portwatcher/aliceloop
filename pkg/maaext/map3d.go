package maaext

import (
	"context"
	"errors"
	"image"
	"time"

	"github.com/portwatcher/aliceloop/pkg/map3d"
	"github.com/portwatcher/aliceloop/pkg/node"
)

// Map3D localizes AliceNavigate's frames in a 3D route map through the
// local model service: the leg's Map3DIO. The pool starts one service per
// map on first use and the runner closes it after the run.

// Map3D configures the map's service for this leg and logs every fix to
// the map's live directory, which the console's Map page draws.
func (l *maaLeg) Map3D(ctx context.Context, s node.Map3DSpec) (node.Map3DLocator, error) {
	if l.map3d == nil {
		return nil, errors.New(node.Navigate + " map3d: no model service in this session: set model_python in ~/.aliceloop/config.yaml")
	}
	// a leg written for another build of the map fails before the
	// service starts
	if dir, err := map3d.Dir(l.map3d.Root, s.Map); err != nil {
		return nil, err
	} else if err := map3d.CheckBuild(dir, s.MapBuild); err != nil {
		return nil, err
	}
	client, dir, err := l.map3d.Client(ctx, s.Map)
	if err != nil {
		return nil, err
	}
	if err := client.Configure(ctx, s.Config()); err != nil {
		return nil, err
	}
	log, err := map3d.OpenLiveLog(dir, "")
	if err != nil {
		return nil, err
	}
	l.closers = append(l.closers, log.Close)
	return &liveLocator{client: client, log: log, start: time.Now()}, nil
}

// MapRoute reads the map's reference route.
func (l *maaLeg) MapRoute(name string) ([]map3d.RoutePose, error) {
	root := ""
	if l.map3d != nil {
		root = l.map3d.Root
	}
	dir, err := map3d.Dir(root, name)
	if err != nil {
		return nil, err
	}
	return map3d.LoadRoute(dir)
}

// liveLocator is the service's client with the live log.
type liveLocator struct {
	client *map3d.Client
	log    *map3d.LiveLog
	start  time.Time
}

func (l *liveLocator) Locate(ctx context.Context, img image.Image) (map3d.Fix, error) {
	return l.LocateAt(ctx, img, -1)
}

// LocateAt is Locate with the route time the frame is expected at.
func (l *liveLocator) LocateAt(ctx context.Context, img image.Image, t float64) (map3d.Fix, error) {
	at := time.Now()
	fix, err := l.client.LocateAt(ctx, img, t)
	if err != nil {
		return fix, err
	}
	// The log is the Map page's view; a failed write never stops the leg.
	_ = l.log.Write(map3d.LiveRow{At: at, T: at.Sub(l.start).Seconds(), Source: "navigate",
		RoundMS: float64(time.Since(at).Microseconds()) / 1e3, Fix: fix})
	return fix, nil
}

// legRoute is the route a leg follows: the recipe's attachment, or the
// map3d localizer's reference route.
func (c *Components) legRoute(p node.NavigateParams, io *maaLeg) (node.Route, error) {
	if p.Target.Kind != node.TargetMapRoute {
		return c.Navigation.Route(p.Target.Route)
	}
	poses, err := io.MapRoute(p.Localizer.Map3D.Map)
	if err != nil {
		return node.Route{}, err
	}
	return node.MapRoute(p.Localizer.Map3D.Map, poses, p.Target, p.Localizer.Map3D.CameraArm > 0)
}
