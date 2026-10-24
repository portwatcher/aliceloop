package planner

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/transport"
)

type Planner struct {
	BaseURL, APIKey, Model string
	Client                 *http.Client
}

const schemaGuide = `Return only a YAML recipe, without fences. Follow this schema exactly:
version: "1.0"
name: short_name
description: text
target: {driver: auto, platform: android, adb_serial: "serial", window_title: "title", screen_width: 1920, screen_height: 1080}
perception:
  tick_interval_ms: 250
  rois:
    minimap_coords: {rect: [0.85, 0.02, 0.14, 0.05], type: ocr_coords}
    center_prompt: {rect: [0.4, 0.45, 0.25, 0.15], type: ocr_text}
    flight_gauge: {rect: [0.42, 0.88, 0.16, 0.04], type: ocr_number}
knowledge: {game_rules: "task-specific rules"}
navigation:
  arrival_radius: 4
  stuck_threshold_dist: 0.6
  stuck_ticks: 4
  waypoints: [{id: point_1, x: 1, y: 2, z: 3, tag: ore}]
choices:
  - id: interact_f
    description: interact and collect nearby target
    mark_waypoint_visited: true
    steps: [{action: key_tap, key: F}]
Each choice needs id, description, steps, and optional when/reflex/complete/fallback/mark_waypoint_visited. Allowed ROI types: ocr_coords, ocr_text, ocr_number, template, color (with color: "#RRGGBB" or gold_flash/red_flash/blue_flash), yolo. Allowed actions: tap(x,y), tap_text(text,roi), swipe(x1,y1,x2,y2,duration_ms), key_tap(key,repeat,interval_ms), key_hold(key,duration_ms), key_down(key), key_up(key), mouse_click(key,repeat,interval_ms), mouse_hold(key,duration_ms), mouse_move_rel(dx,dy,duration_ms), wait(duration_ms), text(text). Mouse button keys on Windows: LMB, RMB, MMB.
Use tasks: [choice_id,...] for one-shot ordered UI tasks, or goal/complete/when/fallback for dynamic state-driven loops (such as clearing daily stamina/battery and reactive 3D combat). Do not invent coordinates or target details absent from the request. Waypoints may include cluster for spawn-group patrol. For 3D navigation include move_forward_probe, turn_left, turn_right, unstuck_jump_fly, spiral_search_f, interact_f, use_flight_potion. Android camera movement must use swipe rather than mouse_move_rel. Parse every supplied coordinate, preserving signs and elevation. ROI rectangles may be normalized or pixels. Drivers: auto, maa_adb, maa_win32, adb, win32, sim. Platforms: android, windows.`

func (p Planner) chat(ctx context.Context, messages []any, maxTokens int) (string, error) {
	in := map[string]any{"model": p.Model, "messages": messages, "temperature": 0, "max_tokens": maxTokens}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if e := transport.Post(ctx, p.Client, transport.ChatURL(p.BaseURL), p.APIKey, in, &out); e != nil {
		return "", e
	}
	if len(out.Choices) == 0 {
		return "", fmt.Errorf("planner returned no content")
	}
	return out.Choices[0].Message.Content, nil
}
func clean(text string) string {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "```") {
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[i+1:]
		}
		text = strings.TrimSuffix(strings.TrimSpace(text), "```")
	}
	return strings.TrimSpace(text)
}
func (p Planner) Compile(ctx context.Context, prompt string) (*recipe.Recipe, error) {
	return p.CompileWithImage(ctx, prompt, nil)
}

func (p Planner) CompileWithImage(ctx context.Context, prompt string, png []byte) (*recipe.Recipe, error) {
	if strings.TrimSpace(prompt) == "" {
		return nil, fmt.Errorf("prompt is empty")
	}
	var userContent any = prompt
	if len(png) > 0 {
		userContent = []any{
			map[string]string{"type": "text", "text": prompt},
			map[string]any{"type": "image_url", "image_url": map[string]string{"url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)}},
		}
	}
	text, e := p.chat(ctx, []any{map[string]string{"role": "system", "content": "You compile task descriptions to executable AliceLoop recipes. " + schemaGuide}, map[string]any{"role": "user", "content": userContent}}, 8192)
	if e != nil {
		return nil, e
	}
	r, e := recipe.Parse([]byte(clean(text)))
	if e != nil {
		return nil, fmt.Errorf("planner produced an invalid recipe: %w", e)
	}
	return r, nil
}
