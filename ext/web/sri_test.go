package web

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
)

var (
	startTagRe = regexp.MustCompile(`(?is)<([a-z][a-z0-9-]*)\b((?:[^>"']|"[^"]*"|'[^']*')*)>`)
	attrRe     = regexp.MustCompile(`(?s)([^\s"'=<>/]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>` + "`" + `]+)))?`)
	// An exact release: pkg@1.2.3/ (npm CDNs) or /1.2.3/ (cdnjs style), never a range or a tag.
	exactVersionRe = regexp.MustCompile(`(@|/)v?\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?/`)
	cssExternalRe  = regexp.MustCompile(`(?i)(@import|url\(\s*['"]?\s*(https?:)?//)`)
)

type pageRef struct {
	tag, url  string
	integrity string
	cors      string
	hasCORS   bool
}

func isExternalURL(u string) bool {
	u = strings.ToLower(strings.TrimSpace(u))
	return strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "//")
}

// externalRefs returns every external URL the page makes the browser load.
func externalRefs(page string) []pageRef {
	var refs []pageRef
	for _, m := range startTagRe.FindAllStringSubmatch(page, -1) {
		tag := strings.ToLower(m[1])
		attrs := map[string]string{}
		present := map[string]bool{}
		for _, a := range attrRe.FindAllStringSubmatch(m[2], -1) {
			name := strings.ToLower(a[1])
			present[name] = true
			attrs[name] = a[2] + a[3] + a[4]
		}
		for _, attr := range []string{"src", "href", "data", "srcset", "poster"} {
			if v, ok := attrs[attr]; ok && isExternalURL(v) {
				if tag == "a" && attr == "href" {
					continue // a link the user may follow, not something the page loads
				}
				refs = append(refs, pageRef{tag: tag, url: v, integrity: attrs["integrity"], cors: attrs["crossorigin"], hasCORS: present["crossorigin"]})
			}
		}
	}
	return refs
}

// validIntegrity reports whether s holds at least one sha384 or sha512 digest of the right length.
func validIntegrity(s string) bool {
	for _, tok := range strings.Fields(s) {
		alg, digest, ok := strings.Cut(tok, "-")
		if !ok {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(digest)
		if err != nil {
			continue
		}
		if alg == "sha384" && len(raw) == sha512.Size384 || alg == "sha512" && len(raw) == sha512.Size {
			return true
		}
	}
	return false
}

// subresourceProblems lists every way page loads a third-party resource unsafely.
func subresourceProblems(what, page string) []string {
	var problems []string
	refs := externalRefs(page)
	if len(refs) == 0 {
		problems = append(problems, what+": found no external script or stylesheet; the scanner no longer matches the page")
	}
	for _, r := range refs {
		switch {
		case r.tag != "script" && r.tag != "link":
			problems = append(problems, fmt.Sprintf("%s: <%s> loads %s, which cannot carry an integrity check; vendor it or use <script>/<link>", what, r.tag, r.url))
		case !strings.HasPrefix(strings.ToLower(r.url), "https://"):
			problems = append(problems, fmt.Sprintf("%s: %s is not loaded over https", what, r.url))
		case !exactVersionRe.MatchString(r.url):
			problems = append(problems, fmt.Sprintf("%s: %s is not pinned to an exact version", what, r.url))
		case !validIntegrity(r.integrity):
			problems = append(problems, fmt.Sprintf("%s: %s has no sha384/sha512 integrity attribute (got %q)", what, r.url, r.integrity))
		case !r.hasCORS || r.cors != "anonymous":
			problems = append(problems, fmt.Sprintf(`%s: %s needs crossorigin="anonymous" for its integrity check to run (got %q)`, what, r.url, r.cors))
		}
	}
	for _, m := range regexp.MustCompile(`(?is)<style\b[^>]*>(.*?)</style>`).FindAllStringSubmatch(page, -1) {
		if cssExternalRe.MatchString(m[1]) {
			problems = append(problems, what+": inline <style> imports an external resource, which cannot carry an integrity check")
		}
	}
	return problems
}

func requireSafeSubresources(t *testing.T, what, page string) {
	t.Helper()
	for _, p := range subresourceProblems(what, page) {
		t.Error(p)
	}
}

// Whoever controls the responses for the page's third-party scripts owns every terminal
// session: every keystroke, the clipboard, and the ability to type into the application. Every
// external script and stylesheet must therefore be pinned to an exact version and carry a
// Subresource Integrity hash (with crossorigin="anonymous", without which the browser does not
// check it). This keeps a future edit from dropping any of that.
func TestHostPageSubresourcesPinnedWithIntegrity(t *testing.T) {
	raw, err := embeddedAssets.ReadFile("assets/index.html")
	if err != nil {
		t.Fatal(err)
	}
	requireSafeSubresources(t, "assets/index.html", string(raw))

	// The page as served, after templating.
	h, err := NewHandler(StaticHandler(func(*matrix.Ctx) matrix.Node { return matrix.Text("sri") }), DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://localhost/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d", rec.Code)
	}
	requireSafeSubresources(t, "served page", rec.Body.String())
	if csp := rec.Header().Get("Content-Security-Policy"); csp != "" {
		t.Logf("Content-Security-Policy: %s", csp)
	}
}

// The scanner itself must catch what the test is there to catch.
func TestSubresourceScannerRejectsUnsafeReferences(t *testing.T) {
	const good = `sha384-8Xk9wy/gzEDUKrXtrmCFa2bBuK3BpjpDuL/p0SeKQX19Khl/M+lHOgD/CyYf7efP`
	for _, page := range []string{
		`<script src="https://cdn.example/npm/pkg@1.2.3/x.js"></script>`,                                                   // no integrity
		`<script src="https://cdn.example/npm/pkg@1/x.js" integrity="` + good + `" crossorigin="anonymous"></script>`,      // range
		`<script src="https://cdn.example/npm/pkg@latest/x.js" integrity="` + good + `" crossorigin="anonymous"></script>`, // tag
		`<script src="https://cdn.example/npm/pkg/x.js" integrity="` + good + `" crossorigin="anonymous"></script>`,        // floating
		`<script src="https://cdn.example/npm/pkg@1.2.3/x.js" integrity="` + good + `"></script>`,                          // no crossorigin
		`<script src="https://cdn.example/npm/pkg@1.2.3/x.js" integrity="sha256-` + base64.StdEncoding.EncodeToString(make([]byte, sha256.Size)) + `" crossorigin="anonymous"></script>`,
		`<link rel="stylesheet" href="//cdn.example/npm/pkg@1.2.3/x.css" integrity="` + good + `" crossorigin="anonymous">`, // protocol-relative
		`<LINK REL=stylesheet HREF=https://cdn.example/npm/pkg@1.2.3/x.css>`,                                                // unquoted, upper case
		`<img src="https://tracker.example/pixel.gif">`,
		`<style>@import url("https://cdn.example/x.css");</style><script src="https://cdn.example/npm/p@1.2.3/x.js" integrity="` + good + `" crossorigin="anonymous"></script>`,
	} {
		if len(subresourceProblems("probe", page)) == 0 {
			t.Errorf("scanner accepted an unsafe reference: %s", page)
		}
	}
	okPage := `<script src="https://cdn.example/npm/@scope/pkg@1.2.3/lib/x.js" integrity="` + good + `" crossorigin="anonymous"></script>`
	if refs := externalRefs(okPage); len(refs) != 1 || !validIntegrity(refs[0].integrity) || refs[0].cors != "anonymous" {
		t.Fatalf("scanner misread a correct reference: %+v", refs)
	}
}

// Opt-in (MATRIX_WEB_NETWORK_TESTS=1): fetch every pinned URL and check that its integrity
// value matches what the CDN serves today, e.g. after changing a version.
func TestHostPageIntegrityMatchesCDN(t *testing.T) {
	if os.Getenv("MATRIX_WEB_NETWORK_TESTS") == "" {
		t.Skip("set MATRIX_WEB_NETWORK_TESTS=1 to fetch the pinned assets and verify their hashes")
	}
	raw, err := embeddedAssets.ReadFile("assets/index.html")
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 30 * time.Second}
	for _, r := range externalRefs(string(raw)) {
		resp, err := client.Get(r.url)
		if err != nil {
			t.Fatalf("GET %s: %v", r.url, err)
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: status %d, %v", r.url, resp.StatusCode, err)
		}
		if acao := resp.Header.Get("Access-Control-Allow-Origin"); acao != "*" {
			t.Errorf("%s: Access-Control-Allow-Origin = %q; a crossorigin load would fail", r.url, acao)
		}
		sum := sha512.Sum384(body)
		want := "sha384-" + base64.StdEncoding.EncodeToString(sum[:])
		if !strings.Contains(" "+r.integrity+" ", " "+want+" ") {
			t.Errorf("%s: integrity %q does not match the served file (%s)", r.url, r.integrity, want)
		}
	}
}
