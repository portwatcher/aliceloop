// Package loop assembles the same closed loop for hardware, simulation, and the web console.
package loop

import (
	"fmt"
	"net/http"
	"os"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/adb"
	"github.com/portwatcher/aliceloop/pkg/bridge/console"
	"github.com/portwatcher/aliceloop/pkg/bridge/maa"
	"github.com/portwatcher/aliceloop/pkg/bridge/ocr"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/planner"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func HasLLM(c config.Config) bool {
	return c.APIKey != "" || os.Getenv("ALICELOOP_BASE_URL") != "" || (c.BaseURL != "" && c.BaseURL != "https://api.openai.com/v1")
}
func NewDriver(r *recipe.Recipe, c config.Config, warn func(string)) (bridge.TargetDriver, error) {
	t := r.Target
	if t.ControllerURL != "" {
		if err := r.Validate(); err != nil {
			return nil, err
		}
		endpoint := t.ControllerURL
		t.ControllerURL = ""
		local := &maa.LocalOCR{RuntimeDir: c.RuntimeDir, LibraryPath: c.MAALibPath, ResourcePath: c.MAAResourcePath}
		return &console.Driver{URL: endpoint, Target: t, OCR: local, OnLog: warn}, nil
	}
	if t.Driver == "sim" {
		return sim.New(r.Navigation.Waypoints, r.Navigation.ArrivalRadius), nil
	}
	if err := preflightOCR(r, c); err != nil {
		return nil, err
	}
	var recognizer bridge.OCRRecognizer = bridge.NoOCR{}
	if HasLLM(c) {
		recognizer = ocr.Vision{BaseURL: c.BaseURL, APIKey: c.APIKey, Model: c.Model, API: c.LLMAPI, ReasoningEffort: c.ReasoningEffort, Client: &http.Client{Timeout: c.Timeout()}}
	}
	platform := t.Platform
	switch t.Driver {
	case "adb", "maa_adb":
		platform = "android"
	case "win32", "maa_win32":
		platform = "windows"
	}
	t.Platform = platform
	var native bridge.TargetDriver
	switch platform {
	case "android":
		native = &adb.Driver{Path: c.ADBPath, Serial: t.ADBSerial, OCR: recognizer}
	case "windows":
		native = &win32.Driver{Title: t.WindowTitle, InputMethod: t.InputMethod, OCR: recognizer, PermissionNotice: warn}
	default:
		return nil, fmt.Errorf("unsupported platform %q", platform)
	}
	switch t.Driver {
	case "adb", "win32":
		return native, nil
	case "auto", "maa", "maa_adb", "maa_win32":
		return &maa.Driver{Target: t, RuntimeDir: c.RuntimeDir, LibraryPath: c.MAALibPath, ResourcePath: c.MAAResourcePath, ADBPath: c.ADBPath, Fallback: native, OCR: recognizer, Warning: warn}, nil
	}
	return nil, fmt.Errorf("unsupported driver %q", t.Driver)
}

// Reject missing OCR prerequisites before connecting, focusing a game, or
// opening its Windows permission prompt.
func preflightOCR(r *recipe.Recipe, c config.Config) error {
	needsOCR := false
	for _, roi := range r.Perception.ROIs {
		if roi.Type == "ocr_text" || roi.Type == "ocr_number" || roi.Type == "ocr_coords" {
			needsOCR = true
			break
		}
	}
	if !needsOCR || HasLLM(c) {
		return nil
	}
	if r.Target.Driver == "adb" || r.Target.Driver == "win32" {
		return fmt.Errorf("recipe requires OCR: use driver auto with `aliceloop runtime install`, or configure a vision OCR endpoint")
	}
	if _, err := maa.FindLibrary(c.RuntimeDir, c.MAALibPath); err != nil {
		return fmt.Errorf("recipe requires OCR: run `aliceloop runtime install` before connecting: %w", err)
	}
	if maa.FindResource(c.RuntimeDir, c.MAAResourcePath) == "" {
		return fmt.Errorf("recipe requires OCR models: run `aliceloop runtime install` without --no-ocr, or set ALICELOOP_MAA_RESOURCE_PATH")
	}
	return nil
}
func NewDecider(c config.Config, warn func(error)) decider.Decider {
	var primary decider.Decider
	client := &http.Client{Timeout: c.Timeout()}
	if c.DecisionProvider == "openai_decisions" {
		primary = decider.OpenAIDecisionsDecider{BaseURL: c.BaseURL, APIKey: c.APIKey, Model: c.DecisionModel, IncludeFrame: c.DecisionImages, Client: &http.Client{Timeout: c.DecisionTimeout()}}
	} else if c.JevEndpoint != "" {
		primary = decider.JevCloudDecider{Endpoint: c.JevEndpoint, APIKey: c.JevAPIKey, Client: client}
	} else if HasLLM(c) {
		primary = decider.OpenAILogprobsDecider{BaseURL: c.BaseURL, APIKey: c.APIKey, Model: c.Model, Client: client}
	}
	return decider.Fallback{Primary: primary, OnError: warn}
}
func NewPlanner(c config.Config) *planner.Planner {
	if !HasLLM(c) {
		return nil
	}
	return &planner.Planner{BaseURL: c.BaseURL, APIKey: c.APIKey, Model: c.Model, API: c.LLMAPI, ReasoningEffort: c.ReasoningEffort, WebSearch: c.PlannerWebSearch, Client: &http.Client{Timeout: c.Timeout()}}
}
