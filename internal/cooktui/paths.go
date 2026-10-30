package cooktui

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// File references in the prompt, the way a terminal produces them when a
// file is dragged onto it or a path is pasted: absolute, ~/, ./ or
// relative paths, quoted when they hold spaces, file:// URLs, several at
// once. Whether a reference becomes an attachment is decided by the file
// system: text that merely contains a slash ("and/or") names nothing and
// stays prompt text.

// token is one whitespace-separated piece of text; quoted pieces keep
// their spaces and lose the quotes. start and end index the original
// text.
type token struct {
	text       string
	quoted     bool
	start, end int
}

// tokens splits s at whitespace outside quotes. Outside Windows a
// backslash escapes the next character ("My\ Game"), as macOS and Linux
// terminals write dragged paths.
func tokens(s string) []token {
	var out []token
	var cur strings.Builder
	in, quote, quoted, start := false, rune(0), false, 0
	escapes := runtime.GOOS != "windows"
	rs := []rune(s)
	pos := func(i int) int { return len(string(rs[:i])) }
	flush := func(i int) {
		if in {
			out = append(out, token{text: cur.String(), quoted: quoted, start: start, end: pos(i)})
		}
		cur.Reset()
		in, quoted = false, false
	}
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
				continue
			}
			cur.WriteRune(r)
		case escapes && r == '\\' && i+1 < len(rs):
			if !in {
				in, start = true, pos(i)
			}
			i++
			cur.WriteRune(rs[i])
		case r == '"' || r == '\'':
			if !in {
				in, start = true, pos(i)
			}
			quote, quoted = r, true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			flush(i)
		default:
			if !in {
				in, start = true, pos(i)
			}
			cur.WriteRune(r)
		}
	}
	flush(len(rs))
	return out
}

var (
	drive     = regexp.MustCompile(`^[A-Za-z]:[\\/]`)
	msysDrive = regexp.MustCompile(`^/([A-Za-z])(/|$)`)
)

// pathOf returns the file system path a token names when it looks like a
// path: quoted, a file:// URL, ~/…, absolute, ./ or ../, or holding a
// separator. explicit is false for a bare word, which is a path only when
// it is a whole paste on its own.
func pathOf(t token) (path string, explicit bool) {
	s := t.text
	if s == "" {
		return "", false
	}
	if strings.HasPrefix(strings.ToLower(s), "file://") {
		u, err := url.Parse(s)
		if err != nil || (u.Host != "" && u.Host != "localhost") {
			return "", false
		}
		p := u.Path
		if drive.MatchString(strings.TrimPrefix(p, "/")) {
			p = strings.TrimPrefix(p, "/")
		}
		return filepath.FromSlash(p), true
	}
	if s == "~" || strings.HasPrefix(s, "~/") || strings.HasPrefix(s, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", false
		}
		return filepath.Join(home, s[1:]), true
	}
	if t.quoted || strings.ContainsAny(s, `/\`) || drive.MatchString(s) {
		return s, true
	}
	return s, false
}

// candidates are the paths a stat may check for s: on Windows an MSYS path
// (/c/Users/…, what Git Bash's mintty writes) is also tried as C:\Users\….
func candidates(p string) []string {
	out := []string{p}
	if runtime.GOOS == "windows" {
		if m := msysDrive.FindStringSubmatch(p); m != nil {
			out = append(out, strings.ToUpper(m[1])+`:\`+filepath.FromSlash(strings.TrimPrefix(p[len(m[0]):], "/")))
		}
	}
	return out
}

// pastedPaths returns the paths of a paste made only of file references
// (one or more; a lone bare word counts, so an installed recipe's name can
// be pasted), or nil when any part of it is prose. exists says whether a
// path names something attachable.
func pastedPaths(s string, exists func(string) (string, bool)) []string {
	ts := tokens(strings.TrimSpace(s))
	if len(ts) == 0 {
		return nil
	}
	var out []string
	for _, t := range ts {
		p, explicit := pathOf(t)
		if !explicit && len(ts) > 1 {
			return nil
		}
		resolved, ok := exists(p)
		if !ok {
			return nil
		}
		out = append(out, resolved)
	}
	return out
}

// typedPaths finds the file references in prompt text that name something
// (bare words never count), and returns the text without them.
func typedPaths(s string, exists func(string) (string, bool)) (rest string, paths []string) {
	var b strings.Builder
	last := 0
	for _, t := range tokens(s) {
		p, explicit := pathOf(t)
		if !explicit {
			continue
		}
		resolved, ok := exists(p)
		if !ok {
			continue
		}
		b.WriteString(s[last:t.start])
		last = t.end
		paths = append(paths, resolved)
	}
	b.WriteString(s[last:])
	if len(paths) == 0 {
		return s, nil
	}
	lines := strings.Split(b.String(), "\n")
	for i, l := range lines {
		lines[i] = strings.Join(strings.Fields(l), " ")
	}
	return strings.TrimSpace(strings.Join(lines, "\n")), paths
}

// statPath reports the first candidate of p that exists.
func statPath(p string) (string, bool) {
	for _, c := range candidates(p) {
		if _, err := os.Stat(c); err == nil {
			return c, true
		}
	}
	return "", false
}
