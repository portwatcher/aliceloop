package webui

import (
	"context"
	"fmt"
	"image"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/loop"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// A console can explicitly retain one Windows connection between runs. The
// controller remains bound to the original window and process; the console
// itself never needs administrator privileges. Runs are serialized by Server.
type consoleConnection struct {
	bridge.TargetDriver
	target    recipe.Target
	connected bool
	held      map[string]bool
}

func (c *consoleConnection) Connect(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.connected {
		_, _, err := c.TargetDriver.Screencap(ctx)
		if err != nil && ctx.Err() == nil {
			// A failed probe means the window or helper is gone. A probe that
			// the run's own stop interrupted says nothing about the connection:
			// dropping it there cost the approved helper, and the next run a
			// permission prompt (2026-10-27). The next probe decides.
			c.connected = false
			_ = c.TargetDriver.Close()
			c.held = map[string]bool{}
		}
		return err
	}
	if err := c.TargetDriver.Connect(ctx); err != nil {
		_ = c.TargetDriver.Close()
		return err
	}
	c.connected = true
	return nil
}
func (c *consoleConnection) KeyDown(ctx context.Context, key string) error {
	key = strings.ToUpper(key)
	d, ok := c.TargetDriver.(bridge.KeyToggle)
	if !ok {
		return fmt.Errorf("%s does not support key_down", c.Name())
	}
	if err := d.KeyDown(ctx, key); err != nil {
		return err
	}
	c.held[key] = true
	return nil
}
func (c *consoleConnection) KeyUp(ctx context.Context, key string) error {
	key = strings.ToUpper(key)
	d, ok := c.TargetDriver.(bridge.KeyToggle)
	if !ok {
		return fmt.Errorf("%s does not support key_up", c.Name())
	}
	if err := d.KeyUp(ctx, key); err != nil {
		return err
	}
	delete(c.held, key)
	return nil
}
func (c *consoleConnection) Wheel(ctx context.Context, at *image.Point, notches int) error {
	d, ok := c.TargetDriver.(bridge.WheelInput)
	if !ok {
		return fmt.Errorf("%s does not support wheel", c.Name())
	}
	return d.Wheel(ctx, at, notches)
}
func (c *consoleConnection) InputText(ctx context.Context, text string) error {
	d, ok := c.TargetDriver.(bridge.TextInput)
	if !ok {
		return fmt.Errorf("%s does not support text input", c.Name())
	}
	return d.InputText(ctx, text)
}

// Engine.Close releases run-owned input while retaining the idle connection.
func (c *consoleConnection) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for key := range c.held {
		if err := c.KeyUp(ctx, key); err != nil {
			c.connected = false
			_ = c.TargetDriver.Close()
			return err
		}
	}
	return nil
}
func (c *consoleConnection) disconnect() error {
	_ = c.Close()
	c.connected = false
	return c.TargetDriver.Close()
}

// Caller holds s.mu and has verified that no run is active.
func (s *Server) driverForRun() (bridge.TargetDriver, error) {
	t := s.recipe.Target
	retain := s.KeepConnected && t.Platform == "windows" && t.Driver != "sim"
	if s.connection != nil && (!retain || s.connection.target != t) {
		if err := s.connection.disconnect(); err != nil {
			return nil, err
		}
		s.connection = nil
	}
	if !retain {
		return loop.NewDriver(s.recipe, s.Config, s.PublishLog)
	}
	if s.connection == nil {
		d, err := loop.NewDriver(s.recipe, s.Config, s.PublishLog)
		if err != nil {
			return nil, err
		}
		s.connection = &consoleConnection{TargetDriver: d, target: t, held: map[string]bool{}}
	}
	return s.connection, nil
}
