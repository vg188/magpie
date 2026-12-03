package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestCustomRetryPolicyAPISave(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	if err := provider.Save(provider.Provider{ID: "retry-relay", Name: "Relay", Key: "k", Chat: "https://example.invalid/v1", Models: []string{"m"}}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	providerRoutes(mux, nil)
	save := func(fields string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/provider/save", strings.NewReader(`{"id":"retry-relay","name":"Relay","chat":"https://example.invalid/v1"`+fields+`}`)))
		return w
	}
	find := func() *provider.Provider {
		p, err := provider.Find("retry-relay")
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	policy, _ := json.Marshal(provider.DefaultRetryPolicy())
	if w := save(`,"errorMode":"custom","retryPolicy":` + string(policy)); w.Code != 200 || !find().CustomErrors() {
		t.Fatalf("custom save: %d %s", w.Code, w.Body)
	}
	if w := save(`,"passErrors":false`); w.Code != 200 || !find().CustomErrors() || find().RetryPolicy.MaxRetries != 6 {
		t.Fatalf("omitted policy lost: %d %s", w.Code, w.Body)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/providers", nil))
	var state providersJSON
	if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	shown := false
	for _, p := range state.Providers {
		if p.ID == "retry-relay" {
			shown = p.ErrorMode == "custom" && p.RetryPolicy != nil && p.RetryPolicy.MaxRetries == 6
		}
	}
	if !shown {
		t.Fatal("provider JSON did not expose its custom mode and rules")
	}
	for _, fields := range []string{`,"errorMode":"custom","retryPolicy":null`, `,"errorMode":"unknown"`, `,"retryPolicy":{"unmatched":"pass","maxRetries":21,"maxElapsedMs":1000,"rules":[]}`, `,"retryPolicy":"not a policy"`} {
		if w := save(fields); w.Code == 200 || !find().CustomErrors() || find().RetryPolicy.MaxRetries != 6 {
			t.Fatalf("bad save changed policy: %s -> %d %s", fields, w.Code, w.Body)
		}
	}
	if w := save(`,"errorMode":"magpie"`); w.Code != 200 || find().CustomErrors() || find().PassErrors || find().RetryPolicy == nil {
		t.Fatalf("magpie switch discarded rules: %d %s", w.Code, w.Body)
	}
	if w := save(`,"errorMode":"custom"`); w.Code != 200 || !find().CustomErrors() {
		t.Fatalf("saved rules could not be re-enabled: %d %s", w.Code, w.Body)
	}
	if w := save(`,"passErrors":true`); w.Code != 200 || !find().PassesErrors() || find().RetryPolicy == nil {
		t.Fatalf("legacy explicit pass could not take over: %d %s", w.Code, w.Body)
	}
	if w := save(`,"errorMode":"magpie","retryPolicy":null`); w.Code != 200 || find().RetryPolicy != nil {
		t.Fatalf("explicit dormant clear: %d %s", w.Code, w.Body)
	}
}
