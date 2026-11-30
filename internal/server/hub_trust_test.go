package server

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"wpgo/internal/config"
	"wpgo/internal/plugins"
	"wpgo/internal/settings"
)

// withRootKeys replaces the build's root keys (the pinned Pursae root and the -ldflags ones) with
// throwaway roots for one test; no roots is a build without any root key.
func withRootKeys(t *testing.T, roots ...ed25519.PublicKey) {
	t.Helper()
	savedBuiltin, savedLinked := rootKeysBuiltin, rootKeysLinked
	var list []string
	for _, r := range roots {
		list = append(list, base64.StdEncoding.EncodeToString(r))
	}
	rootKeysBuiltin, rootKeysLinked = nil, strings.Join(list, ",")
	t.Cleanup(func() { rootKeysBuiltin, rootKeysLinked = savedBuiltin, savedLinked })
}

// withTrustHubKeys sets the devhub PURSAE_TRUST_HUB_KEYS opt-in for one test; it also clears the
// variable so a developer's exported PURSAE_TRUST_HUB_KEYS=1 cannot turn "off" into "on" in a
// devhub test run.
func withTrustHubKeys(t *testing.T, on bool) {
	t.Helper()
	t.Setenv("PURSAE_TRUST_HUB_KEYS", "")
	saved := trustHubKeysForce
	trustHubKeysForce = on
	t.Cleanup(func() { trustHubKeysForce = saved })
}

// pursaeReleaseRoot is the production release root key pinned in rootKeysBuiltin.
const pursaeReleaseRoot = "LxoPRqTiJfpXB0fc+peWabyDCWO/NzATjpk7pSe1IdY="

// Every build pins the Pursae release root; a linked key adds a root (rotation), never replaces it.
func TestPursaeRootKeyPinned(t *testing.T) {
	withTrustHubKeys(t, false)
	want, err := plugins.ParsePublicKey(pursaeReleaseRoot)
	if err != nil {
		t.Fatal(err)
	}
	has := func() bool {
		for _, k := range rootKeys() {
			if k.Equal(want) {
				return true
			}
		}
		return false
	}
	if !has() {
		t.Fatalf("rootKeys() lacks the Pursae release root %s", pursaeReleaseRoot)
	}
	if err := coreTrustCheck(); err != nil {
		t.Errorf("a production build cannot update itself: %v", err)
	}
	extra, _, _ := ed25519.GenerateKey(rand.Reader)
	saved := rootKeysLinked
	rootKeysLinked = base64.StdEncoding.EncodeToString(extra)
	t.Cleanup(func() { rootKeysLinked = saved })
	if !has() || len(rootKeys()) != len(rootKeysBuiltin)+1 {
		t.Errorf("a linked root replaced the pinned one: %d roots", len(rootKeys()))
	}
	// An unendorsed Manager key verifies neither releases nor plugins under the real root.
	hubPub, _, _ := ed25519.GenerateKey(rand.Reader)
	listed := []hubKey{{ID: "hub-2026", Public: base64.StdEncoding.EncodeToString(hubPub)}}
	if _, err := coreReleaseKeys(listed); err == nil {
		t.Error("an unendorsed Manager key verifies releases")
	}
	if got := pluginHubKeys(listed); len(got) != 0 {
		t.Errorf("an unendorsed Manager key signs plugins: %d", len(got))
	}
}

// A production build ignores PURSAE_TRUST_HUB_KEYS: only a devhub build reads it.
func TestTrustHubKeysEnvIgnored(t *testing.T) {
	t.Setenv("PURSAE_TRUST_HUB_KEYS", "1")
	if trustHubKeysEnv() != config.DevHub {
		t.Errorf("trustHubKeysEnv() = %v in a build with DevHub=%v", trustHubKeysEnv(), config.DevHub)
	}
}

// endorse is a root's endorsement of a Manager key, as the index carries it.
func endorse(root ed25519.PrivateKey, id string, pub ed25519.PublicKey) hubKey {
	return hubKey{ID: id, Public: base64.StdEncoding.EncodeToString(pub),
		Endorsement: base64.StdEncoding.EncodeToString(ed25519.Sign(root, hubKeyEndorsement(id, pub)))}
}

func TestCoreReleaseKeysNeedARoot(t *testing.T) {
	hubPub, _, _ := ed25519.GenerateKey(rand.Reader)
	listed := []hubKey{{ID: "hub-2026", Public: base64.StdEncoding.EncodeToString(hubPub)}}

	// No root key, no opt-in: refused, also by coreUpdateTarget (the Updates screen says why).
	withRootKeys(t)
	withTrustHubKeys(t, false)
	if _, err := coreReleaseKeys(listed); !errors.Is(err, errCoreNoRoot) {
		t.Fatalf("no root: %v", err)
	}
	if _, err := coreUpdateTarget(); !errors.Is(err, errCoreNoRoot) {
		t.Fatalf("coreUpdateTarget without a root: %v", err)
	}
	// The devhub opt-in trusts the listed keys, with or without a root (a local Manager's key).
	withTrustHubKeys(t, true)
	if keys, err := coreReleaseKeys(listed); err != nil || len(keys) != 1 {
		t.Fatalf("opt-in: %v %v", keys, err)
	}
	rootPub, rootPriv, _ := ed25519.GenerateKey(rand.Reader)
	withRootKeys(t, rootPub)
	if keys, err := coreReleaseKeys(listed); err != nil || len(keys) != 1 {
		t.Fatalf("opt-in with a root: %v %v", keys, err)
	}
	if got := pluginHubKeys(listed); len(got) != 1 {
		t.Errorf("plugin hub keys with the opt-in: %d", len(got))
	}

	// Without it, a pinned root makes only endorsed keys count.
	withTrustHubKeys(t, false)
	if _, err := coreReleaseKeys(listed); err == nil {
		t.Fatal("an unendorsed Manager key verifies releases")
	}
	_, otherRoot, _ := ed25519.GenerateKey(rand.Reader)
	forged := endorse(otherRoot, "hub-2026", hubPub)
	good := endorse(rootPriv, "hub-2026", hubPub)
	renamed := good
	renamed.ID = "hub-2099" // the endorsement covers the id
	keys, err := coreReleaseKeys([]hubKey{forged, renamed, good})
	if err != nil || len(keys) != 1 || keys[0].Endorsement != good.Endorsement {
		t.Fatalf("endorsed keys: %v %v", keys, err)
	}
	if err := coreTrustCheck(); err != nil {
		t.Errorf("a pinned root still blocks updates: %v", err)
	}
	// Plugin keys: with a root, only endorsed ones are trusted.
	if got := pluginHubKeys([]hubKey{forged, good}); len(got) != 1 {
		t.Errorf("plugin hub keys with a root: %d", len(got))
	}
	withRootKeys(t)
	if got := pluginHubKeys(listed); len(got) != 1 {
		t.Errorf("plugin hub keys without a root: %d", len(got))
	}
}

func TestHubURLAllowed(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://hub.example.com/api": true, "http://localhost:8090/api": true, "http://127.0.0.1:8090": true,
		"http://[::1]:8090": true, "http://hub.localhost": true, "http://manager.test": true,
		"http://hub.example.com/api": false, "http://10.0.0.5": false, "ftp://hub.example.com": false, "http://localhost.example.com": false,
	} {
		u, _ := url.Parse(raw)
		if err := hubURLAllowed(u); (err == nil) != ok {
			t.Errorf("hubURLAllowed(%s) = %v", raw, err)
		}
	}
	s := &Server{}
	if _, err := s.hubNewRequest(t.Context(), http.MethodGet, "http://hub.example.com/api/v1/index", nil); !errors.Is(err, errHubInsecure) {
		t.Errorf("plain http Manager on a public host: %v", err)
	}
}

func TestHubRedirectRejectsPrivateAddresses(t *testing.T) {
	first, _ := http.NewRequest(http.MethodGet, "https://hub.example/api", nil)
	for _, raw := range []string{"https://10.0.0.1/x", "https://169.254.169.254/", "http://192.168.1.1/"} {
		next, err := http.NewRequest(http.MethodGet, raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := hubCheckRedirect(next, []*http.Request{first}); err == nil {
			t.Errorf("hubCheckRedirect accepted %s", raw)
		}
	}
	loop, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:9/api", nil)
	if err := hubCheckRedirect(loop, []*http.Request{first}); err != nil {
		t.Errorf("loopback development host: %v", err)
	}
	req, _ := http.NewRequest(http.MethodGet, "https://10.0.0.5/", nil)
	if _, err := hubHTTPClient(2 * time.Second).Do(req); err == nil {
		t.Fatal("the hub client dialed a private address")
	}
}

// A redirect to another host must not carry the license key or the site URL.
func TestHubRedirectDropsCredentials(t *testing.T) {
	var got http.Header
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Header.Clone() }))
	defer other.Close()
	// Same loopback address, other host name: localhost vs 127.0.0.1.
	target := strings.Replace(other.URL, "127.0.0.1", "localhost", 1)
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target+"/elsewhere", http.StatusFound)
	}))
	defer hub.Close()
	req, _ := http.NewRequest(http.MethodGet, hub.URL+"/api/v1/plugins/x/download/1", nil)
	req.Header.Set("X-Pursae-License", "PRS-SECRET")
	req.Header.Set("X-Pursae-Site", "https://site.example")
	resp, err := (&Server{}).hubClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got == nil {
		t.Fatal("redirect not followed")
	}
	if got.Get("X-Pursae-License") != "" || got.Get("X-Pursae-Site") != "" {
		t.Errorf("credentials sent to another host: %v", got)
	}
}

// hubTrustKeys replaces the Manager's keys (a key it stops listing is no longer trusted) and is
// safe while packages are being verified.
func TestPluginKeySnapshot(t *testing.T) {
	ps := &pluginSystem{}
	site, _, _ := ed25519.GenerateKey(rand.Reader)
	ps.siteKeys = []ed25519.PublicKey{site}
	a, _, _ := ed25519.GenerateKey(rand.Reader)
	b, _, _ := ed25519.GenerateKey(rand.Reader)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				ps.setHubKeys([]ed25519.PublicKey{a, b})
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				_ = ps.trusted()
				_ = ps.isHubKey(a)
			}
		}()
	}
	wg.Wait()
	ps.setHubKeys([]ed25519.PublicKey{b}) // a was revoked
	if ps.isHubKey(a) || len(ps.trusted()) != 2 {
		t.Errorf("revoked key still trusted: %d keys", len(ps.trusted()))
	}
	_ = plugins.EncodeKey
}

func TestFaviconAndLogoRules(t *testing.T) {
	s := &Server{settings: settings.New(nil)}
	s.cfg.HubURL = "https://hub.example.com"
	if err := s.hubFetchLogo(t.Context(), "http://cdn.example.net/logo.svg", brandLight); err == nil || !strings.Contains(err.Error(), "not https") {
		t.Errorf("a third-party http logo: %v", err)
	}
	if err := s.hubFetchLogo(t.Context(), "https://127.0.0.1:1/logo.svg", brandLight); err == nil || !strings.Contains(err.Error(), "private network") {
		t.Errorf("a logo on a private address: %v", err)
	}
}

// The development compose file's default Manager URL passes the site's own transport rule, and
// the alias it uses is mapped to the host; a name like host.docker.internal would be refused.
func TestComposeDevHubURLAllowed(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "docker", "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`PURSAE_DEV_HUB_URL:\s*\$\{PURSAE_DEV_HUB_URL:-\$\{WPGO_DEV_HUB_URL:-([^}]+)\}\}`).FindSubmatch(raw)
	if m == nil {
		t.Fatal("docker/compose.yaml has no PURSAE_DEV_HUB_URL default")
	}
	u, err := url.Parse(string(m[1]) + "/api/v1/index")
	if err != nil {
		t.Fatal(err)
	}
	if err := hubURLAllowed(u); err != nil {
		t.Errorf("compose default %s: %v", m[1], err)
	}
	if !strings.Contains(string(raw), `"`+u.Hostname()+`:host-gateway"`) {
		t.Errorf("compose maps no extra_hosts entry for %s", u.Hostname())
	}
	if hubURLAllowed(&url.URL{Scheme: "http", Host: "host.docker.internal:8090"}) == nil {
		t.Error("http on host.docker.internal is allowed")
	}
}

// A Manager key on the build's revocation list is never trusted again, even when an index lists it
// with a valid root endorsement.
func TestHubKeyRevokedNotTrusted(t *testing.T) {
	rootPub, rootPriv, _ := ed25519.GenerateKey(rand.Reader)
	oldPub, _, _ := ed25519.GenerateKey(rand.Reader)
	newPub, _, _ := ed25519.GenerateKey(rand.Reader)
	withRootKeys(t, rootPub)
	withTrustHubKeys(t, false)
	saved := hubKeysRevoked
	hubKeysRevoked = []string{base64.StdEncoding.EncodeToString(oldPub)}
	t.Cleanup(func() { hubKeysRevoked = saved })

	listed := []hubKey{endorse(rootPriv, "hub-2025", oldPub), endorse(rootPriv, "hub-2026", newPub)}
	got, err := coreReleaseKeys(listed)
	if err != nil || len(got) != 1 || got[0].ID != "hub-2026" {
		t.Fatalf("core release keys: %+v %v", got, err)
	}
	if _, err := coreReleaseKeys(listed[:1]); err == nil {
		t.Fatal("a revoked key verified a core release")
	}
	for _, k := range pluginHubKeys(listed) {
		if k.Equal(oldPub) {
			t.Fatal("a revoked key was added to the plugin keys")
		}
	}
	withTrustHubKeys(t, true)
	if got, _ := coreReleaseKeys(listed); len(got) != 1 {
		t.Fatalf("revoked key trusted under the devhub opt-in: %+v", got)
	}
}
