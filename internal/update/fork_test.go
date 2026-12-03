package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

func TestForkBuildNeverReadsOfficialUpdates(t *testing.T) {
	var calls atomic.Int32
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(feed.Close)
	rel, err := latestInBuild(context.Background(), "vg188/magpie", feed.URL, "zh", "")
	if rel != nil || err == nil || !strings.Contains(err.Error(), "https://github.com/vg188/magpie-releases/releases") || calls.Load() != 0 {
		t.Fatalf("fork reached an update feed: release %+v error %v calls %d", rel, err, calls.Load())
	}
	if err := forkUpdateError(""); err != nil {
		t.Fatalf("ordinary builds changed: %v", err)
	}
}

// The fork's 0.1.0 resource version must not reopen an installed official
// 0.1.5465. Different builds of the fork can share a resource version too.
func TestForkBuildInstallsSelectedDownload(t *testing.T) {
	was := ForkRepository
	ForkRepository = "vg188/magpie"
	t.Cleanup(func() { ForkRepository = was })
	for _, c := range []struct {
		name         string
		mine, theirs uint64
	}{
		{"higher official resource version", 1 << 32, 1<<32 | 5465<<16},
		{"same resource version different build", 1 << 32, 1 << 32},
		{"unversioned download", 0, 1<<32 | 5465<<16},
		{"unversioned installed copy", 1 << 32, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newInstallFixture(t)
			f.installed(t, "MZ different installed build", c.theirs)
			f.versions[f.exe] = c.mine
			to, err := settle(f.exe)
			if err != nil || to != f.to {
				t.Fatalf("settle = %q, %v; want %q", to, err, f.to)
			}
			if got := readString(t, f.to); got != "MZ new download" {
				t.Fatalf("selected fork was not installed: got %q", got)
			}
			if got := readString(t, f.exe); got != "MZ new download" {
				t.Fatalf("the user's download was changed: %q", got)
			}
			if runtime.GOOS == "windows" {
				if got := readString(t, f.to+".old"); got != "MZ different installed build" {
					t.Fatalf("the previous install was not kept aside: %q", got)
				}
			}
			left, err := filepath.Glob(filepath.Join(filepath.Dir(f.to), ".magpie-install-*"))
			if err != nil || len(left) != 0 || len(f.placed) != 0 {
				t.Fatalf("staging files %v, error %v, PATH written %v", left, err, f.placed)
			}
		})
	}
}

func TestForkBuildKeepsAnIdenticalInstall(t *testing.T) {
	was := ForkRepository
	ForkRepository = "vg188/magpie"
	t.Cleanup(func() { ForkRepository = was })
	f := newInstallFixture(t)
	f.installed(t, "MZ new download", 1<<32)
	f.versions[f.exe] = 1 << 32
	to, err := settle(f.exe)
	if err != nil || to != f.to || exists(f.to+".old") {
		t.Fatalf("identical install was replaced: to %q, error %v, kept aside %v", to, err, exists(f.to+".old"))
	}
}
