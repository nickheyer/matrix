package main

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nickheyer/matrix/examples/3d/render3d"
)

const spinRate = 0.6

func defaultStoreDir() string {
	dir, err := os.UserCacheDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "matrix-3d-renderer-demo", "models")
}

func tildePath(path string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(path, home) {
		return "~" + path[len(home):]
	}
	return path
}

func expandHome(path string) string {
	if rest, ok := strings.CutPrefix(path, "~"); ok && (rest == "" || rest[0] == '/') {
		if home, err := os.UserHomeDir(); err == nil {
			return home + rest
		}
	}
	return path
}

// paths a terminal pastes for dropped files
func droppedPaths(text string) []string {
	var out []string
	for _, word := range shellWords(text) {
		if u, err := url.Parse(word); err == nil && u.Scheme == "file" {
			word = u.Path
		}
		word = expandHome(strings.TrimSpace(word))
		if word == "" {
			continue
		}
		if info, err := os.Stat(word); err == nil && !info.IsDir() {
			out = append(out, word)
		}
	}
	return out
}

func shellWords(text string) []string {
	var words []string
	var cur strings.Builder
	var quote rune
	started, escaped := false, false
	flush := func() {
		if started {
			words = append(words, cur.String())
		}
		cur.Reset()
		started = false
	}
	for _, r := range text {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'':
			escaped, started = true, true
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			cur.WriteRune(r)
		case r == '\'' || r == '"':
			quote, started = r, true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			flush()
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	flush()
	return words
}

// off ui goroutine, one file at a time
func importAll(store *render3d.Store, paths []string, done func(path string, m render3d.Model, err error)) {
	go func() {
		for _, p := range paths {
			m, err := store.Import(p)
			done(p, m, err)
		}
	}()
}

func count(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func source(m render3d.Model) string {
	switch {
	case m.Builtin:
		return "built-in"
	case m.Format == render3d.FormatAuto:
		return "mesh"
	}
	return m.Format.String()
}

func statsLine(m render3d.Model) string {
	return fmt.Sprintf("%s △ · %s", count(m.Stats.Triangles), source(m))
}

func renderTime(d time.Duration) string {
	return fmt.Sprintf("%.1f ms", float64(d.Microseconds())/1000)
}

func nextShading(s render3d.Shading) render3d.Shading {
	all := render3d.Shadings()
	return all[(slices.Index(all, s)+1)%len(all)]
}

func methodChoices() []render3d.Method {
	return append([]render3d.Method{render3d.MethodAuto}, render3d.Methods()...)
}

func nextMethod(m render3d.Method, ok func(render3d.Method) bool) render3d.Method {
	all := methodChoices()
	i := slices.Index(all, m)
	for range all {
		i = (i + 1) % len(all)
		if ok(all[i]) {
			return all[i]
		}
	}
	return m
}

func shortMethod(m render3d.Method) string {
	switch m {
	case render3d.MethodHalfBlock:
		return "Half"
	case render3d.MethodQuadrant:
		return "Quad"
	case render3d.MethodSextant:
		return "Sext"
	}
	return m.String()
}

func shortShading(s render3d.Shading) string {
	if s == render3d.SolidWire {
		return "Solid+wire"
	}
	return s.String()
}

func flip(a render3d.UpAxis) render3d.UpAxis {
	if a == render3d.UpZ {
		return render3d.UpY
	}
	return render3d.UpZ
}
