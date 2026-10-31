package sim

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
)

// SystemCJKFace loads a system font with Chinese glyphs at size, so frames
// of the menu world can be read by MaaFramework's OCR. extra paths are
// tried first (an empty one is skipped); in a collection, the first font
// that parses is taken (x/image cannot parse wqy-zenhei's, for one).
func SystemCJKFace(size float64, extra ...string) (font.Face, error) {
	candidates := append([]string(nil), extra...)
	switch runtime.GOOS {
	case "windows":
		dir := filepath.Join(os.Getenv("WINDIR"), "Fonts")
		candidates = append(candidates, filepath.Join(dir, "simhei.ttf"), filepath.Join(dir, "msyh.ttc"), filepath.Join(dir, "simsun.ttc"))
	case "darwin":
		candidates = append(candidates, "/System/Library/Fonts/PingFang.ttc", "/System/Library/Fonts/STHeiti Medium.ttc", "/Library/Fonts/Arial Unicode.ttf")
	default:
		candidates = append(candidates, "/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc", "/usr/share/fonts/noto-cjk/NotoSansCJK-Regular.ttc",
			"/usr/share/fonts/truetype/droid/DroidSansFallbackFull.ttf", "/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc", "/usr/share/fonts/truetype/wqy/wqy-microhei.ttc")
	}
	for _, path := range candidates {
		if path == "" {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var fonts []*opentype.Font
		if c, err := opentype.ParseCollection(data); err == nil && c.NumFonts() > 0 {
			for i := range c.NumFonts() {
				if f, err := c.Font(i); err == nil {
					fonts = append(fonts, f)
				}
			}
		} else if f, err := opentype.Parse(data); err == nil {
			fonts = append(fonts, f)
		}
		for _, f := range fonts {
			if face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull}); err == nil {
				return face, nil
			}
		}
	}
	return nil, errors.New("no CJK system font found (set ALICELOOP_TEST_CJK_FONT)")
}
