package update

import (
	"context"
	"net/http"
	"net/http/httptest"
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
	if rel != nil || err == nil || !strings.Contains(err.Error(), "https://github.com/vg188/magpie/releases") || calls.Load() != 0 {
		t.Fatalf("fork reached an update feed: release %+v error %v calls %d", rel, err, calls.Load())
	}
	if err := forkUpdateError(""); err != nil {
		t.Fatalf("ordinary builds changed: %v", err)
	}
}
