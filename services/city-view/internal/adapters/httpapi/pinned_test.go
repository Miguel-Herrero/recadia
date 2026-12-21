package httpapi_test

import (
	"bufio"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/Miguel-Herrero/recadia/services/city-view/internal/app"
)

var (
	tagRE       = regexp.MustCompile(`(?i)<(script|link)\b[^>]*>`)
	attrRE      = regexp.MustCompile(`([a-zA-Z-]+)="([^"]*)"`)
	integrityRE = regexp.MustCompile(`^sha(256|384|512)-[A-Za-z0-9+/]+=*$`)
)

type asset struct{ tag, path, integrity string }

// assets lists every script and stylesheet the page asks for.
func assets(t *testing.T, index string) []asset {
	t.Helper()
	var out []asset
	for _, m := range tagRE.FindAllString(index, -1) {
		a := asset{tag: strings.ToLower(m[1:strings.IndexAny(m, " >")])}
		attrs := map[string]string{}
		for _, kv := range attrRE.FindAllStringSubmatch(m, -1) {
			attrs[strings.ToLower(kv[1])] = kv[2]
		}
		switch a.tag {
		case "script":
			a.path = attrs["src"]
		case "link":
			if !strings.Contains(strings.ToLower(attrs["rel"]), "stylesheet") {
				continue
			}
			a.path = attrs["href"]
		}
		a.integrity = attrs["integrity"]
		out = append(out, a)
	}
	return out
}

// sriOK is what a browser does with an integrity attribute: hash the bytes it got and run or apply
// them only when one of the listed hashes matches.
func sriOK(integrity string, body []byte) bool {
	for _, tok := range strings.Fields(integrity) {
		algo, want, ok := strings.Cut(tok, "-")
		if !ok {
			continue
		}
		var sum []byte
		switch algo {
		case "sha256":
			s := sha256.Sum256(body)
			sum = s[:]
		case "sha384":
			s := sha512.Sum384(body)
			sum = s[:]
		case "sha512":
			s := sha512.Sum512(body)
			sum = s[:]
		}
		if sum != nil && base64.StdEncoding.EncodeToString(sum) == want {
			return true
		}
	}
	return false
}

func TestEveryScriptAndStylesheetIsOurOwnAndPinned(t *testing.T) {
	_, srv, _ := start(t, app.DefaultSettings())
	_, index := get(t, srv.URL+"/")
	list := assets(t, index)
	if len(list) < 3 {
		t.Fatalf("found %d scripts and stylesheets in the page, want at least MapLibre's two and the page's own: %+v", len(list), list)
	}
	pinned := 0
	for _, a := range list {
		if strings.Contains(a.path, "//") || strings.HasPrefix(a.path, "/") || a.path == "" {
			t.Errorf("%s %q is not a path under this service", a.tag, a.path)
			continue
		}
		if !strings.HasPrefix(a.path, "vendor/") {
			continue // the page's own code
		}
		pinned++
		if !integrityRE.MatchString(a.integrity) {
			t.Errorf("%s has no usable integrity attribute: %q", a.path, a.integrity)
			continue
		}
		resp, body := get(t, srv.URL+"/"+a.path)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s: %s", a.path, resp.Status)
		}
		if !sriOK(a.integrity, []byte(body)) {
			t.Errorf("%s does not match its integrity attribute", a.path)
		}
		// A tampered copy is refused: one changed byte and the browser's check fails.
		if sriOK(a.integrity, []byte(body+"\n;alert(1)")) {
			t.Errorf("%s: a changed copy passes the integrity check", a.path)
		}
	}
	if pinned != 2 {
		t.Errorf("pinned files in the page = %d, want 2 (MapLibre's script and stylesheet)", pinned)
	}
}

func TestVendoredFilesMatchTheirRecordedChecksums(t *testing.T) {
	f, err := os.Open("web/vendor/SHA256SUMS")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	listed := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		sum, name, ok := strings.Cut(sc.Text(), "  ")
		if !ok {
			t.Fatalf("malformed line %q", sc.Text())
		}
		body, err := fs.ReadFile(os.DirFS("web/vendor"), name)
		if err != nil {
			t.Fatal(err)
		}
		got := sha256.Sum256(body)
		if hex.EncodeToString(got[:]) != sum {
			t.Errorf("%s does not match its recorded checksum", name)
		}
		listed[name] = true
	}
	entries, err := os.ReadDir("web/vendor")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "SHA256SUMS" && !listed[e.Name()] {
			t.Errorf("%s is vendored without a recorded checksum", e.Name())
		}
	}
	if len(listed) == 0 {
		t.Error("no checksum recorded")
	}
}

func TestTheCSPAllowsOnlyThisServiceAndTheTileProvider(t *testing.T) {
	_, srv, _ := start(t, app.DefaultSettings())
	resp, _ := get(t, srv.URL+"/")
	csp := resp.Header.Get("Content-Security-Policy")
	if csp == "" {
		t.Fatal("no Content-Security-Policy")
	}
	directives := map[string]string{}
	for _, d := range strings.Split(csp, ";") {
		name, val, _ := strings.Cut(strings.TrimSpace(d), " ")
		directives[name] = val
	}
	if directives["default-src"] != "'none'" {
		t.Errorf("default-src = %q, want 'none'", directives["default-src"])
	}
	if directives["script-src"] != "'self'" || directives["style-src-elem"] != "'self'" {
		t.Errorf("scripts and stylesheets must be 'self' only: %q", csp)
	}
	// Anything with a host in it must be the tile provider, and only where images and tiles go.
	for name, val := range directives {
		for _, src := range strings.Fields(val) {
			if !strings.Contains(src, "://") {
				continue
			}
			if src != "https://tile.example.test" || (name != "img-src" && name != "connect-src") {
				t.Errorf("%s allows %s: only the tile provider, for tiles", name, src)
			}
		}
	}
	if strings.Contains(csp, "unsafe-eval") || strings.Contains(csp, "jsdelivr") {
		t.Errorf("the policy allows too much: %s", csp)
	}
	for name, val := range directives {
		for _, src := range strings.Fields(val) {
			if src == "*" || src == "https:" || src == "http:" {
				t.Errorf("%s allows every origin (%s)", name, src)
			}
		}
	}
}
