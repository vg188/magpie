package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/settings"
)

func ownForkForTest(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	oldRepo, oldRelease, oldKey, oldBranch, oldRaw := ForkRepository, ForkReleaseRepository, ForkSigningKey, ForkUpdateBranch, forkRaw
	ForkRepository, ForkReleaseRepository, ForkUpdateBranch = "vg188/magpie", "vg188/magpie-releases", "updates"
	ForkSigningKey = base64.StdEncoding.EncodeToString(pub)
	t.Setenv("MAGPIE_UPDATE_FEED", "")
	t.Setenv("MAGPIE_NOTES_FEED", "")
	t.Cleanup(func() {
		ForkRepository, ForkReleaseRepository, ForkSigningKey, ForkUpdateBranch, forkRaw = oldRepo, oldRelease, oldKey, oldBranch, oldRaw
	})
	return key
}

func ownForkRelease(t *testing.T, key ed25519.PrivateKey, version string) *Release {
	t.Helper()
	name := "magpie-windows-amd64.exe"
	sum := sha256.Sum256([]byte("verified fork executable"))
	sums := fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), name)
	sig := ed25519.Sign(key, []byte("magpie release "+version+"\n"+sums))
	return &Release{
		Version: version, Notes: "Own release\n" + zhMarker + "\n独立发布",
		URL:    "https://github.com/vg188/magpie-releases/releases/tag/v" + version,
		Assets: map[string]Asset{name: {URL: "https://github.com/vg188/magpie-releases/releases/download/v" + version + "/" + name}},
		Signed: &Signed{Sums: sums, Sig: base64.StdEncoding.EncodeToString(sig)},
	}
}

func TestForkBuildReadsItsSignedUpdateBranch(t *testing.T) {
	key := ownForkForTest(t)
	withSource(t, settings.UpdateSourceSite)
	var official atomic.Int32
	releases := map[string]*Release{
		"latest": ownForkRelease(t, key, "0.1.5470-vg188.retry.2"),
		"stable": ownForkRelease(t, key, "0.1.5468-vg188.retry.2"),
		"daily":  ownForkRelease(t, key, "0.1.5469-vg188.retry.2"),
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for channel, rel := range releases {
			if r.URL.Path == "/vg188/magpie-releases/updates/"+channel+".json" {
				json.NewEncoder(w).Encode(rel)
				return
			}
		}
		official.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	forkRaw = server.URL
	oldSite, oldAPI := siteFeed, githubAPI
	siteFeed, githubAPI = server.URL+"/official", server.URL
	t.Cleanup(func() { siteFeed, githubAPI = oldSite, oldAPI })
	for _, channel := range []string{"", "stable", "daily"} {
		rel, err := latestAt(context.Background(), Feed(), "zh", channel)
		name := channel
		if name == "" {
			name = "latest"
		}
		if err != nil || rel == nil || rel.Version != releases[name].Version || rel.Notes != "独立发布" || rel.Assets["magpie-windows-amd64.exe"].SHA256 == "" {
			t.Fatalf("own %s channel: release %+v, error %v", name, rel, err)
		}
	}
	if official.Load() != 0 || Source() != settings.UpdateSourceGitHub {
		t.Fatalf("fork reached official updates %d times, source %q", official.Load(), Source())
	}
	info := ForkUpdates()
	if info == nil || info.Repository != "vg188/magpie-releases" || !strings.Contains(info.Feed, "/updates/latest.json") {
		t.Fatalf("build update source %+v", info)
	}
}

func TestForkBuildRejectsUnsignedTestFeed(t *testing.T) {
	key := ownForkForTest(t)
	rel := ownForkRelease(t, key, "0.1.0-vg188.retry.1")
	rel.Signed = nil
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(rel) }))
	t.Cleanup(server.Close)
	t.Setenv("MAGPIE_UPDATE_FEED", server.URL)
	got, err := Latest(context.Background())
	if got != nil || err == nil || !strings.Contains(err.Error(), "not signed") {
		t.Fatalf("unsigned fork override accepted: %+v, %v", got, err)
	}
}

func TestForkBuildRejectsAnotherSigningIdentity(t *testing.T) {
	key := ownForkForTest(t)
	_, other, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rel := ownForkRelease(t, other, "0.1.5470-vg188.retry.2")
	if err := rel.verify(); err == nil || !strings.Contains(err.Error(), "signature does not match") {
		t.Fatalf("another publisher's signature accepted: %v", err)
	}
	rel = ownForkRelease(t, key, "0.1.5470-vg188.retry.2")
	rel.Version = "0.1.5471-vg188.retry.2"
	if err := rel.verify(); err == nil {
		t.Fatal("signature replayed under another version")
	}
}

func TestForkBuildNotesUseItsOwnBranch(t *testing.T) {
	ownForkForTest(t)
	var official atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/vg188/magpie-releases/updates/notes.json" {
			official.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"releases": []Note{{Version: "0.1.5470-vg188.retry.2", Notes: "Own notes"}}})
	}))
	t.Cleanup(server.Close)
	forkRaw = server.URL
	oldAPI := githubAPI
	githubAPI = server.URL
	t.Cleanup(func() { githubAPI = oldAPI })
	notes, err := NotesBetween(context.Background(), "0.1.0-vg188.retry.1", "0.1.5470-vg188.retry.2", "en")
	if err != nil || len(notes) != 1 || notes[0].Notes != "Own notes" || official.Load() != 0 {
		t.Fatalf("fork notes %+v, error %v, official calls %d", notes, err, official.Load())
	}
	if !strings.Contains(ReleasePage("0.1.5470-vg188.retry.2"), "/vg188/magpie-releases/") {
		t.Fatal("release link points at another publisher")
	}
}

func TestForkBuildAttestationsNameItsPublisher(t *testing.T) {
	ownForkForTest(t)
	san, issuer, repo := attestationIdentity()
	if repo != "https://github.com/vg188/magpie-releases" || issuer != "https://token.actions.githubusercontent.com" {
		t.Fatalf("attestation identity %q %q", repo, issuer)
	}
	pattern := regexp.MustCompile(san)
	if !pattern.MatchString("https://github.com/vg188/magpie-releases/.github/workflows/release.yml@refs/heads/main") || pattern.MatchString("https://github.com/yetone/magpie-releases/.github/workflows/release.yml@refs/heads/main") {
		t.Fatalf("publisher matcher %q", san)
	}
	var own, official atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/repos/vg188/magpie-releases/attestations/") {
			own.Add(1)
		} else {
			official.Add(1)
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(server.Close)
	oldAPI := attestAPI
	attestAPI = server.URL
	t.Cleanup(func() { attestAPI = oldAPI })
	fetchAttestations(context.Background(), strings.Repeat("a", 64))
	if own.Load() != 1 || official.Load() != 0 {
		t.Fatalf("attestation requests: own %d, official %d", own.Load(), official.Load())
	}
}
