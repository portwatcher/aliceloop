package webui

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/update"
)

// Updates: a console given them (UseUpdates) looks for a newer release on
// GitHub as it starts and every updateEvery while update_check is on, and
// whenever the Settings page's 检查更新 asks. Every page shows a newer
// release in a banner (update.js); 更新并重启 downloads and checks it,
// puts it in place of the executable and ends the console, which
// cmd/aliceloop then starts again from the new one. A dev build checks
// but never installs, and nothing installs or restarts while a run or a
// cook is live.

// updateEvery is the time between automatic checks.
const updateEvery = 12 * time.Hour

// Updates is what the console needs to update AliceLoop.
type Updates struct {
	// Version is the running one (main.version).
	Version string
	Source  update.Source
	// Exe is the executable to replace.
	Exe string
	// Restart ends the console for the new executable to start; it must
	// not block.
	Restart func()
}

// updateProgress is an installation's latest step.
type updateProgress struct {
	Stage   string `json:"stage"`
	Message string `json:"message"`
	Done    int64  `json:"done"`
	Total   int64  `json:"total"`
}

// updateView is GET /api/update and the events of /api/update/events.
type updateView struct {
	Managed bool   `json:"managed"`
	Current string `json:"current"`
	// Dev: a source build, which checks but never installs.
	Dev bool `json:"dev"`
	// Auto is update_check, and where it was set; a dev build never
	// checks by itself whatever it says.
	Auto       bool          `json:"auto"`
	AutoSource config.Source `json:"auto_source,omitempty"`
	AutoEnv    string        `json:"auto_env,omitempty"`
	Checking   bool          `json:"checking"`
	Checked    *time.Time    `json:"checked,omitempty"`
	// Latest is the newest release the last check found; Newer says it is
	// newer than Current, Available that this console can install it.
	Latest     *update.Release `json:"latest,omitempty"`
	Newer      bool            `json:"newer"`
	Available  bool            `json:"available"`
	Installing bool            `json:"installing"`
	Progress   *updateProgress `json:"progress,omitempty"`
	// Installed is the version put in place; the console restarts into
	// it, or waits for 重启 when a run or cook started meanwhile.
	Installed  string `json:"installed,omitempty"`
	Restarting bool   `json:"restarting,omitempty"`
	// Error is why the last check failed, InstallError the last install.
	Error        string `json:"error,omitempty"`
	InstallError string `json:"install_error,omitempty"`
	Seq          int    `json:"seq"`
}

// updates is the console's update state.
type updates struct {
	Updates
	mu  sync.Mutex
	st  updateView
	hub *hub
}

// UseUpdates turns on the update check and banner; the first automatic
// check runs at once in the background.
func (s *Server) UseUpdates(u Updates) {
	s.upd = &updates{Updates: u, hub: newHub(), st: updateView{Managed: true, Current: u.Version, Dev: update.Dev(u.Version)}}
	if s.upd.st.Dev {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		t := time.NewTicker(updateEvery)
		defer t.Stop()
		for {
			if c, _, err := s.loadConfig(); err != nil || c.UpdateCheckOn() {
				s.checkUpdate(s.ctx)
			}
			select {
			case <-s.ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

func (s *Server) updateRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/update", handle(func(http.ResponseWriter, *http.Request) (any, error) {
		return s.updateState(), nil
	}))
	mux.HandleFunc("POST /api/update/check", handle(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		if s.upd == nil {
			return nil, failf(http.StatusNotFound, "this console does not update itself")
		}
		return s.checkUpdate(r.Context()), nil
	}))
	mux.HandleFunc("POST /api/update/install", handle(func(http.ResponseWriter, *http.Request) (any, error) { return s.installUpdate() }))
	mux.HandleFunc("POST /api/update/restart", handle(func(http.ResponseWriter, *http.Request) (any, error) { return s.restartUpdate() }))
	mux.HandleFunc("GET /api/update/events", func(w http.ResponseWriter, r *http.Request) {
		if s.upd == nil {
			http.Error(w, "this console does not update itself", http.StatusNotFound)
			return
		}
		s.upd.hub.serve(w, r)
	})
}

// updateState is the state with update_check read again, so the Settings
// page shows what it saved.
func (s *Server) updateState() updateView {
	if s.upd == nil {
		return updateView{Current: "", Dev: true}
	}
	c, src, err := s.loadConfig()
	s.upd.mu.Lock()
	defer s.upd.mu.Unlock()
	v := s.upd.st
	v.Auto, v.AutoSource, v.AutoEnv = err != nil || c.UpdateCheckOn(), src.Of("update_check"), config.EnvVar("update_check")
	v.Seq = s.upd.hub.last()
	return v
}

// change edits the state and publishes it.
func (s *Server) changeUpdate(f func(*updateView)) {
	s.upd.mu.Lock()
	f(&s.upd.st)
	s.upd.mu.Unlock()
	s.upd.hub.publish("update", s.updateState())
}

// checkUpdate asks GitHub for the newest release; a check already running
// or an installation answers with the current state.
func (s *Server) checkUpdate(ctx context.Context) updateView {
	s.upd.mu.Lock()
	busy := s.upd.st.Checking || s.upd.st.Installing || s.upd.st.Installed != ""
	s.upd.mu.Unlock()
	if busy {
		return s.updateState()
	}
	s.changeUpdate(func(v *updateView) { v.Checking, v.Error = true, "" })
	r, newer, err := s.upd.Source.Check(ctx, s.upd.Version)
	now := time.Now()
	s.changeUpdate(func(v *updateView) {
		v.Checking, v.Checked = false, &now
		if err != nil {
			v.Error = err.Error()
			return
		}
		v.Latest, v.Newer = &r, newer
		v.Available = newer && r.Binary != nil && !v.Dev
	})
	return s.updateState()
}

// live names a run or cook in progress, or "".
func (s *Server) live() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active != nil && !s.active.done() {
		return "run " + s.active.status().ID
	}
	if id := s.liveBuild(); id != "" {
		return "cook " + id
	}
	return ""
}

// installUpdate starts downloading the release the last check found; the
// console restarts into it once it is in place.
func (s *Server) installUpdate() (updateView, error) {
	if s.upd == nil {
		return updateView{}, failf(http.StatusNotFound, "this console does not update itself")
	}
	if what := s.live(); what != "" {
		return updateView{}, failf(http.StatusConflict, "a "+what+" is in progress: update once it ends")
	}
	s.upd.mu.Lock()
	st := s.upd.st
	ok := st.Available && !st.Installing && st.Installed == "" && !st.Checking
	if ok {
		s.upd.st.Installing, s.upd.st.Progress, s.upd.st.InstallError = true, nil, ""
	}
	s.upd.mu.Unlock()
	switch {
	case st.Dev:
		return updateView{}, failf(http.StatusConflict, "AliceLoop "+st.Current+" is built from source and does not replace itself; download the release instead")
	case st.Installing || st.Installed != "" || st.Checking:
		return s.updateState(), nil
	case !ok:
		return updateView{}, failf(http.StatusConflict, "no newer release to install: check again")
	}
	rel := *st.Latest
	s.upd.hub.publish("update", s.updateState())
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		err := s.upd.Source.Install(s.ctx, rel, s.upd.Exe, func(stage, msg string, done, total int64) {
			s.changeUpdate(func(v *updateView) { v.Progress = &updateProgress{stage, msg, done, total} })
		})
		// Installed and restarting reach the page as one event, so it
		// knows to wait for the new console.
		restart := err == nil && s.live() == ""
		s.changeUpdate(func(v *updateView) {
			v.Installing, v.Progress = false, nil
			if err != nil {
				v.InstallError = err.Error()
				return
			}
			v.Installed, v.Restarting = rel.Version, restart
		})
		if restart {
			s.restart()
		}
	}()
	return s.updateState(), nil
}

// restartUpdate ends the console for the installed version to start,
// unless a run or cook is live; then the banner offers 重启 for later.
func (s *Server) restartUpdate() (updateView, error) {
	if s.upd == nil {
		return updateView{}, failf(http.StatusNotFound, "this console does not update itself")
	}
	s.upd.mu.Lock()
	installed := s.upd.st.Installed
	s.upd.mu.Unlock()
	if installed == "" {
		return updateView{}, failf(http.StatusConflict, "no update is installed")
	}
	if what := s.live(); what != "" {
		return updateView{}, failf(http.StatusConflict, "a "+what+" is in progress: restart once it ends")
	}
	s.changeUpdate(func(v *updateView) { v.Restarting = true })
	s.restart()
	return s.updateState(), nil
}

// restart ends the console shortly, so the page gets the last event and
// reply first.
func (s *Server) restart() {
	if s.upd.Restart != nil {
		time.AfterFunc(300*time.Millisecond, s.upd.Restart)
	}
}

// closeUpdates ends the banner's streams.
func (s *Server) closeUpdates() {
	if s.upd != nil {
		s.upd.hub.close()
	}
}
