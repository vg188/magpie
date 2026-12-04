package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// Only actual inference requests count; metadata probes cannot change a test's
// reply sequence. Counters are atomic because httptest handlers run concurrently.
type exclusiveUpstream struct {
	replies []reply
	n       atomic.Int64
}

func (u *exclusiveUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.NotFound(w, r)
		return
	}
	io.Copy(io.Discard, r.Body)
	i := min(int(u.n.Add(1)-1), len(u.replies)-1)
	x := u.replies[i]
	w.Header().Set("Content-Type", x.ctype)
	if x.ctype == "" {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(x.code)
	io.WriteString(w, x.body)
}

func exclusiveProvider(t *testing.T, id string, proto provider.Protocol, u *exclusiveUpstream) {
	t.Helper()
	up := httptest.NewServer(u)
	t.Cleanup(up.Close)
	p := provider.Provider{ID: id, Name: strings.ToUpper(id), Key: "k", Models: []string{"m"}}
	switch proto {
	case provider.Responses:
		p.Responses = up.URL
	default:
		p.Chat = up.URL + "/v1"
	}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
}

func exclusiveRules() []provider.Rule {
	return []provider.Rule{
		{Use: "b/m", Compact: true, Only: true},
		{Use: "a/m", Only: true, Where: []provider.Cond{{Field: "tokens", Op: "gte", Value: "0"}}},
	}
}

func exclusiveGroup(t *testing.T, rules []provider.Rule, off ...string) {
	t.Helper()
	if err := provider.SaveGroup(provider.Group{ID: "g", Name: "G", Members: []string{"a/m", "b/m"}, Routing: provider.Ordered,
		Affinity: provider.AffinityOff, FirstToken: provider.FirstTokenWait, Patience: provider.PatienceOff, Rules: rules, Off: off}); err != nil {
		t.Fatal(err)
	}
}

const exclusiveNormal = `{"model":"group/g","messages":[{"role":"user","content":"hi"}]}`
const exclusiveCompact = `{"model":"group/g","messages":[{"role":"system","content":"You are a helpful AI assistant tasked with summarizing conversations."},{"role":"user","content":"hello"},{"role":"assistant","content":"done"},{"role":"user","content":"Your task is to create a detailed summary of the conversation so far, paying close attention to the user's explicit requests."}]}`

// Error classification, account rests and exhausted fallback actions cannot
// open a member outside an exclusive rule. Legacy rules remain preferences.
func TestCustomRetryExclusiveRuleNeverFallsBack(t *testing.T) {
	for _, status := range []int{400, 401, 403, 408, 429, 500, 502, 503, 504, 524, 529} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			fresh(t)
			a := &exclusiveUpstream{replies: []reply{{status, "", `{"error":{"message":"failed"}}`}}}
			b := &exclusiveUpstream{replies: []reply{{200, "", chatOK}}}
			exclusiveProvider(t, "a", provider.Chat, a)
			exclusiveProvider(t, "b", provider.Chat, b)
			exclusiveGroup(t, exclusiveRules())
			customPolicyOn(t, "a", testCustomPolicy(status, 1, "fallback"))
			code, body := postAs(t, New(), "", exclusiveNormal)
			if code != status || a.n.Load() != 2 || b.n.Load() != 0 {
				t.Fatalf("exclusive rule escaped to another member: %d %s (a %d b %d)", code, body, a.n.Load(), b.n.Load())
			}
		})
	}
}

func TestCustomRetryExclusiveCompactionAndReturn(t *testing.T) {
	fresh(t)
	a := &exclusiveUpstream{replies: []reply{{200, "", chatOK}}}
	b := &exclusiveUpstream{replies: []reply{{503, "", `{"error":{"message":"summary unavailable"}}`}}}
	exclusiveProvider(t, "a", provider.Chat, a)
	exclusiveProvider(t, "b", provider.Chat, b)
	exclusiveGroup(t, exclusiveRules())
	customPolicyOn(t, "b", testCustomPolicy(503, 0, "fallback"))
	s := New()
	if code, _ := postAs(t, s, "s1", exclusiveNormal); code != 200 || a.n.Load() != 1 || b.n.Load() != 0 {
		t.Fatalf("normal request did not stay on the primary: %d (a %d b %d)", code, a.n.Load(), b.n.Load())
	}
	if code, body := postAs(t, s, "s1", exclusiveCompact); code != 503 || a.n.Load() != 1 || b.n.Load() != 1 {
		t.Fatalf("compaction escaped its selected member: %d %s (a %d b %d)", code, body, a.n.Load(), b.n.Load())
	}
	r := lastRoute(s)
	if r.Rule == nil || !r.Rule.Only || !r.Rule.Compact || len(r.Rule.Then) != 0 {
		t.Fatalf("exclusive compaction rule was not recorded: %+v", r.Rule)
	}
	if code, _ := postAs(t, s, "s1", exclusiveNormal); code != 200 || a.n.Load() != 2 || b.n.Load() != 1 {
		t.Fatalf("compaction changed the conversation's primary: %d (a %d b %d)", code, a.n.Load(), b.n.Load())
	}
}

func TestCustomRetryExclusiveUnavailableCompactor(t *testing.T) {
	fresh(t)
	a := &exclusiveUpstream{replies: []reply{{200, "", chatOK}}}
	b := &exclusiveUpstream{replies: []reply{{200, "", chatOK}}}
	exclusiveProvider(t, "a", provider.Chat, a)
	exclusiveProvider(t, "b", provider.Chat, b)
	exclusiveGroup(t, exclusiveRules(), "b/m")
	if code, body := postAs(t, New(), "", exclusiveCompact); code < 400 || a.n.Load() != 0 || b.n.Load() != 0 {
		t.Fatalf("unavailable compactor was replaced: %d %s (a %d b %d)", code, body, a.n.Load(), b.n.Load())
	}
}

func TestCustomRetryExclusiveNestedRule(t *testing.T) {
	fresh(t)
	a := &exclusiveUpstream{replies: []reply{{503, "", `{"error":{"message":"primary failed"}}`}}}
	b := &exclusiveUpstream{replies: []reply{{200, "", chatOK}}}
	c := &exclusiveUpstream{replies: []reply{{200, "", chatOK}}}
	exclusiveProvider(t, "a", provider.Chat, a)
	exclusiveProvider(t, "b", provider.Chat, b)
	exclusiveProvider(t, "c", provider.Chat, c)
	exclusiveGroup(t, exclusiveRules())
	if err := provider.SaveGroup(provider.Group{ID: "outer", Name: "Outer", Members: []string{"group/g", "c/m"}, Routing: provider.Ordered}); err != nil {
		t.Fatal(err)
	}
	customPolicyOn(t, "a", testCustomPolicy(503, 0, "fallback"))
	code, body := postAs(t, New(), "", strings.Replace(exclusiveNormal, "group/g", "group/outer", 1))
	if code != 503 || a.n.Load() != 1 || b.n.Load() != 0 || c.n.Load() != 0 {
		t.Fatalf("nested exclusive rule escaped: %d %s (a %d b %d c %d)", code, body, a.n.Load(), b.n.Load(), c.n.Load())
	}
}

func TestCustomRetryExclusiveLateStreamReturnsToSameMember(t *testing.T) {
	fresh(t)
	partial := sse(`data: {"id":"one","choices":[{"index":0,"delta":{"role":"assistant","content":"half"}}]}`,
		`data: {"error":{"message":"connection lost mid-reply (unexpected EOF)"}}`)
	good := sse(`data: {"id":"two","choices":[{"index":0,"delta":{"role":"assistant","content":"hello"}}]}`,
		`data: {"id":"two","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`, `data: [DONE]`)
	a := &exclusiveUpstream{replies: []reply{{200, "text/event-stream", partial}, {200, "text/event-stream", good}}}
	b := &exclusiveUpstream{replies: []reply{{200, "", chatOK}}}
	exclusiveProvider(t, "a", provider.Chat, a)
	exclusiveProvider(t, "b", provider.Chat, b)
	exclusiveGroup(t, exclusiveRules())
	policy := testCustomPolicy(502, 1, "fallback")
	policy.UntilCanceled = true
	policy.Rules[0].DelayMS, policy.Rules[0].MaxDelayMS = 100, 100
	customPolicyOn(t, "a", policy)
	s := New()
	post := func() string {
		r := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(strings.Replace(exclusiveNormal, `"messages"`, `"stream":true,"messages"`, 1)))
		r.Header.Set("x-session-id", "s1")
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		return w.Body.String()
	}
	if out := post(); !strings.Contains(out, "half") || strings.Contains(out, "hello") || a.n.Load() != 1 || b.n.Load() != 0 {
		t.Fatalf("partial reply was replayed or moved: %s (a %d b %d)", out, a.n.Load(), b.n.Load())
	}
	first := lastRoute(s)
	if first.Status != 200 || first.Tries[0].Rest != nil || restedAny("a") {
		t.Fatalf("custom late failure created an automatic rest: %+v", first)
	}
	if out := post(); !strings.Contains(out, "hello") || a.n.Load() != 2 || b.n.Load() != 0 {
		t.Fatalf("client retry did not return to the same member: %s (a %d b %d)", out, a.n.Load(), b.n.Load())
	}
}

// A truncated HTTP 200 stream before content is a transport failure, not a
// successful response and not a reason to start the compression model.
func TestCustomRetryHTTP200ConnectionLossBeforeContent(t *testing.T) {
	fresh(t)
	var n atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || !strings.HasSuffix(r.URL.Path, "/responses") {
			http.NotFound(w, r)
			return
		}
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		if n.Add(1) == 1 {
			w.Header().Set("Content-Length", "9999")
			io.WriteString(w, sse(`event: response.created`+"\n"+`data: {"type":"response.created","response":{"id":"cut","object":"response","status":"in_progress","output":[]}}`))
			w.(http.Flusher).Flush()
			return
		}
		io.WriteString(w, sse(`event: response.created`+"\n"+`data: {"type":"response.created","response":{"id":"ok","object":"response","status":"in_progress","output":[]}}`,
			`event: response.output_text.delta`+"\n"+`data: {"type":"response.output_text.delta","delta":"hello"}`,
			`event: response.completed`+"\n"+`data: {"type":"response.completed","response":{"id":"ok","object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hello"}]}]}}`))
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "a", Name: "A", Key: "k", Responses: up.URL + "/v1", Models: []string{"m"}}); err != nil {
		t.Fatal(err)
	}
	b := &exclusiveUpstream{replies: []reply{{200, "", chatOK}}}
	exclusiveProvider(t, "b", provider.Chat, b)
	exclusiveGroup(t, exclusiveRules())
	customPolicyOn(t, "a", testCustomPolicy(502, 1, "fallback"))
	s := New()
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"group/g","stream":true,"input":"hi"}`)))
	if n.Load() != 2 || b.n.Load() != 0 || !strings.Contains(w.Body.String(), "hello") || strings.Contains(w.Body.String(), "connection lost") {
		t.Fatalf("HTTP 200 transport failure did not retry in place: %s (a %d b %d)", w.Body, n.Load(), b.n.Load())
	}
	tries := lastRoute(s).Tries
	if len(tries) != 2 || tries[0].Status != http.StatusBadGateway || tries[0].PolicyRule != "test rule" || tries[0].PolicyAction != "retry" || tries[0].Rest != nil || restedAny("a") {
		t.Fatalf("HTTP 200 transport failure did not retry in place under the user's rule: %+v", tries)
	}
}

func TestCustomRetryUntilCancellationIgnoresBudgets(t *testing.T) {
	p := provider.Provider{Name: "Relay", RetryPolicy: testCustomPolicy(503, 0, "pass")}
	p.RetryPolicy.UntilCanceled = true
	p.RetryPolicy.MaxRetries, p.RetryPolicy.MaxElapsedMS = 0, 1
	r := &p.RetryPolicy.Rules[0]
	r.DelayMS, r.MaxDelayMS, r.RetryAfter = 100, 100, true
	now := time.Now()
	s, err := newCustomRetryState(p, now)
	if err != nil {
		t.Fatal(err)
	}
	for range 45 {
		d := s.decide(p, 503, nil, []byte(`{"error":{"message":"busy"}}`), now.Add(24*time.Hour))
		if d.action != "retry" || d.wait != 100*time.Millisecond {
			t.Fatalf("continuing retry exhausted a dormant budget: %+v", d)
		}
	}
	d := s.decide(p, 503, http.Header{"Retry-After": {"5"}}, []byte(`{"error":{"message":"busy"}}`), now.Add(24*time.Hour))
	if d.action != "retry" || d.wait != 5*time.Second {
		t.Fatalf("continuing retry ignored a vendor's longer wait: %+v", d)
	}
	if d := s.decide(p, 401, nil, []byte(`{"error":{"message":"invalid key"}}`), now); d.action != "pass" {
		t.Fatalf("unmatched permanent error was retried without a matching rule: %+v", d)
	}
}

func TestCustomRetryUntilCancellationStopsInPause(t *testing.T) {
	fresh(t)
	up := &unreachable{}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: "a", Name: "A", Key: "k", Models: []string{"m"}, Chat: srv.URL}); err != nil {
		t.Fatal(err)
	}
	policy := testCustomPolicy(503, 0, "fallback")
	policy.UntilCanceled = true
	policy.MaxRetries, policy.MaxElapsedMS = 0, 1
	policy.Rules[0].DelayMS, policy.Rules[0].MaxDelayMS = 30000, 30000
	customPolicyOn(t, "a", policy)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := New()
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/v1/chat/completions",
			strings.NewReader(`{"model":"a/m","messages":[{"role":"user","content":"hi"}]}`)).WithContext(ctx))
	}()
	if !inPause(s, 1, 30*time.Second) {
		cancel()
		<-done
		t.Fatal("continuing retry never entered its pause")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("canceled continuing retry kept waiting")
	}
	r := lastRoute(s)
	if up.n.Load() != 1 || r.Status != 499 || !r.Tries[0].Gone || restedAny("a") {
		t.Fatalf("continuing retry ignored cancellation: upstream %d, route %+v", up.n.Load(), r)
	}
}

func TestCustomRetryUntilCancellationBoundsHistory(t *testing.T) {
	r := &Route{Usage: []RouteUsage{{Provider: "a", Model: "m", Input: 7}}}
	for i := 0; i < 1000; i++ {
		appendCustomRetryTry(r, Try{Model: strconv.Itoa(i)}, true)
	}
	if len(r.Tries) != customRetryTraceLimit || r.RetryTriesOmitted != 1000-customRetryTraceLimit || r.Tries[0].Model != "0" || r.Tries[len(r.Tries)-1].Model != "999" || r.Usage[0].Input != 7 {
		t.Fatalf("continuing retry history is unbounded or lost usage: %+v", r)
	}
}

// Exclusivity permits the rule's own ordered alternatives, not unrelated ones.
func TestCustomRetryExclusiveAlternativesAndLegacyDefaults(t *testing.T) {
	for _, only := range []bool{false, true} {
		t.Run(strconv.FormatBool(only), func(t *testing.T) {
			fresh(t)
			a := &exclusiveUpstream{replies: []reply{{503, "", `{"error":{"message":"busy"}}`}}}
			b := &exclusiveUpstream{replies: []reply{{200, "", chatOK}}}
			c := &exclusiveUpstream{replies: []reply{{200, "", chatOK}}}
			exclusiveProvider(t, "a", provider.Chat, a)
			exclusiveProvider(t, "b", provider.Chat, b)
			exclusiveProvider(t, "c", provider.Chat, c)
			r := provider.Rule{Use: "a/m", Only: only, Where: []provider.Cond{{Field: "tokens", Op: "gte", Value: "0"}}}
			if only {
				r.More = []string{"b/m"}
			}
			if err := provider.SaveGroup(provider.Group{ID: "g", Name: "G", Members: []string{"a/m", "b/m", "c/m"}, Routing: provider.Ordered, Rules: []provider.Rule{r}}); err != nil {
				t.Fatal(err)
			}
			customPolicyOn(t, "a", testCustomPolicy(503, 0, "fallback"))
			if code, body := postAs(t, New(), "", exclusiveNormal); code != 200 || a.n.Load() != 1 || b.n.Load() != 1 || c.n.Load() != 0 {
				t.Fatalf("listed alternatives or legacy fallback changed: %d %s (a %d b %d c %d)", code, body, a.n.Load(), b.n.Load(), c.n.Load())
			}
		})
	}
}

func TestCustomRetryExclusiveCompactionRejectsCacheSubstitution(t *testing.T) {
	now := time.Now()
	ruleClock = func() time.Time { return now }
	t.Cleanup(func() { ruleClock = time.Now })
	s, _, _, cls := intented(t,
		provider.Rule{Use: "a/small", Compact: true, Only: true},
		provider.Rule{Use: "b/big", Intent: provider.IntentHard},
		provider.Rule{Use: "a/small", Intent: provider.IntentEasy},
	)
	if err := settings.Save(settings.Settings{ModelPrices: map[string]settings.ModelPrice{"b/big": price(3, 15, 0.3, 3.75), "a/small": price(1, 5, 0.1, 1.25)}}); err != nil {
		t.Fatal(err)
	}
	cls.set("1", 0)
	first := "the parser deadlocks under load, find out why"
	if out, r := postOK(t, s, "cc", chat(first, nil, 0, "")); !strings.Contains(out, "from kb") || r.Rule.Use != "b/big" {
		t.Fatalf("initial turn: %s %+v", out, r.Rule)
	}
	turnRules.Lock()
	for k, tr := range turnRules.m {
		tr.input, tr.size = 50_000, 50_000
		turnRules.m[k] = tr
	}
	turnRules.Unlock()
	now = now.Add(30 * time.Second)
	body := `{"model":"group/r","messages":[{"role":"system","content":"You are a helpful AI assistant tasked with summarizing conversations."},{"role":"user","content":` + quote(first) + `},{"role":"assistant","content":"done"},{"role":"user","content":"Your task is to create a detailed summary of the conversation so far, paying close attention to the user's explicit requests."}]}`
	out, r := postOK(t, s, "cc", body)
	if !strings.Contains(out, "from ka") || r.Rule == nil || !r.Rule.Only || r.Rule.Use != "a/small" || r.Rule.Stay != nil {
		t.Fatalf("cache optimization escaped exclusive compaction: %s %+v", out, r.Rule)
	}
}

func TestCustomRetryExclusiveEasyTurnRejectsCacheSubstitution(t *testing.T) {
	s, cls, _, wait := smartRuled(t, "")
	g, _, _ := provider.FindGroup("group/r")
	g.Rules[1].Only = true
	if err := provider.SaveGroup(g); err != nil {
		t.Fatal(err)
	}
	cls.set("1", 0)
	first := "the parser deadlocks under load, find out why"
	postOK(t, s, "cc", chat(first, nil, 0, ""))
	wait(30 * time.Second)
	cls.set("2", 0)
	out, r := postOK(t, s, "cc", chat(first, []string{"now rename the helper"}, 0, ""))
	if !strings.Contains(out, "from ka") || r.Rule == nil || !r.Rule.Only || r.Rule.Use != "a/small" || r.Rule.Stay != nil {
		t.Fatalf("cache optimization overrode the matched exclusive rule: %s %+v", out, r.Rule)
	}
}

func TestCustomRetryExclusiveOutgrownAndAutomaticSteps(t *testing.T) {
	g := provider.Group{Rules: []provider.Rule{{Use: "b/big", Tokens: 95_000}, {Use: "a/small", Tokens: 1, Only: true}}}
	held := &RuleHit{N: 2, Use: "a/small", Held: true}
	if grown, ok := outgrown(g, map[string]int{"a/small": 100_000, "b/big": 400_000}, held, provider.RuleRequest{Tokens: 99_000}); ok {
		t.Fatalf("context optimization escaped the held exclusive rule: %+v", grown)
	}
	g.Rules = []provider.Rule{{Use: "b/big", Intent: provider.IntentHard}, {Use: "a/small", Intent: provider.IntentEasy, Only: true}}
	tr := turnRule{n: 2, use: "a/small", intent: provider.IntentEasy}
	if i := stepRule(g, tr, provider.RuleRequest{Intent: provider.IntentEasy}); i != -1 {
		t.Fatalf("exclusive easy rule allowed an automatic step to %d", i)
	}
	g.Rules[0].Only, g.Rules[1].Only = true, false
	tr.n, tr.use, tr.intent = 1, "b/big", provider.IntentHard
	if i := downRule(g, tr, provider.RuleRequest{Intent: provider.IntentHard}); i != -1 {
		t.Fatalf("exclusive hard rule allowed an automatic step to %d", i)
	}
}

func TestCustomRetryExclusiveOversizedCompactionNeverUsesAnotherModel(t *testing.T) {
	fresh(t)
	a := &exclusiveUpstream{replies: []reply{{200, "", chatOK}}}
	b := &exclusiveUpstream{replies: []reply{{400, "", `{"error":{"message":"context limit"}}`}}}
	exclusiveProvider(t, "a", provider.Chat, a)
	exclusiveProvider(t, "b", provider.Chat, b)
	pa, _ := provider.Find("a")
	pb, _ := provider.Find("b")
	if err := catalog.SaveLive("a", pa.Chat, []catalog.Model{{ID: "m", Context: 1_000_000}}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("b", pb.Chat, []catalog.Model{{ID: "m", Context: 10}}); err != nil {
		t.Fatal(err)
	}
	exclusiveGroup(t, exclusiveRules())
	customPolicyOn(t, "b", testCustomPolicy(400, 0, "pass"))
	if code, body := postAs(t, New(), "", exclusiveCompact); code < 400 || a.n.Load() != 0 {
		t.Fatalf("oversized exclusive compaction used an unrelated model: %d %s (a %d b %d)", code, body, a.n.Load(), b.n.Load())
	}
}

func TestCustomRetryUntilCancellationRetriesUserCatchAllToSuccess(t *testing.T) {
	fresh(t)
	var replies []reply
	for i := 0; i < 24; i++ {
		replies = append(replies, reply{[]int{400, 429, 503}[i%3], "", `{"error":{"message":"retry this only when the user explicitly requests it"}}`})
	}
	replies = append(replies, reply{200, "", chatOK})
	a := &exclusiveUpstream{replies: replies}
	b := &exclusiveUpstream{replies: []reply{{200, "", chatOK}}}
	exclusiveProvider(t, "a", provider.Chat, a)
	exclusiveProvider(t, "b", provider.Chat, b)
	exclusiveGroup(t, exclusiveRules())
	policy := testCustomPolicy(503, 0, "fallback")
	policy.UntilCanceled, policy.MaxRetries, policy.MaxElapsedMS = true, 0, 1
	policy.Rules[0].Statuses = nil // the user's explicit catch-all, never a default
	policy.Rules[0].DelayMS, policy.Rules[0].MaxDelayMS = 100, 100
	customPolicyOn(t, "a", policy)
	if code, body := postAs(t, New(), "", exclusiveNormal); code != 200 || a.n.Load() != 25 || b.n.Load() != 0 {
		t.Fatalf("user-selected continuous catch-all stopped or changed members: %d %s (a %d b %d)", code, body, a.n.Load(), b.n.Load())
	}
}

func TestCustomRetryUntilCancellationDelayRemainsPositive(t *testing.T) {
	r := provider.DefaultRetryPolicy().Rules[0]
	r.DelayMS, r.MaxDelayMS, r.Jitter = 100, 100, 1
	for range 100 {
		if wait, ok := customRetryDelayFor(r, 0, nil, time.Now(), true); !ok || wait < 100*time.Millisecond {
			t.Fatalf("continuous retry can spin without delay: %s %v", wait, ok)
		}
	}
}

func TestCustomRetryExclusiveMemberKeepsAccountLimits(t *testing.T) {
	first := candidate{p: provider.Provider{ID: "a", Key: "first-key"}, model: "m", rest: "a#first"}
	other := candidate{p: provider.Provider{ID: "a", Key: "other-key"}, model: "m", rest: "a#other"}
	ref := "a/" + first.p.AccountID()
	for _, via := range []bool{false, true} {
		m := provider.Member{ID: "a/m", Provider: provider.Provider{ID: "a"}, Model: "m"}
		if via {
			m.Via = []provider.Group{{ID: "inner", Accounts: []string{ref}}}
		} else {
			m.Account = ref
		}
		cs := []candidate{first, other}
		pl := planned{order: []Weighed{{Provider: "a", Model: "m"}, {Provider: "a", Model: "m"}}, held: []candidate{other}, capped: []candidate{other}, unlisted: []candidate{other}, unlistedW: []Weighed{{Provider: "a", Model: "m"}}}
		out, planned := onlyRuleCandidates(&RuleHit{Use: "a/m", Only: true}, []provider.Member{m}, cs, pl)
		if len(out) != 1 || out[0].p.Key != first.p.Key || len(planned.order) != 1 || len(planned.held)+len(planned.capped)+len(planned.unlisted) != 0 {
			t.Fatalf("exclusive member admitted another account (via %v): candidates %+v, plan %+v", via, out, planned)
		}
		if left := candidatesInMembers(cs, []provider.Member{m}); len(left) != 1 || left[0].p.Key != first.p.Key {
			t.Fatalf("strict leftovers escaped the selected account: %+v", left)
		}
	}
}

func TestCustomRetryExclusiveNestedGroupKeepsItsOwnChoices(t *testing.T) {
	for _, code := range []int{200, 503} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			fresh(t)
			a := &exclusiveUpstream{replies: []reply{{code, "", chatOK}}}
			b := &exclusiveUpstream{replies: []reply{{200, "", chatOK}}}
			c := &exclusiveUpstream{replies: []reply{{200, "", chatOK}}}
			exclusiveProvider(t, "a", provider.Chat, a)
			exclusiveProvider(t, "b", provider.Chat, b)
			exclusiveProvider(t, "c", provider.Chat, c)
			for _, g := range []provider.Group{
				{ID: "deep", Name: "Deep", Members: []string{"a/m", "b/m"}, Routing: provider.Ordered},
				{ID: "inner", Name: "Inner", Members: []string{"b/m", "group/deep"}, Routing: provider.Ordered, Rules: []provider.Rule{{Use: "group/deep", Only: true, Where: []provider.Cond{{Field: "tokens", Op: "gte", Value: "0"}}}}},
				{ID: "outer", Name: "Outer", Members: []string{"group/inner", "c/m"}, Routing: provider.Ordered},
			} {
				if err := provider.SaveGroup(g); err != nil {
					t.Fatal(err)
				}
			}
			customPolicyOn(t, "a", testCustomPolicy(503, 0, "fallback"))
			wantB := int64(0)
			if code == 503 {
				wantB = 1
			}
			if status, body := postAs(t, New(), "", strings.Replace(exclusiveNormal, "group/g", "group/outer", 1)); status != 200 || a.n.Load() != 1 || b.n.Load() != wantB || c.n.Load() != 0 {
				t.Fatalf("nested exclusive group lost its own choices or escaped: %d %s (a %d b %d c %d)", status, body, a.n.Load(), b.n.Load(), c.n.Load())
			}
		})
	}
}

func TestCustomRetryUntilCancellationRetriesQuietTimeoutBeforeContent(t *testing.T) {
	fresh(t)
	quietFast(t)
	oldLimit, oldQuiet := translatedQuietLongest, agentQuietMost
	translatedQuietLongest, agentQuietMost = 200*time.Millisecond, 5*time.Second
	t.Cleanup(func() { translatedQuietLongest, agentQuietMost = oldLimit, oldQuiet })
	var n atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			http.NotFound(w, r)
			return
		}
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		if n.Add(1) == 1 {
			io.WriteString(w, sse(`data: {"id":"quiet","choices":[{"index":0,"delta":{"role":"assistant"}}]}`))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		io.WriteString(w, sse(`data: {"id":"good","choices":[{"index":0,"delta":{"role":"assistant","content":"hello"}}]}`, `data: {"id":"good","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`, `data: [DONE]`))
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "a", Name: "A", Key: "k", Models: []string{"m"}, Chat: up.URL}); err != nil {
		t.Fatal(err)
	}
	policy := testCustomPolicy(504, 0, "pass")
	policy.UntilCanceled, policy.MaxElapsedMS = true, 1
	policy.Rules[0].DelayMS, policy.Rules[0].MaxDelayMS = 100, 100
	customPolicyOn(t, "a", policy)
	w := httptest.NewRecorder()
	New().Handler().ServeHTTP(w, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"a/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`)))
	if n.Load() != 2 || !strings.Contains(w.Body.String(), "hello") || strings.Contains(w.Body.String(), "sent nothing") {
		t.Fatalf("quiet timeout bypassed the user's retry rule: %s (calls %d)", w.Body, n.Load())
	}
}

// A timeout before content has no vendor failure to preserve. Forwarding it,
// with or without earlier keepalives, must not release the unfinished 200.
func TestCustomRetryQuietTimeoutForwarding(t *testing.T) {
	const quiet = "Relay sent nothing for 1s; the request was ended"
	for _, proto := range []provider.Protocol{provider.Chat, provider.Anthropic, provider.Responses, provider.Gemini} {
		for _, sent := range []bool{false, true} {
			t.Run(string(proto)+"/"+strconv.FormatBool(sent), func(t *testing.T) {
				w := httptest.NewRecorder()
				if sent {
					w.Header().Set("Content-Type", "text/event-stream")
					w.WriteHeader(http.StatusOK)
					w.WriteString(": keepalive\n\n")
				}
				h := newHoldWriter(w, true)
				h.status, h.stream, h.stuck = http.StatusOK, true, quiet
				h.header.Set("Content-Type", "text/event-stream")
				h.held.WriteString(`data: {"id":"unfinished"}` + "\n\n")
				p := provider.Provider{Name: "Relay"}
				d := customDecision{action: "pass", message: quiet}
				status, _, _ := customErrorTo(w, &keptAlive{sent: sent, model: "relay/m", proto: proto}, proto, p, "m", h, http.StatusGatewayTimeout, d)
				want := http.StatusGatewayTimeout
				if sent {
					want = http.StatusOK
				}
				if status != http.StatusGatewayTimeout || w.Code != want || !strings.Contains(w.Body.String(), quiet) || strings.Contains(w.Body.String(), "unfinished") {
					t.Fatalf("quiet timeout released an unfinished successful stream: status %d, HTTP %d, body %s", status, w.Code, w.Body)
				}
			})
		}
	}
}

// Neither option is a migration: ordinary bounded custom policies retain their
// previous late-stream rest, while continuing retries opt out of that rest.
func TestCustomRetryLateStreamRetryModesAreOptIn(t *testing.T) {
	for _, until := range []bool{false, true} {
		t.Run(strconv.FormatBool(until), func(t *testing.T) {
			fresh(t)
			partial := sse(`data: {"id":"one","choices":[{"index":0,"delta":{"role":"assistant","content":"half"}}]}`,
				`data: {"error":{"message":"connection lost mid-reply (unexpected EOF)"}}`)
			a := &exclusiveUpstream{replies: []reply{{200, "text/event-stream", partial}}}
			exclusiveProvider(t, "a", provider.Chat, a)
			policy := testCustomPolicy(502, 1, "pass")
			policy.UntilCanceled = until
			if until {
				policy.Rules[0].DelayMS, policy.Rules[0].MaxDelayMS = 100, 100
			}
			customPolicyOn(t, "a", policy)
			s := New()
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"a/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`)))
			r := lastRoute(s)
			if a.n.Load() != 1 || !strings.Contains(w.Body.String(), "half") || r.Status != 200 || len(r.Tries) != 1 || (r.Tries[0].Rest != nil) != !until || restedAny("a") != !until {
				t.Fatalf("late-stream rest changed outside the chosen retry mode: until %v, body %s, route %+v", until, w.Body, r)
			}
		})
	}
}

// The allow-list does not change a finite error policy. Its permitted fallback
// can take the client's next request after the first member's late rest.
func TestCustomRetryExclusiveFiniteLateFailureKeepsAllowedFallbacks(t *testing.T) {
	fresh(t)
	partial := sse(`data: {"id":"one","choices":[{"index":0,"delta":{"role":"assistant","content":"half"}}]}`,
		`data: {"error":{"message":"connection lost mid-reply (unexpected EOF)"}}`)
	a := &exclusiveUpstream{replies: []reply{{200, "text/event-stream", partial}}}
	b := &exclusiveUpstream{replies: []reply{{200, "", chatOK}}}
	c := &exclusiveUpstream{replies: []reply{{200, "", chatOK}}}
	exclusiveProvider(t, "a", provider.Chat, a)
	exclusiveProvider(t, "b", provider.Chat, b)
	exclusiveProvider(t, "c", provider.Chat, c)
	if err := provider.SaveGroup(provider.Group{ID: "g", Name: "G", Members: []string{"a/m", "b/m", "c/m"}, Routing: provider.Ordered,
		Affinity: provider.AffinityOff, FirstToken: provider.FirstTokenWait, Patience: provider.PatienceOff,
		Rules: []provider.Rule{{Use: "a/m", More: []string{"b/m"}, Only: true, Where: []provider.Cond{{Field: "tokens", Op: "gte", Value: "0"}}}}}); err != nil {
		t.Fatal(err)
	}
	customPolicyOn(t, "a", testCustomPolicy(502, 1, "fallback"))
	s := New()
	body := strings.Replace(exclusiveNormal, `"messages"`, `"stream":true,"messages"`, 1)
	if _, out := postAs(t, s, "s1", body); !strings.Contains(out, "half") || a.n.Load() != 1 || b.n.Load() != 0 || c.n.Load() != 0 {
		t.Fatalf("finite late reply was replayed: %s (a %d b %d c %d)", out, a.n.Load(), b.n.Load(), c.n.Load())
	}
	first := lastRoute(s)
	if first.Tries[0].Rest == nil || !restedAny("a") {
		t.Fatalf("exclusive allow-list changed the finite retry policy's rest: %+v", first)
	}
	if _, out := postAs(t, s, "s1", body); !strings.Contains(out, "hello") || a.n.Load() != 1 || b.n.Load() != 1 || c.n.Load() != 0 {
		t.Fatalf("finite retry escaped its allowed fallback: %s (a %d b %d c %d)", out, a.n.Load(), b.n.Load(), c.n.Load())
	}
}
