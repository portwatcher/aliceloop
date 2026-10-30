package webui

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/agentcli"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/harness/maabackend"
	"github.com/portwatcher/aliceloop/pkg/spend"
)

// The Settings page's provider profiles (config.yaml's providers list):
// add, edit, duplicate, delete and activate. Every edit rewrites the list
// and active, so the first one turns the flat keys into the profile
// default; a key typed on the page goes to the profile's key file
// ~/.aliceloop/keys/<name>, mode 0600, never into config.yaml.

func (s *Server) profileRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/settings/profiles", handle(s.addProfile))
	mux.HandleFunc("PUT /api/settings/profiles/{name}", handle(s.editProfile))
	mux.HandleFunc("DELETE /api/settings/profiles/{name}", handle(s.deleteProfile))
	mux.HandleFunc("POST /api/settings/profiles/{name}/duplicate", handle(s.duplicateProfile))
	mux.HandleFunc("POST /api/settings/active", handle(s.activateProfile))
}

func (s *Server) keysDir() string { return filepath.Join(s.Home, "keys") }

// loadConfigFor is loadConfig with the profile provider in use instead of
// active, as `--provider` gives it; "" is the active one.
func (s *Server) loadConfigFor(provider string) (config.Config, config.Sources, error) {
	if provider == "" {
		return s.loadConfig()
	}
	return config.LoadPathWith(s.configPath(), config.Options{Provider: provider})
}

// profileView is one profile as the page lists it: its fields, whether a
// cook would use it, its key file or the agent's login, and how the last
// connection test of this console went.
type profileView struct {
	config.Profile
	InUse    bool         `json:"in_use"`
	Key      string       `json:"key,omitempty"`
	KeyPath  string       `json:"key_path,omitempty"`
	SignedIn string       `json:"signed_in,omitempty"`
	Tested   *profileTest `json:"tested,omitempty"`
	// Use is what a cook with this profile would call, defaults and the
	// environment applied; Price and PriceError the spend guard's view of
	// it; Error why the profile does not load.
	Use        *profileUse `json:"use,omitempty"`
	Price      *priceView  `json:"price,omitempty"`
	PriceError string      `json:"price_error,omitempty"`
	Error      string      `json:"error,omitempty"`
}

type profileUse struct {
	Model   string `json:"model"`
	BaseURL string `json:"base_url,omitempty"`
	LLMAPI  string `json:"llm_api,omitempty"`
}

// profileTest is a connection test's outcome, kept for the console's life.
type profileTest struct {
	OK    bool      `json:"ok"`
	At    time.Time `json:"at"`
	Error string    `json:"error,omitempty"`
}

func (s *Server) profileViews(c config.Config) []profileView {
	s.testedMu.Lock()
	defer s.testedMu.Unlock()
	var out []profileView
	for _, p := range c.Profiles() {
		v := profileView{Profile: p, InUse: p.Name == c.Profile}
		if p.Agent() {
			v.SignedIn = agentcli.SignedIn(agentcli.Kind(p.KindName()))
		} else {
			v.Key, v.KeyPath = p.KeyState(s.keysDir()), p.KeyFile(s.keysDir())
			if v.KeyPath == "" && len(c.Providers) > 0 {
				v.KeyPath = p.ManagedKeyFile(s.keysDir())
			}
		}
		if t, ok := s.tested[p.Name]; ok {
			v.Tested = &t
		}
		s.resolveProfile(&v)
		out = append(out, v)
	}
	return out
}

// resolveProfile loads the configuration as `--provider NAME` would and
// fills what a cook with the profile would use and pay.
func (s *Server) resolveProfile(v *profileView) {
	c, _, err := s.loadConfigFor(v.Name)
	if err != nil {
		v.Error = err.Error()
		return
	}
	api := c.LLMAPI
	if api == "" {
		api = "chat_completions"
	}
	v.Use = &profileUse{Model: c.LLMModelName()}
	if c.AgentProvider() {
		return
	}
	v.Use.BaseURL, v.Use.LLMAPI = c.BaseURL, api
	if in, out, err := maabackend.Quote(c); err != nil {
		v.PriceError = err.Error()
	} else {
		v.Price = &priceView{InputUSDPerM: in, OutputUSDPerM: out, Builtin: spend.Builtin(c.Model) && !c.Pricing.Set()}
	}
}

func (s *Server) recordTest(name string, err error) {
	t := profileTest{OK: err == nil, At: time.Now()}
	if err != nil {
		t.Error = err.Error()
	}
	s.testedMu.Lock()
	defer s.testedMu.Unlock()
	if s.tested == nil {
		s.tested = map[string]profileTest{}
	}
	s.tested[name] = t
}

// profileRequest is a profile's fields as the editor sends them. An absent
// field is unchanged, an empty one removed. APIKey goes to the profile's
// key file and drops api_key_file, so the typed key is the one used;
// ClearAPIKey removes that key file.
type profileRequest struct {
	Name            *string `json:"name"`
	Kind            *string `json:"kind"`
	BaseURL         *string `json:"base_url"`
	Model           *string `json:"model"`
	LLMAPI          *string `json:"llm_api"`
	ReasoningEffort *string `json:"reasoning_effort"`
	APIKeyFile      *string `json:"api_key_file"`
	AgentPath       *string `json:"agent_path"`
	AgentModel      *string `json:"agent_model"`
	Pricing         *struct {
		InputUSDPerM  *float64 `json:"input_usd_per_m"`
		OutputUSDPerM *float64 `json:"output_usd_per_m"`
	} `json:"pricing"`
	APIKey      *string `json:"api_key"`
	ClearAPIKey bool    `json:"clear_api_key"`
}

// fields maps the request's fields to the settings they become in use,
// for the environment check.
func (req profileRequest) fields() map[string]bool {
	out := map[string]bool{"llm_provider": req.Kind != nil, "base_url": req.BaseURL != nil, "model": req.Model != nil, "llm_api": req.LLMAPI != nil,
		"reasoning_effort": req.ReasoningEffort != nil, "api_key_file": req.APIKeyFile != nil, "agent_path": req.AgentPath != nil, "agent_model": req.AgentModel != nil,
		"api_key": req.APIKey != nil && strings.TrimSpace(*req.APIKey) != "" || req.ClearAPIKey}
	if req.Pricing != nil {
		out["pricing.input_usd_per_m"], out["pricing.output_usd_per_m"] = req.Pricing.InputUSDPerM != nil, req.Pricing.OutputUSDPerM != nil
	}
	return out
}

func (req profileRequest) apply(p *config.Profile) {
	text := func(dst *string, v *string) {
		if v != nil {
			*dst = strings.TrimSpace(*v)
		}
	}
	text(&p.Kind, req.Kind)
	text(&p.BaseURL, req.BaseURL)
	text(&p.Model, req.Model)
	text(&p.LLMAPI, req.LLMAPI)
	text(&p.ReasoningEffort, req.ReasoningEffort)
	text(&p.APIKeyFile, req.APIKeyFile)
	text(&p.AgentPath, req.AgentPath)
	text(&p.AgentModel, req.AgentModel)
	if p.Kind == config.LLMProviderAPI {
		p.Kind = ""
	}
	if req.Pricing != nil {
		if req.Pricing.InputUSDPerM != nil {
			p.Pricing.InputUSDPerM = *req.Pricing.InputUSDPerM
		}
		if req.Pricing.OutputUSDPerM != nil {
			p.Pricing.OutputUSDPerM = *req.Pricing.OutputUSDPerM
		}
	}
}

// profileSet is config.yaml's profiles while an edit changes them, with
// the key files to write ("" removes one) and rename.
type profileSet struct {
	list   []config.Profile
	active string
	keys   map[string]string
	moves  [][2]string
}

func (ps *profileSet) find(name string) int {
	for i, p := range ps.list {
		if p.Name == name {
			return i
		}
	}
	return -1
}

func (ps *profileSet) setKey(i int, req profileRequest) {
	name := ps.list[i].Name
	switch {
	case req.ClearAPIKey:
		ps.keys[name] = ""
	case req.APIKey != nil && strings.TrimSpace(*req.APIKey) != "":
		ps.keys[name] = strings.TrimSpace(*req.APIKey)
		ps.list[i].APIKeyFile = ""
	}
}

func newName(name string, ps *profileSet) error {
	switch {
	case !config.ValidProfileName(name):
		return failf(http.StatusBadRequest, "a profile name is letters, digits, _ . - (at most 64), starting with a letter, digit or _")
	case ps.find(name) >= 0:
		return failf(http.StatusConflict, "a profile named "+name+" exists")
	}
	return nil
}

// editProfiles applies f to the file's profile set under the settings
// lock. The result is saved only when it passes config's rules with the
// current environment; the key files are written after that check and
// before config.yaml.
func (s *Server) editProfiles(f func(ps *profileSet) error) (any, error) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	path := s.configPath()
	old, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	list, active, clearKey, err := config.FileProfiles(old)
	if err != nil {
		return nil, failf(http.StatusBadRequest, "config.yaml: "+err.Error())
	}
	ps := &profileSet{list: list, active: active, keys: map[string]string{}}
	if clearKey != "" {
		// The flat api_key in clear moves to the default profile's key file.
		ps.keys[config.DefaultProfile], ps.list[0].APIKeyFile = clearKey, ""
	}
	if err := f(ps); err != nil {
		return nil, err
	}
	next, err := config.SetProfiles(old, ps.list, ps.active)
	if err != nil {
		return nil, failf(http.StatusBadRequest, "config.yaml: "+err.Error())
	}
	if _, _, err := config.ParseWith(next, os.LookupEnv, config.Options{KeysDir: s.keysDir()}); err != nil {
		return nil, failf(http.StatusBadRequest, err.Error())
	}
	for _, m := range ps.moves {
		if err := os.Rename(m[0], m[1]); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	for name, key := range ps.keys {
		file := filepath.Join(s.keysDir(), name)
		if key == "" {
			if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
				return nil, err
			}
		} else if err := config.WriteKeyFile(file, key); err != nil {
			return nil, err
		}
	}
	if err := config.WriteFile(path, next); err != nil {
		return nil, err
	}
	return s.settings(), nil
}

// envLocked refuses an edit of the profile in use that the environment
// overrides: saving it would change nothing a cook uses.
func (s *Server) envLocked(name string, req profileRequest) error {
	c, _, err := s.loadConfig()
	if err != nil || c.Profile != name {
		return nil
	}
	var errs []error
	for key, set := range req.fields() {
		if v := config.EnvVar(key); set && v != "" {
			if _, ok := os.LookupEnv(v); ok {
				errs = append(errs, failf(http.StatusConflict, v+" is set in the environment and overrides "+key+" of the profile in use; change or unset it there"))
			}
		}
	}
	if err := errors.Join(errs...); err != nil {
		return &apiError{status: http.StatusConflict, msg: err.Error()}
	}
	return nil
}

// addProfile is POST /api/settings/profiles. An empty default profile, the
// flat keys of a fresh config.yaml, gives way to the first one added.
func (s *Server) addProfile(w http.ResponseWriter, r *http.Request) (any, error) {
	var req profileRequest
	if err := readJSON(w, r, &req); err != nil {
		return nil, err
	}
	return s.editProfiles(func(ps *profileSet) error {
		name := ""
		if req.Name != nil {
			name = strings.TrimSpace(*req.Name)
		}
		if err := newName(name, ps); err != nil {
			return err
		}
		if len(ps.list) == 1 && ps.list[0] == (config.Profile{Name: config.DefaultProfile}) && ps.keys[config.DefaultProfile] == "" &&
			ps.list[0].KeyState(s.keysDir()) != config.KeyPresent {
			ps.list, ps.active = nil, name
		}
		p := config.Profile{Name: name}
		req.apply(&p)
		ps.list = append(ps.list, p)
		ps.setKey(len(ps.list)-1, req)
		return nil
	})
}

// editProfile is PUT /api/settings/profiles/{name}; a new name renames the
// profile, its managed key file and active with it.
func (s *Server) editProfile(w http.ResponseWriter, r *http.Request) (any, error) {
	var req profileRequest
	if err := readJSON(w, r, &req); err != nil {
		return nil, err
	}
	name := r.PathValue("name")
	if err := s.envLocked(name, req); err != nil {
		return nil, err
	}
	return s.editProfiles(func(ps *profileSet) error {
		i := ps.find(name)
		if i < 0 {
			return failf(http.StatusNotFound, "no profile named "+name)
		}
		if req.Name != nil && strings.TrimSpace(*req.Name) != name {
			to := strings.TrimSpace(*req.Name)
			if err := newName(to, ps); err != nil {
				return err
			}
			ps.list[i].Name = to
			ps.moves = append(ps.moves, [2]string{filepath.Join(s.keysDir(), name), filepath.Join(s.keysDir(), to)})
			if key, ok := ps.keys[name]; ok {
				delete(ps.keys, name)
				ps.keys[to] = key
			}
			if ps.active == name {
				ps.active = to
			}
		}
		req.apply(&ps.list[i])
		ps.setKey(i, req)
		return nil
	})
}

// duplicateProfile is POST /api/settings/profiles/{name}/duplicate with
// the copy's name; the copy gets the original's key file too.
func (s *Server) duplicateProfile(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Name string `json:"name"`
	}
	if err := readJSON(w, r, &req); err != nil {
		return nil, err
	}
	name, to := r.PathValue("name"), strings.TrimSpace(req.Name)
	return s.editProfiles(func(ps *profileSet) error {
		i := ps.find(name)
		if i < 0 {
			return failf(http.StatusNotFound, "no profile named "+name)
		}
		if err := newName(to, ps); err != nil {
			return err
		}
		p := ps.list[i]
		p.Name = to
		if key, ok := ps.keys[name]; ok {
			ps.keys[to] = key
		} else if p.APIKeyFile == "" {
			if b, err := os.ReadFile(ps.list[i].ManagedKeyFile(s.keysDir())); err == nil {
				ps.keys[to] = strings.TrimSpace(string(b))
			}
		}
		ps.list = append(ps.list, p)
		return nil
	})
}

// deleteProfile is DELETE /api/settings/profiles/{name}: the active
// profile stays until another is activated; the profile's managed key
// file goes with it.
func (s *Server) deleteProfile(w http.ResponseWriter, r *http.Request) (any, error) {
	name := r.PathValue("name")
	return s.editProfiles(func(ps *profileSet) error {
		i := ps.find(name)
		switch {
		case i < 0:
			return failf(http.StatusNotFound, "no profile named "+name)
		case ps.active == name:
			return failf(http.StatusConflict, name+" is the active profile; activate another one before deleting it")
		}
		ps.list = append(ps.list[:i], ps.list[i+1:]...)
		ps.keys[name] = ""
		return nil
	})
}

// activateProfile is POST /api/settings/active: the profile cook and run's
// fallback use from now on.
func (s *Server) activateProfile(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Name string `json:"name"`
	}
	if err := readJSON(w, r, &req); err != nil {
		return nil, err
	}
	return s.editProfiles(func(ps *profileSet) error {
		if ps.find(req.Name) < 0 {
			return failf(http.StatusNotFound, "no profile named "+req.Name)
		}
		ps.active = req.Name
		return nil
	})
}
