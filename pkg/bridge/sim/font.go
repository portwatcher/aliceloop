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
// tried first (an empty one is skipped).
func SystemCJKFace(size float64, extra ...string) (font.Face, error) {
	candidates := append([]string(nil), extra...)
	switch runtime.GOOS {
	case "windows":
		dir := filepath.Join(os.Getenv("WINDIR"), "Fonts")
		candidates = append(candidates, filepath.Join(dir, "simhei.ttf"), filepath.Join(dir, "msyh.ttc"), filepath.Join(dir, "simsun.ttc"))
	case "darwin":
		candidates = append(candidates, "/System/Library/Fonts/PingFang.ttc", "/System/Library/Fonts/STHeiti Medium.ttc", "/Library/Fonts/Arial Unicode.ttf")
	default:
		candidates = append(candidates, "/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc", "/usr/share/fonts/noto-cjk/NotoSansCJK-Regular.ttc", "/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc")
	}
	for _, path := range candidates {
		if path == "" {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var f *opentype.Font
		if c, err := opentype.ParseCollection(data); err == nil && c.NumFonts() > 0 {
			if f, err = c.Font(0); err != nil {
				continue
			}
		} else if f, err = opentype.Parse(data); err != nil {
			continue
		}
		if face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull}); err == nil {
			return face, nil
		}
	}
	return nil, errors.New("no CJK system font found (set ALICELOOP_TEST_CJK_FONT)")
}
