package web

import (
	"crypto/sha512"
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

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
