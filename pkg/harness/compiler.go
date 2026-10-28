package harness

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/agent"
)

// Compiler is agent.Compiler over the harness: each compile request is one
// build into req.OutDir that must end verified. The task book becomes the
// build's task book, its attachment files are copied into the recipe
// directory for put_attachment, and a repair is appended as the owner's
// correction. Previous is not copied: a build starts from what OutDir
// holds, and an interrupted build continues with --resume instead.
type Compiler struct {
	// Options is the template of every build; RecipeDir, TaskBook and
	// Resume are set per request.
	Options Options
}

var _ agent.Compiler = Compiler{}

func (c Compiler) Compile(ctx context.Context, req agent.CompileRequest) error {
	o := c.Options
	o.RecipeDir, o.Resume = req.OutDir, ""
	book := req.Book.Text
	if len(req.Book.Attachments) > 0 {
		var names []string
		for _, a := range req.Book.Attachments {
			if err := copyAttachment(req.Book.AttachmentDir, req.OutDir, a.Path); err != nil {
				return err
			}
			names = append(names, fmt.Sprintf("%s (%s, %s)", a.ID, a.Kind, a.Path))
		}
		book += "\n\nAttachment files already in the recipe directory (register them with put_attachment): " + strings.Join(names, "; ")
	}
	if r := req.Repair; r != nil {
		if r.TaskBook != "" {
			book = r.TaskBook
		}
		book += fmt.Sprintf("\n\nCorrection after the last run (%s): %s", r.Class, r.Notes)
	}
	o.TaskBook = book
	b, err := Open(o)
	if err != nil {
		return err
	}
	defer b.Close()
	status, err := b.Run(ctx)
	if err != nil {
		return err
	}
	if status != StatusVerified {
		return fmt.Errorf("build %s ended %s%s: %s", b.S.ID, status, capSuffix(b.S.Cap), b.S.Reason)
	}
	return nil
}

func copyAttachment(from, to, rel string) error {
	clean := path.Clean(rel)
	if clean != rel || path.IsAbs(clean) || strings.HasPrefix(clean, "..") {
		return fmt.Errorf("attachment path %q is not a clean relative path", rel)
	}
	data, err := os.ReadFile(filepath.Join(from, filepath.FromSlash(clean)))
	if err != nil {
		return err
	}
	dst := filepath.Join(to, filepath.FromSlash(clean))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o644)
}
