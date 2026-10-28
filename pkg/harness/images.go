package harness

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/image/draw"
)

// ImageInfo is one stored frame. Live frames came from the game through
// the controller (a screenshot, an input's after-frame, a judged frame of
// a run); only they count as measurements.
type ImageInfo struct {
	ID     string    `json:"id"`
	Path   string    `json:"path"`
	Model  string    `json:"model,omitempty"`
	Width  int       `json:"width"`
	Height int       `json:"height"`
	MW     int       `json:"model_width,omitempty"`
	MH     int       `json:"model_height,omitempty"`
	Live   bool      `json:"live"`
	Source string    `json:"source"`
	At     time.Time `json:"at"`
}

// images stores frames under the session directory: the full frame as
// <id>.png and the copy the model sees, downscaled to longSide, as
// <id>.model.png. Frames decoded in this process stay in memory, so a
// backend receives the image value it produced.
type images struct {
	dir      string
	longSide int
	mu       sync.Mutex
	list     *[]ImageInfo
	cache    map[string]image.Image
}

func newImages(sessionDir string, longSide int, list *[]ImageInfo) *images {
	return &images{dir: sessionDir, longSide: longSide, list: list, cache: map[string]image.Image{}}
}

func (s *images) info(id string) (ImageInfo, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, i := range *s.list {
		if i.ID == id {
			return i, true
		}
	}
	return ImageInfo{}, false
}

// add stores img and returns its info.
func (s *images) add(img image.Image, source string, live bool) (ImageInfo, error) {
	s.mu.Lock()
	id := fmt.Sprintf("img-%04d", len(*s.list)+1)
	s.mu.Unlock()
	b := img.Bounds()
	info := ImageInfo{ID: id, Path: filepath.ToSlash(filepath.Join("images", id+".png")), Width: b.Dx(), Height: b.Dy(), Live: live, Source: source, At: time.Now().UTC()}
	if err := writePNG(filepath.Join(s.dir, info.Path), img); err != nil {
		return info, err
	}
	small := downscale(img, s.longSide)
	info.Model = filepath.ToSlash(filepath.Join("images", id+".model.png"))
	info.MW, info.MH = small.Bounds().Dx(), small.Bounds().Dy()
	if err := writePNG(filepath.Join(s.dir, info.Model), small); err != nil {
		return info, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	*s.list = append(*s.list, info)
	s.cache[id] = img
	return info, nil
}

// get returns the frame, from memory or from its file.
func (s *images) get(id string) (image.Image, ImageInfo, error) {
	info, ok := s.info(id)
	if !ok {
		return nil, info, fmt.Errorf("unknown image %q", id)
	}
	s.mu.Lock()
	img := s.cache[id]
	s.mu.Unlock()
	if img != nil {
		return img, info, nil
	}
	f, err := os.Open(filepath.Join(s.dir, filepath.FromSlash(info.Path)))
	if err != nil {
		return nil, info, err
	}
	defer f.Close()
	img, err = png.Decode(f)
	if err != nil {
		return nil, info, err
	}
	s.mu.Lock()
	s.cache[id] = img
	s.mu.Unlock()
	return img, info, nil
}

// dataURL is the model copy of id, or of a crop of it downscaled anew.
func (s *images) dataURL(id string, crop *[4]int) (string, int, int, error) {
	img, info, err := s.get(id)
	if err != nil {
		return "", 0, 0, err
	}
	var out image.Image
	if crop == nil && info.Model != "" {
		data, err := os.ReadFile(filepath.Join(s.dir, filepath.FromSlash(info.Model)))
		if err != nil {
			return "", 0, 0, err
		}
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(data), info.MW, info.MH, nil
	}
	out = img
	if crop != nil {
		r, err := rectIn(*crop, img.Bounds())
		if err != nil {
			return "", 0, 0, err
		}
		out = subImage(img, r)
	}
	out = downscale(out, s.longSide)
	var b bytes.Buffer
	if err := png.Encode(&b, out); err != nil {
		return "", 0, 0, err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes()), out.Bounds().Dx(), out.Bounds().Dy(), nil
}

// downscale keeps img when its long side fits, and never upscales.
func downscale(img image.Image, longSide int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	long := max(w, h)
	if longSide <= 0 || long <= longSide {
		return img
	}
	nw, nh := max(1, w*longSide/long), max(1, h*longSide/long)
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return dst
}

// subImage copies r of img into a new image whose origin is (0, 0).
func subImage(img image.Image, r image.Rectangle) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(dst, dst.Bounds(), img, r.Min, draw.Src)
	return dst
}

// rectIn converts [x, y, w, h] to a rectangle that must lie inside b.
func rectIn(r [4]int, b image.Rectangle) (image.Rectangle, error) {
	rect := image.Rect(b.Min.X+r[0], b.Min.Y+r[1], b.Min.X+r[0]+r[2], b.Min.Y+r[1]+r[3])
	if r[2] <= 0 || r[3] <= 0 || !rect.In(b) {
		return image.Rectangle{}, fmt.Errorf("rect %v is not a nonempty rectangle inside the %dx%d frame", r, b.Dx(), b.Dy())
	}
	return rect, nil
}

func writePNG(path string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		return err
	}
	return os.WriteFile(path, b.Bytes(), 0o600)
}
