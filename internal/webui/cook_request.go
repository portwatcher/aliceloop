package webui

import (
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/harness"
	"github.com/portwatcher/aliceloop/pkg/harness/maabackend"
	"github.com/portwatcher/aliceloop/pkg/maaext"
)

type capsRequest struct {
	BudgetUSD      float64 `json:"budget_usd"`
	MaxToolCalls   int     `json:"max_tool_calls"`
	MaxInputs      *int    `json:"max_inputs"`
	TimeoutMinutes float64 `json:"timeout_minutes"`
}

type startCookRequest struct {
	Name string `json:"name"`
	Dir  string `json:"dir"`
	Task string `json:"task"`
	// Attach are paths on this machine, installed recipe names or
	// example:<name>, typed like the terminal's pasted files and --attach.
	Attach []string `json:"attachments"`
	// Staged are files the page uploaded (cook_uploads.go), as stage/item
	// or stage/item/path.
	Staged []string `json:"staged"`
	Game   string   `json:"game"`
	DryRun bool     `json:"dry_run"`
	// Resume continues the newest session of the named recipe; Session
	// (root/recipe/id from the 继续 list) continues that one.
	Resume  bool        `json:"resume"`
	Session string      `json:"session"`
	ADB     string      `json:"adb"`
	Caps    capsRequest `json:"caps"`
	// Provider picks a provider profile for this cook, as cook's
	// --provider does; "" is the active one.
	Provider string `json:"provider"`
}

var draftName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`)

// buildRequest validates the page's request: a recipe directory (an
// absolute path, or a name under ~/.aliceloop/drafts) that a cook may
// write (harness.CheckRecipeDir), or a session to continue; a task unless
// continuing; the attachments, the caps, and the game's executable when
// one is given. A dry run writes its own directory and takes no session.
func (s *Server) buildRequest(req startCookRequest) (CookRequest, string, error) {
	caps, err := s.requestCaps(req.Caps)
	if err != nil {
		return CookRequest{}, "", err
	}
	out := CookRequest{TaskBook: strings.TrimSpace(req.Task), DryRun: req.DryRun, Caps: caps, ADB: strings.TrimSpace(req.ADB)}
	resuming := req.Resume || req.Session != ""
	if resuming && (len(req.Attach) > 0 || len(req.Staged) > 0) {
		return out, "", failf(http.StatusBadRequest, "attachments belong to a new cook; continuing a session uses what it had")
	}
	if req.DryRun && resuming {
		return out, "", failf(http.StatusBadRequest, "a dry run follows a fixed script and continues nothing")
	}
	if !req.DryRun {
		// The profile is fixed when the cook starts: a later 启用 on the
		// Settings page does not move a running cook.
		c, _, err := s.loadConfigFor(strings.TrimSpace(req.Provider))
		if err != nil {
			return out, "", failf(http.StatusBadRequest, "configuration: "+err.Error())
		}
		out.Provider = c.Profile
	}
	switch dir := strings.Trim(strings.TrimSpace(req.Dir), `"'`); {
	case req.DryRun:
	case req.Session != "":
		if out.ResumeDir, out.RecipeDir, err = s.sessionDir(req.Session); err != nil {
			return out, "", err
		}
	case dir != "":
		if !filepath.IsAbs(dir) {
			return out, "", failf(http.StatusBadRequest, "the recipe directory must be an absolute path")
		}
		out.RecipeDir = filepath.Clean(dir)
	case draftName.MatchString(req.Name):
		out.RecipeDir = filepath.Join(s.Home, "drafts", req.Name)
	default:
		return out, "", failf(http.StatusBadRequest, "give a recipe name (letters, digits, _ . -) or an absolute directory")
	}
	if req.Resume && req.Session == "" {
		if out.ResumeDir, err = harness.ResumeDir([]string{s.cooksRoot(), filepath.Join(s.Home, "builds")}, out.RecipeDir, ""); err != nil {
			return out, "", failf(http.StatusBadRequest, err.Error())
		}
	}
	for _, p := range req.Attach {
		a, err := s.attachPath(p)
		if err != nil {
			return out, "", err
		}
		out.Attachments = append(out.Attachments, a)
	}
	for _, ref := range req.Staged {
		p, err := s.stagedPath(ref)
		if err != nil {
			return out, "", err
		}
		a, err := s.attacher().Attach(p)
		if err != nil {
			return out, "", failf(http.StatusBadRequest, err.Error())
		}
		out.Attachments = append(out.Attachments, a)
	}
	if !resuming && !req.DryRun {
		if _, err := harness.CheckRecipeDir(out.RecipeDir, hasKind(out.Attachments, harness.AttachRecipe)); err != nil {
			return out, "", failf(http.StatusBadRequest, err.Error())
		}
		if out.TaskBook == "" && !hasKind(out.Attachments, harness.AttachText) {
			return out, "", failf(http.StatusBadRequest, "describe what the recipe should do (the task)")
		}
	}
	game := ""
	if strings.TrimSpace(req.Game) != "" {
		if game, err = checkGamePath(req.Game); err != nil {
			return out, "", err
		}
	}
	return out, game, nil
}

// requestCaps are the page's caps over the configured budget and the
// defaults.
func (s *Server) requestCaps(req capsRequest) (harness.Caps, error) {
	caps := harness.DefaultCaps()
	if c, _, err := s.loadConfig(); err == nil && c.BudgetUSD > 0 {
		caps.BudgetUSD = c.BudgetUSD
	}
	if req.BudgetUSD != 0 {
		caps.BudgetUSD = req.BudgetUSD
	}
	if req.MaxToolCalls != 0 {
		caps.MaxToolCalls = req.MaxToolCalls
	}
	if req.MaxInputs != nil {
		caps.MaxInputs = *req.MaxInputs
	}
	if req.TimeoutMinutes != 0 {
		caps.Timeout = time.Duration(req.TimeoutMinutes * float64(time.Minute))
	}
	if err := caps.Validate(); err != nil {
		return caps, failf(http.StatusBadRequest, err.Error())
	}
	return caps, nil
}

// dryRunTyped heads the task the page typed for a dry run.
const dryRunTyped = "\n\n# Typed on the Cook page (the dry run's scripted model follows its script and ignores this)\n"

// dryRunOptions are the dry run of the Cook page: the simulator's menu
// chain with the scripted model, as `aliceloop cook --dry-run` cooks it,
// except that the page's texts and files go through the harness (texts
// join the task, files are copied into the recipe, an executable answers
// the executable question) and the executable question is asked on the
// page unless a game path or an executable was given. A base recipe is
// not derived (the script writes a new recipe for the simulator) and
// reference images are left out: the script names its frames img-0001
// onwards, which an attached image would take.
func dryRunOptions(rt maaext.Runtime, dir string, req CookRequest) (harness.Options, func(), error) {
	o, release, err := maabackend.DryRun(rt, filepath.Join(dir, "menu_chain"), dir, req.Caps)
	if err != nil {
		return o, release, err
	}
	o.Clarifier = nil
	if req.TaskBook != "" {
		o.TaskBook += dryRunTyped + req.TaskBook
	}
	for _, a := range req.Attachments {
		if dryRunTakes(a) {
			o.Attachments = append(o.Attachments, a)
		}
	}
	return o, release, nil
}

// dryRunTakes says whether the dry run uses an attachment: its script
// derives nothing, sees no reference image and revises from no run.
func dryRunTakes(a harness.Attachment) bool {
	return a.Kind != harness.AttachRecipe && a.Kind != harness.AttachImage && a.Kind != harness.AttachRun
}

func hasKind(atts []harness.Attachment, kind string) bool {
	for _, a := range atts {
		if a.Kind == kind {
			return true
		}
	}
	return false
}
