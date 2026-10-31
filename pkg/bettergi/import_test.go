package bettergi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

var fixtureScripts = filepath.Join("testdata", "scripts")

func importFixture(t *testing.T, mapDir string) (*Manifest, string) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "pack")
	m, err := Import(Options{Scripts: fixtureScripts, Map: mapDir, Out: out})
	if err != nil {
		t.Fatal(err)
	}
	return m, out
}

func routeByOrigin(t *testing.T, m *Manifest, suffix string) RouteEntry {
	t.Helper()
	for _, r := range m.Routes {
		if strings.HasSuffix(r.Origin, suffix) {
			return r
		}
	}
	t.Fatalf("no route %s", suffix)
	return RouteEntry{}
}

func TestImportClassifiesEveryRoute(t *testing.T) {
	m, out := importFixture(t, "")
	if len(m.Routes) != 7 {
		t.Fatalf("%d routes; every file must be listed, broken ones included", len(m.Routes))
	}
	cases := []struct {
		origin, status, withoutLocalizer string
	}{
		{"测试花/01-测试花-蒙德-风起地.json", string(EngineGap), string(EngineGap)},
		{"其他/01-测试花-复制.json", string(EngineGap), string(EngineGap)},
		{"02-测试怪-璃月-混合.json", string(EngineGap), string(EngineGap)},
		{"03-测试矿-步行.json", string(NeedsData), Runnable},
		{"04-层岩-测试.json", string(OutOfFrame), string(OutOfFrame)},
		{"05-未来版本.json", string(OutOfFrame), string(OutOfFrame)},
		{"06-损坏.json", string(Invalid), string(Invalid)},
	}
	for _, c := range cases {
		r := routeByOrigin(t, m, c.origin)
		if r.Status != c.status || r.StatusWithout(LocalizerSubject) != c.withoutLocalizer {
			t.Errorf("%s: status %s / %s, want %s / %s; gaps %+v", c.origin, r.Status, r.StatusWithout(LocalizerSubject), c.status, c.withoutLocalizer, r.Gaps)
		}
	}
	mixed := routeByOrigin(t, m, "02-测试怪-璃月-混合.json")
	subjects := map[string]Class{}
	for _, g := range mixed.Gaps {
		subjects[g.Subject] = g.Class
	}
	for s, c := range map[string]Class{
		LocalizerSubject: NeedsData, "type teleport": EngineGap, "type orientation": EngineGap,
		"move_mode dash": EngineGap, "move_mode fly": EngineGap, "action fight": EngineGap, "action stop_flying(1000)": EngineGap,
		"action combat_script(钟离 e(hold))": NeedsData, "action combat_script(万叶 e(wait,hold),attack(0.2))": EngineGap,
	} {
		if subjects[s] != c {
			t.Errorf("02 gap %q = %q, want %s", s, subjects[s], c)
		}
	}
	for _, s := range []string{"auto_pick", "action combat_script(wait(0.2))", "action log_output(完成)", "move_mode walk", "type path", "type target"} {
		if _, ok := subjects[s]; ok {
			t.Errorf("02 must not list %q as a gap", s)
		}
	}
	if !strings.Contains(strings.Join(mixed.Actions, ","), "stop_flying") {
		t.Errorf("actions %v", mixed.Actions)
	}
	if g := routeByOrigin(t, m, "05-未来版本.json").Gaps[0]; g.Subject != "bgi_version 0.99.0" {
		t.Errorf("future route gap %+v", g)
	}
	if g := routeByOrigin(t, m, "04-层岩-测试.json").Gaps[0]; g.Subject != "map_name TheChasm" {
		t.Errorf("chasm route gap %+v", g)
	}

	// Files: one node.Route per convertible route, named from info.name,
	// with the duplicate name disambiguated; verbatim BetterGI files.
	first, dup := routeByOrigin(t, m, "测试花/01-测试花-蒙德-风起地.json"), routeByOrigin(t, m, "其他/01-测试花-复制.json")
	if first.Path == dup.Path || !strings.HasPrefix(first.Path, "routes/01-测试花-蒙德-风起地") || !strings.HasPrefix(dup.Path, "routes/01-测试花-蒙德-风起地") || !strings.Contains(first.Path+dup.Path, "~") {
		t.Errorf("paths %s %s", first.Path, dup.Path)
	}
	if routeByOrigin(t, m, "06-损坏.json").Path != "" {
		t.Error("a broken route must have no attachment")
	}
	var r node.Route
	if err := decodeStrict(filepath.Join(out, filepath.FromSlash(first.Path)), &r); err != nil || r.Frame != TeyvatFrameID || r.Waypoints[0].X != 2470.25 {
		t.Errorf("route attachment %+v, %v", r, err)
	}
	chasm := routeByOrigin(t, m, "04-层岩-测试.json")
	r = node.Route{}
	if err := decodeStrict(filepath.Join(out, filepath.FromSlash(chasm.Path)), &r); err != nil || r.Frame != "" || r.Units != "bettergi_game" {
		t.Errorf("out-of-frame route attachment %+v, %v", r, err)
	}
	src, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(first.Source)))
	if err != nil || !strings.Contains(string(src), `"frame": "map.json"`) || !strings.Contains(string(src), "\r\n") {
		t.Errorf("verbatim route: %v", err)
	}

	// Combat strategies.
	byName := map[string]CombatEntry{}
	for _, c := range m.Combat {
		byName[c.Origin] = c
	}
	if byName["测试队-副本.txt"].Verdict.Class != NeedsData || byName["鼠标宏.txt"].Verdict.Class != EngineGap || byName["新格式.json"].Verdict.Class != EngineGap || byName["新格式.json"].Path != "" {
		t.Errorf("combat %+v", m.Combat)
	}
	var s Script
	if err := decodeStrict(filepath.Join(out, filepath.FromSlash(byName["测试队-副本.txt"].Path)), &s); err != nil || len(s.Characters) != 3 {
		t.Errorf("combat macro %+v, %v", s, err)
	}

	// The frame and map description.
	var desc MapDescription
	if err := decodeStrict(filepath.Join(out, "map.json"), &desc); err != nil {
		t.Fatal(err)
	}
	if desc.Image.Status != NotSupplied || desc.Origin != [2]int{32768, 24576} || desc.BlockWidth != 2048 || desc.Covers.MaxBGIVersion != FrameSourceVersion {
		t.Errorf("map.json %+v", desc)
	}
	if m.Source.ScriptsLicense != "none" {
		t.Errorf("license %q", m.Source.ScriptsLicense)
	}
}

func TestImportReportSaysWhatRunsAndWhy(t *testing.T) {
	m, out := importFixture(t, "")
	raw, err := os.ReadFile(filepath.Join(out, ReportFile))
	if err != nil {
		t.Fatal(err)
	}
	report := string(raw)
	if report != Report(m) {
		t.Fatalf("the report on disk differs from the manifest's:\n%s\n----\n%s", report, Report(m))
	}
	for _, want := range []string{
		"**Runnable today: 0.**",
		"| runnable | 0 | 1 |",
		"| needs_data | 1 | 0 |",
		"| engine_gap | 3 | 3 |",
		"| out_of_frame | 2 | 2 |",
		"| invalid | 1 | 1 |",
		"has no license file",
		"never copied into a pack",
		"- teleport waypoints — teleport to coordinate",
		"- fight\n", "- stop_flying\n",
		"| log_output | 1 | 1 | mapped | DoNothing |",
		"`moveby`", "`dash`",
		"| 06-损坏 | 其他/06-损坏.json | invalid |",
		"| 03-测试矿-步行 | 矿物/03-测试矿-步行.json | needs_data | runnable |",
		"map_name TheChasm (out_of_frame)",
		"bgi_version 0.99.0 (out_of_frame)",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("report lacks %q", want)
		}
	}
	if strings.Contains(report, "- log_output") {
		t.Error("log_output maps to DoNothing and must not be listed as a gap")
	}
}

func TestImportReferencesTheMapWithoutCopyingIt(t *testing.T) {
	mapDir := t.TempDir()
	image := []byte("not really a png")
	for name, data := range map[string][]byte{
		"Teyvat_0_2048.png":          image,
		"Teyvat_0_256.png":           []byte("smaller"),
		"Teyvat_0_2048_SIFT.kp.bin":  []byte("features"),
		"Teyvat_0_2048_SIFT.mat.png": []byte("descriptors"),
	} {
		if err := os.WriteFile(filepath.Join(mapDir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m, out := importFixture(t, mapDir)
	img := m.External[0]
	if img.Status != Supplied || img.SHA256 != recipe.Hash(image) || !strings.HasSuffix(img.Path, "/Teyvat_0_2048.png") || img.Kind != recipe.KindWorldMap {
		t.Fatalf("external map %+v", img)
	}
	var desc MapDescription
	if err := decodeStrict(filepath.Join(out, "map.json"), &desc); err != nil || len(desc.Features) != 2 || desc.Image.Status != Supplied {
		t.Fatalf("map.json %+v, %v", desc, err)
	}
	err := filepath.Walk(out, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() && (strings.HasSuffix(p, ".png") || strings.HasSuffix(p, ".bin")) {
			t.Errorf("pack contains %s", p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestValidateRefusesTamperedOrInconsistentPacks(t *testing.T) {
	m, out := importFixture(t, "")
	route := routeByOrigin(t, m, "03-测试矿-步行.json")
	p := filepath.Join(out, filepath.FromSlash(route.Path))
	if err := os.WriteFile(p, []byte(`{"id": "x", "waypoints": []}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Validate(out); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("tampered route: %v", err)
	}

	m, out = importFixture(t, "")
	m.ActionNodes = m.ActionNodes[1:]
	data, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(filepath.Join(out, ManifestFile), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Validate(out); err == nil || !strings.Contains(err.Error(), "does not list") {
		t.Fatalf("missing action node: %v", err)
	}

	if _, err := Import(Options{Scripts: fixtureScripts, Out: out}); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Fatalf("non-empty output: %v", err)
	}
	if _, err := Import(Options{Scripts: t.TempDir(), Out: filepath.Join(t.TempDir(), "x")}); err == nil {
		t.Fatal("a directory without repo/pathing is not a scripts checkout")
	}
}

func TestFileNames(t *testing.T) {
	for in, want := range map[string]string{
		"01-甜甜花-蒙德":     "01-甜甜花-蒙德",
		`a/b\c:d*?"<>|`: "a_b_c_d______",
		"trailing. . ":  "trailing",
		"..":            "fallback",
		"CON":           "_CON",
		"":              "fallback",
	} {
		if got := fileName(in, "fallback"); got != want {
			t.Errorf("fileName(%q) = %q, want %q", in, got, want)
		}
	}
}
