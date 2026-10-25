package loop

import (
	"context"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/maa"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	xdraw "golang.org/x/image/draw"
)

// Optional native OCR fixture: read saved numeric fields through production
// recognition and extraction, with no controller, capture or input methods.
func TestOCRTextGroupSavedNumericFields(t *testing.T) {
	path := os.Getenv("ALICELOOP_NUMERIC_FIXTURE")
	if path == "" {
		t.Skip("set ALICELOOP_NUMERIC_FIXTURE to saved-frame numeric assets")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Source string
		Fields []struct {
			Name, Want string
			ROI        recipe.ROI
		}
	}
	if err := json.Unmarshal(data, &fixture); err != nil || len(fixture.Fields) == 0 {
		t.Fatalf("invalid numeric fixture: %v", err)
	}
	c, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	local := &maa.LocalOCR{RuntimeDir: c.RuntimeDir, LibraryPath: c.MAALibPath, ResourcePath: c.MAAResourcePath}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := local.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	e := Engine{Driver: focusLocalOCR{local: local}}
	f, err := os.Open(fixture.Source)
	if err != nil {
		t.Fatal(err)
	}
	src, err := png.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, width := range []int{1200, 1600, 2000} {
		im := image.NewRGBA(image.Rect(0, 0, width, width*src.Bounds().Dy()/src.Bounds().Dx()))
		xdraw.CatmullRom.Scale(im, im.Bounds(), src, src.Bounds(), xdraw.Src, nil)
		readings := map[string]string{}
		var names []string
		for _, field := range fixture.Fields {
			text, blocks, err := e.recognizeROI(ctx, im, field.Name, field.ROI, nil)
			if err != nil || text != field.Want {
				t.Errorf("width=%d field=%s got=%q want=%q error=%v", width, field.Name, text, field.Want, err)
			}
			t.Logf("width=%d field=%s reading=%q source_blocks=%+v", width, field.Name, text, blocks)
			readings[field.Name], names = text, append(names, field.Name)
		}
		if _, err := recipe.CaptureNumbers(names, readings, 0); err != nil {
			t.Errorf("width=%d numeric snapshot rejected extracted fields: %v", width, err)
		}
	}
}
