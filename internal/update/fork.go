package update

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
)

// ForkRepository is stamped only by the fork's release workflow. Official
// builds leave it empty and retain their existing signed-update behavior.
var ForkRepository string

// The independent publisher stamps these alongside ForkRepository. The
// public key is separate from the official signing identity; its private
// half lives only in the independent release repository's Actions secret.
var (
	ForkReleaseRepository string
	ForkSigningKey        string
	ForkUpdateBranch      = "updates"
	// A var lets tests serve the branch's real JSON format locally.
	forkRaw = "https://raw.githubusercontent.com"
)

type ForkInfo struct {
	Repository string `json:"repository"`
	Branch     string `json:"branch"`
	Feed       string `json:"feed"`
}

// ForkUpdates is public build information, never an editable setting.
func ForkUpdates() *ForkInfo {
	if ForkRepository == "" {
		return nil
	}
	return &ForkInfo{Repository: forkReleaseRepository(), Branch: ForkUpdateBranch, Feed: forkFeed("")}
}

func forkReleaseRepository() string {
	if ForkReleaseRepository != "" {
		return ForkReleaseRepository
	}
	return ForkRepository + "-releases"
}

func releaseRepository() string {
	if ForkRepository != "" {
		return forkReleaseRepository()
	}
	return releaseRepo
}

// DownloadSite is the build's own release page, including in CLI advice.
func DownloadSite() string {
	if ForkRepository != "" {
		return "https://github.com/" + forkReleaseRepository() + "/releases"
	}
	return Site
}

func forkFeed(channel string) string {
	name := "latest"
	if channel == "stable" || channel == "daily" {
		name = channel
	}
	return forkRaw + "/" + forkReleaseRepository() + "/" + ForkUpdateBranch + "/" + name + ".json"
}

func forkNotesFeed() string {
	return forkRaw + "/" + forkReleaseRepository() + "/" + ForkUpdateBranch + "/notes.json"
}

func forkLatest(ctx context.Context, feed, lang, channel string) (*Release, error) {
	if os.Getenv("MAGPIE_UPDATE_FEED") == "" {
		feed = forkFeed(channel)
	}
	return latestFrom(ctx, withLang(feed, lang), lang)
}

func forkUpdateError(repository string) error {
	if repository == "" {
		return nil
	}
	pub, err := base64.StdEncoding.DecodeString(ForkSigningKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("this fork has no valid independent update signing key; get a configured build from https://github.com/%s/releases", repository+"-releases")
	}
	repo := strings.Split(forkReleaseRepository(), "/")
	if len(repo) != 2 || repo[0] == "" || repo[1] == "" || strings.ContainsAny(forkReleaseRepository(), "?#\\ \t\r\n") || strings.Contains(forkReleaseRepository(), "..") {
		return fmt.Errorf("the fork's release repository is not valid")
	}
	if ForkUpdateBranch == "" || strings.ContainsAny(ForkUpdateBranch, "?#\\ \t\r\n") || strings.Contains(ForkUpdateBranch, "..") || strings.HasPrefix(ForkUpdateBranch, "/") {
		return fmt.Errorf("the fork's update branch is not valid")
	}
	return nil
}
