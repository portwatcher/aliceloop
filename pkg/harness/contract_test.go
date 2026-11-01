package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/runrecipe"
)

// The contract page quotes lists and passages of the code between markers
// (docs/contract.md §0); these tests keep each one equal to its source.

const contractPage = "docs/contract.md"

var codeSpan = regexp.MustCompile("`([^`]+)`")

func readDoc(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

// between is the text between the open and close markers following open.
func between(t *testing.T, doc, open, close string) string {
	t.Helper()
	_, rest, ok := strings.Cut(doc, open)
	if !ok {
		t.Fatalf("%s has no %s marker: put it back around the passage it marked", contractPage, open)
	}
	body, _, ok := strings.Cut(rest, close)
	if !ok {
		t.Fatalf("%s: %s is not closed by %s", contractPage, open, close)
	}
	return body
}

// syncRows reads the table between <!-- sync:name --> and <!-- /sync -->:
// each body row's cells and its keys, the code spans of its first cell
// that has any.
func syncRows(t *testing.T, doc, name string) (keys []string, cells map[string][]string) {
	t.Helper()
	cells = map[string][]string{}
	var rows []string
	for _, line := range strings.Split(between(t, doc, "<!-- sync:"+name+" -->", "<!-- /sync -->"), "\n") {
		if strings.HasPrefix(line, "|") {
			rows = append(rows, line)
		}
	}
	if len(rows) < 3 {
		t.Fatalf("%s sync:%s has no table rows", contractPage, name)
	}
	for _, row := range rows[2:] {
		cs := strings.Split(strings.Trim(row, "|"), "|")
		for i := range cs {
			cs[i] = strings.TrimSpace(cs[i])
		}
		var found []string
		for _, c := range cs {
			for _, m := range codeSpan.FindAllStringSubmatch(c, -1) {
				found = append(found, m[1])
			}
			if len(found) > 0 {
				break
			}
		}
		if len(found) == 0 {
			t.Fatalf("%s sync:%s: row %q names nothing in backticks", contractPage, name, row)
		}
		for _, k := range found {
			if cells[k] != nil {
				t.Errorf("%s sync:%s lists %s twice", contractPage, name, k)
			}
			keys, cells[k] = append(keys, k), cs
		}
	}
	return keys, cells
}

// sameSet reports, naming both sides, how the page's list differs from the
// code's.
func sameSet(t *testing.T, table string, page, code []string, source string) {
	t.Helper()
	var missing, extra []string
	for _, c := range code {
		if !slices.Contains(page, c) {
			missing = append(missing, c)
		}
	}
	for _, p := range page {
		if !slices.Contains(code, p) {
			extra = append(extra, p)
		}
	}
	var diff []string
	if len(missing) > 0 {
		diff = append(diff, fmt.Sprintf("the page lacks %v", missing))
	}
	if len(extra) > 0 {
		diff = append(diff, fmt.Sprintf("the page has %v, which the code does not", extra))
	}
	if len(diff) > 0 {
		t.Errorf("%s sync:%s differs from %s: %s. Update the table to the code, or, if the page states the intended contract, change the code in the same commit.",
			contractPage, table, source, strings.Join(diff, "; "))
	}
}

// jsonKeys are the JSON names of a struct's fields, an embedded struct's
// included.
func jsonKeys(typ reflect.Type) []string {
	var out []string
	for i := range typ.NumField() {
		f := typ.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		switch {
		case f.Anonymous && name == "":
			out = append(out, jsonKeys(f.Type)...)
		case name != "" && name != "-":
			out = append(out, name)
		}
	}
	return out
}

func TestContractTools(t *testing.T) {
	doc := readDoc(t, contractPage)
	page, cells := syncRows(t, doc, "tools")
	b := &Build{}
	groups := []struct {
		register func()
		groups   []string
	}{
		{b.setupTools, []string{"setup", "end"}},
		{b.observeTools, []string{"observe"}},
		{b.recipeTools, []string{"recipe"}},
		{b.liveTools, []string{"live"}},
		{b.mapTools, []string{"maps"}},
	}
	for _, g := range groups {
		b.tools, b.byName = nil, nil
		g.register()
		for _, tl := range b.tools {
			if c := cells[tl.name]; c != nil && !slices.Contains(g.groups, c[0]) {
				t.Errorf("%s sync:tools puts %s in group %q; it is registered with the %v tools", contractPage, tl.name, c[0], g.groups)
			}
		}
	}
	b.registerTools()
	var code []string
	for _, tl := range b.tools {
		code = append(code, tl.name)
	}
	sameSet(t, "tools", page, code, "the tools registerTools registers (pkg/harness/tools*.go)")
}

func TestContractNodeTypes(t *testing.T) {
	doc := readDoc(t, contractPage)
	for _, kind := range []struct {
		table  string
		code   []string
		alice  []string
		source string
	}{
		{"recognitions", recipe.RecognitionTypes(), node.Recognitions, "recipe.RecognitionTypes (pkg/recipe/validate.go)"},
		{"actions", recipe.ActionTypes(), node.Actions, "recipe.ActionTypes (pkg/recipe/validate.go)"},
	} {
		page, cells := syncRows(t, doc, kind.table)
		sameSet(t, kind.table, page, kind.code, kind.source)
		for _, typ := range page {
			want := "Maa"
			if slices.Contains(kind.alice, typ) {
				want = "AliceLoop"
			}
			if got := cells[typ][1]; got != want {
				t.Errorf("%s sync:%s says %s is from %s; pkg/node registers %v as AliceLoop's, so it is from %s", contractPage, kind.table, typ, got, kind.alice, want)
			}
		}
	}
}

func TestContractAttachmentKinds(t *testing.T) {
	doc := readDoc(t, contractPage)
	page, _ := syncRows(t, doc, "attachments")
	sameSet(t, "attachments", page, AttachKinds, "harness.AttachKinds (pkg/harness/attach.go)")
	page, _ = syncRows(t, doc, "recipe-attachments")
	sameSet(t, "recipe-attachments", page, recipe.AttachmentKinds, "recipe.AttachmentKinds (pkg/recipe/files.go)")
}

func TestContractStatuses(t *testing.T) {
	page, _ := syncRows(t, readDoc(t, contractPage), "statuses")
	sameSet(t, "statuses", page, []string{StatusVerified, StatusCapped, StatusEngineGap, StatusStopped}, "the end statuses in pkg/harness/session.go")
}

func TestContractProviders(t *testing.T) {
	page, _ := syncRows(t, readDoc(t, contractPage), "providers")
	sameSet(t, "providers", page, decider.Names(), "decider.Names (pkg/decider/provider.go)")
}

func TestContractRecords(t *testing.T) {
	doc := readDoc(t, contractPage)
	for _, r := range []struct {
		table  string
		value  any
		source string
	}{
		{"recipe-fields", recipe.Recipe{}, "recipe.Recipe (pkg/recipe/recipe.go)"},
		{"game-fields", recipe.Game{}, "recipe.Game (pkg/recipe/manifest.go)"},
		{"run-record", runrecipe.Record{}, "runrecipe.Record and maaext.PlanReport (run.json)"},
		{"model-record", runrecipe.ModelRecord{}, "runrecipe.ModelRecord (run.json's model)"},
		{"cook-record", CookRecord{}, "harness.CookRecord (cook.json)"},
	} {
		page, _ := syncRows(t, doc, r.table)
		sameSet(t, r.table, page, jsonKeys(reflect.TypeOf(r.value)), r.source)
	}
}

// guideSection is the body of a "# heading" section of the Guide.
func guideSection(t *testing.T, heading string) string {
	t.Helper()
	var body []string
	in := false
	for _, line := range strings.Split(Guide, "\n") {
		if strings.HasPrefix(line, "# ") {
			in = strings.HasPrefix(line, "# "+heading)
			continue
		}
		if in {
			body = append(body, line)
		}
	}
	if len(body) == 0 {
		t.Fatalf("harness.Guide has no section %q: the contract quotes it; rename the marker's section in the test or restore the heading", heading)
	}
	return strings.Join(body, "\n")
}

// The Guide is the only description of recipe.json a cook's model reads, so a
// field it does not name is a field no cook writes. version the harness writes.
func TestGuideNamesEveryRecipeField(t *testing.T) {
	section := guideSection(t, "The recipe (recipe.json)")
	for _, typ := range []any{recipe.Recipe{}, recipe.Game{}, recipe.Entry{}, recipe.Repeat{}, recipe.Recovery{}} {
		for _, key := range jsonKeys(reflect.TypeOf(typ)) {
			if key != "version" && !regexp.MustCompile(`\b`+key+`\b`).MatchString(section) {
				t.Errorf("harness.Guide's recipe section does not name %s of %T", key, typ)
			}
		}
	}
}

func TestContractGuidePassages(t *testing.T) {
	doc := readDoc(t, contractPage)
	for marker, heading := range map[string]string{"measurement": "The measurement rule", "done": "Done criteria"} {
		var lines []string
		for _, line := range strings.Split(between(t, doc, "<!-- guide:"+marker+" -->", "<!-- /guide -->"), "\n") {
			if !strings.HasPrefix(line, "```") {
				lines = append(lines, line)
			}
		}
		page, code := strings.Fields(strings.Join(lines, "\n")), strings.Fields(guideSection(t, heading))
		if !slices.Equal(page, code) {
			i := 0
			for i < min(len(page), len(code)) && page[i] == code[i] {
				i++
			}
			t.Errorf("%s guide:%s is not harness.Guide's %q section (pkg/harness/prompt.go); they part at word %d (page %q, Guide %q). "+
				"Copy the Guide's text into the page; change the rule itself in prompt.go first.",
				contractPage, marker, heading, i, strings.Join(page[i:min(i+6, len(page))], " "), strings.Join(code[i:min(i+6, len(code))], " "))
		}
	}
}

// Every test a clause cites as its proof exists.
func TestContractCitesExistingTests(t *testing.T) {
	cited := regexp.MustCompile("`(Test[A-Za-z0-9_]+)`").FindAllStringSubmatch(readDoc(t, contractPage), -1)
	if len(cited) == 0 {
		t.Fatalf("%s cites no tests", contractPage)
	}
	defined := map[string]bool{}
	decl := regexp.MustCompile(`(?m)^func (Test[A-Za-z0-9_]+)\(`)
	err := filepath.WalkDir(filepath.Join("..", ".."), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, "_test.go") {
			return err
		}
		data, err := os.ReadFile(p)
		for _, m := range decl.FindAllStringSubmatch(string(data), -1) {
			defined[m[1]] = true
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range cited {
		if !defined[m[1]] {
			t.Errorf("%s cites %s, which no test file defines: name the test that proves the clause now, or mark it not proved", contractPage, m[1])
		}
	}
}

// Every link to a clause, in the README and the docs, names an anchor the
// contract has.
func TestContractLinks(t *testing.T) {
	anchors := map[string]bool{}
	for _, m := range regexp.MustCompile(`<a id="([a-z0-9]+)"></a>`).FindAllStringSubmatch(readDoc(t, contractPage), -1) {
		anchors[m[1]] = true
	}
	files, err := filepath.Glob(filepath.Join("..", "..", "docs", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	link := regexp.MustCompile(`contract\.md#([A-Za-z0-9_-]+)`)
	for _, f := range append(files, filepath.Join("..", "..", "README.md")) {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range link.FindAllStringSubmatch(string(data), -1) {
			if !anchors[m[1]] {
				t.Errorf("%s links contract.md#%s, which is no clause anchor of %s", filepath.Base(f), m[1], contractPage)
			}
		}
	}
}
