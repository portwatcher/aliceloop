package webui

import (
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/harness"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// maxUploadBytes bounds a screenshot the user uploads to a cook.
const maxUploadBytes = 32 << 20

var buildImage = regexp.MustCompile(`^img-[0-9]{4,}(\.model)?\.png$`)

func (s *Server) buildRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/cooks", handle(s.startBuild))
	mux.HandleFunc("GET /api/cooks", handle(func(http.ResponseWriter, *http.Request) (any, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		out := []buildStatus{}
		for _, b := range s.builds {
			out = append(out, b.status())
		}
		sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
		return map[string]any{"cooks": out}, nil
	}))
	mux.HandleFunc("GET /api/cooks/sessions", handle(s.listSessions))
	mux.HandleFunc("GET /api/cooks/draft", handle(s.draftState))
	mux.HandleFunc("GET /api/cooks/{id}", handle(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		bd, err := s.build(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return bd.status(), nil
	}))
	mux.HandleFunc("GET /api/cooks/{id}/events", func(w http.ResponseWriter, r *http.Request) {
		bd, err := s.build(r.PathValue("id"))
		if err != nil {
			fail(w, r, err)
			return
		}
		bd.hub.serve(w, r)
	})
	mux.HandleFunc("GET /api/cooks/{id}/images/{file}", s.buildImage)
	mux.HandleFunc("POST /api/cooks/{id}/answer", handle(s.answer))
	mux.HandleFunc("POST /api/cooks/{id}/upload", handle(s.upload))
	mux.HandleFunc("POST /api/cooks/{id}/stop", handle(s.stopBuild))
	mux.HandleFunc("GET /api/cooks/{id}/recipe", handle(s.buildRecipe))
	mux.HandleFunc("GET /api/cooks/{id}/recipe.json", s.buildManifest)
	mux.HandleFunc("GET /api/cooks/{id}/export", func(w http.ResponseWriter, r *http.Request) {
		handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
			bd, err := s.build(r.PathValue("id"))
			if err != nil {
				return nil, err
			}
			return nil, sendZip(w, bd.status().RecipeDir)
		})(w, r)
	})
	mux.HandleFunc("POST /api/cooks/{id}/install", handle(s.installBuild))
}

func fail(w http.ResponseWriter, r *http.Request, err error) {
	handle(func(http.ResponseWriter, *http.Request) (any, error) { return nil, err })(w, r)
}

// buildImage serves a stored frame of the session: <id>.png or the
// model's copy <id>.model.png.
func (s *Server) buildImage(w http.ResponseWriter, r *http.Request) {
	bd, err := s.build(r.PathValue("id"))
	if err == nil && !buildImage.MatchString(r.PathValue("file")) {
		err = failf(http.StatusBadRequest, "images are img-NNNN.png")
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	servePNG(w, r, filepath.Join(bd.status().SessionDir, "images", r.PathValue("file")))
}

// upload queues a screenshot the user took (multipart field "file", or a
// raw PNG or JPEG body) as an image the model can read.
func (s *Server) upload(w http.ResponseWriter, r *http.Request) (any, error) {
	bd, err := s.build(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if !bd.running() {
		return nil, failf(http.StatusConflict, errNotRunning.Error())
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	name := r.URL.Query().Get("name")
	var img image.Image
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		f, h, err := r.FormFile("file")
		if err != nil {
			return nil, failf(http.StatusBadRequest, "upload: "+err.Error())
		}
		defer f.Close()
		name = h.Filename
		img, _, err = image.Decode(f)
		if err != nil {
			return nil, failf(http.StatusBadRequest, "not a PNG or JPEG image: "+err.Error())
		}
	} else if img, _, err = image.Decode(r.Body); err != nil {
		return nil, failf(http.StatusBadRequest, "not a PNG or JPEG image: "+err.Error())
	}
	name = strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	if err := bd.b.Upload(img, name); err != nil {
		return nil, failf(http.StatusBadRequest, err.Error())
	}
	b := img.Bounds()
	bd.hub.publish("upload", map[string]any{"name": name, "width": b.Dx(), "height": b.Dy()})
	return map[string]any{"queued": true, "name": name, "width": b.Dx(), "height": b.Dy(),
		"note": "the cook stores it before its next model request; an image event then names its id"}, nil
}

// buildRecipe is the preview: the recipe as saved, the done report, each
// entry, screen and node with its verification, the assumptions and the
// session's images.
func (s *Server) buildRecipe(_ http.ResponseWriter, r *http.Request) (any, error) {
	bd, err := s.build(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	st := bd.status()
	in, err := harness.Inspect(st.SessionDir)
	if err != nil {
		return nil, err
	}
	images := in.Session.Images
	if images == nil {
		images = []harness.ImageInfo{}
	}
	return map[string]any{"status": st, "recipe": in.Recipe, "report": in.Report, "entries": in.Entries, "screens": in.Screens,
		"nodes": in.Nodes, "assumptions": in.Assumptions, "images": images, "start_screen_seen": in.Session.StartScreenSeen}, nil
}

// buildManifest downloads the current recipe.json.
func (s *Server) buildManifest(w http.ResponseWriter, r *http.Request) {
	bd, err := s.build(r.PathValue("id"))
	if err != nil {
		fail(w, r, err)
		return
	}
	raw, err := os.ReadFile(filepath.Join(bd.status().RecipeDir, recipe.ManifestFile))
	if err != nil {
		fail(w, r, failf(http.StatusNotFound, "no recipe.json yet"))
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="recipe.json"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Write(raw)
}

// installBuild packs the cooked recipe and installs it into the library
// (?force=1 replaces an installed recipe of that name).
func (s *Server) installBuild(_ http.ResponseWriter, r *http.Request) (any, error) {
	bd, err := s.build(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp("", "aliceloop-cook-*.zip")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	_, err = recipe.Pack(bd.status().RecipeDir, tmp)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, failf(http.StatusConflict, err.Error())
	}
	in, err := s.library().Install(tmp.Name(), r.URL.Query().Get("force") == "1")
	if err != nil {
		return nil, failf(http.StatusConflict, err.Error())
	}
	return view(in.Name, "installed", in.Dir, in.Recipe, in.Err), nil
}
