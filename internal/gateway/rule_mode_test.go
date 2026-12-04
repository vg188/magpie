package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
)

// This vendor serves actual HTTP requests from the gateway, including unary
// JSON, SSE, HTTP failures and a 200 whose promised body is cut short. Probes
// do not consume replies. Its recording is safe under concurrent handlers.
type ruleModeReply struct {
	status int
	body   string
	cut    bool
}

type ruleModeCall struct {
	Path, Model string
	Stream      bool
}

type ruleModeVendor struct {
	mu      sync.Mutex
	replies []ruleModeReply
	calls   []ruleModeCall
	seen    chan struct{}
}

const ruleModeChatStream = "data: {\"id\":\"ok\",\"object\":\"chat.completion.chunk\",\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hello\"}}]}\n\ndata: {\"id\":\"ok\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
const ruleModeResponse = `{"id":"ok","object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hello"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`
const ruleModeFailure = `{"error":{"message":"mock vendor unavailable"}}`

func (v *ruleModeVendor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"data":[{"id":"m","object":"model"}]}`)
		return
	}
	var ask struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	if err := json.NewDecoder(r.Body).Decode(&ask); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	v.mu.Lock()
	i := len(v.calls)
	v.calls = append(v.calls, ruleModeCall{r.URL.Path, ask.Model, ask.Stream})
	x := ruleModeReply{status: 200}
	if len(v.replies) > 0 {
		x = v.replies[min(i, len(v.replies)-1)]
	}
	v.mu.Unlock()
	if v.seen != nil {
		select {
		case v.seen <- struct{}{}:
		default:
		}
	}
	body := x.body
	ctype := "application/json"
	if ask.Stream {
		ctype = "text/event-stream"
		if body == "" {
			if strings.HasSuffix(r.URL.Path, "/responses") {
				body = sse(`event: response.created`+"\n"+`data: {"type":"response.created","response":{"id":"ok","object":"response","status":"in_progress","output":[]}}`,
					`event: response.output_text.delta`+"\n"+`data: {"type":"response.output_text.delta","delta":"hello"}`,
					`event: response.completed`+"\n"+`data: {"type":"response.completed","response":`+ruleModeResponse+`}`)
			} else {
				body = ruleModeChatStream
			}
		}
	} else if body == "" {
		if strings.HasSuffix(r.URL.Path, "/responses") {
			body = ruleModeResponse
		} else {
			body = chatOK
		}
	}
	w.Header().Set("Content-Type", ctype)
	if x.cut {
		w.Header().Set("Content-Length", "99999")
	}
	w.WriteHeader(x.status)
	io.WriteString(w, body)
	if x.cut {
		w.(http.Flusher).Flush()
	}
}

func (v *ruleModeVendor) requests() []ruleModeCall {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]ruleModeCall(nil), v.calls...)
}

func ruleModeProvider(t *testing.T, id string, proto provider.Protocol, v *ruleModeVendor) {
	t.Helper()
	up := httptest.NewServer(v)
	t.Cleanup(up.Close)
	p := provider.Provider{ID: id, Name: strings.ToUpper(id), Key: "mock-key", Models: []string{"m"}, Patience: provider.PatienceOff}
	if proto == provider.Responses {
		p.Responses = up.URL + "/v1"
	} else {
		p.Chat = up.URL + "/v1"
	}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
}

func ruleModeGroup(t *testing.T, pick string, rules []provider.Rule, change ...func(*provider.Group)) {
	t.Helper()
	// Put the compactor first: the default is an explicit choice, not order.
	g := provider.Group{ID: "g", Name: "Rule group", Members: []string{"b/m", "a/m"}, Routing: provider.RuleMode,
		Pick: pick, Rules: rules, Affinity: provider.AffinityOff, Patience: provider.PatienceOff}
	for _, f := range change {
		f(&g)
	}
	if err := provider.SaveGroup(g); err != nil {
		t.Fatal(err)
	}
}

func ruleModeGateway(t *testing.T, finished ...chan struct{}) *httptest.Server {
	t.Helper()
	handler := New().Handler()
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r)
		if len(finished) > 0 {
			finished[0] <- struct{}{}
		}
	}))
	t.Cleanup(gw.Close)
	return gw
}

func ruleModePost(t *testing.T, gw *httptest.Server, path, body string, headers ...[2]string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, gw.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("x-session-id", "rule-mode-session")
	for _, h := range headers {
		r.Header.Set(h[0], h[1])
	}
	resp, err := gw.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(out)
}

func TestCustomRetryRuleModeUnmatchedProtocols(t *testing.T) {
	asks := []struct{ path, body string }{
		{"/v1/chat/completions", exclusiveNormal},
		{"/v1/messages", `{"model":"group/g","max_tokens":50,"messages":[{"role":"user","content":"hi"}]}`},
		{"/v1/responses", `{"model":"group/g","input":"hi"}`},
		{"/v1beta/interactions", `{"model":"group/g","input":"hi","store":false}`},
	}
	for _, ask := range asks {
		for _, stream := range []bool{false, true} {
			t.Run(ask.path+"/stream="+strconv.FormatBool(stream), func(t *testing.T) {
				fresh(t)
				a, b := &ruleModeVendor{}, &ruleModeVendor{}
				ruleModeProvider(t, "a", provider.Chat, a)
				ruleModeProvider(t, "b", provider.Chat, b)
				ruleModeGroup(t, "a/m", []provider.Rule{{Use: "b/m", Compact: true}})
				body := ask.body
				if stream {
					body = strings.Replace(body, `"model":`, `"stream":true,"model":`, 1)
				}
				code, out := ruleModePost(t, ruleModeGateway(t), ask.path, body)
				calls := a.requests()
				if code != 200 || len(calls) != 1 || len(b.requests()) != 0 || calls[0].Model != "m" || stream && !strings.Contains(out, "hello") {
					t.Fatalf("rule mode lost its explicit unmatched destination: %d %s (a %+v b %+v)", code, out, calls, b.requests())
				}
			})
		}
	}
}

func TestCustomRetryRuleModeNeverFallsBack(t *testing.T) {
	for _, action := range []string{"pass", "fallback"} {
		for _, compact := range []bool{false, true} {
			t.Run(action+"/compact="+strconv.FormatBool(compact), func(t *testing.T) {
				fresh(t)
				a := &ruleModeVendor{replies: []ruleModeReply{{503, ruleModeFailure, false}}}
				b := &ruleModeVendor{replies: []ruleModeReply{{503, ruleModeFailure, false}}}
				ruleModeProvider(t, "a", provider.Chat, a)
				ruleModeProvider(t, "b", provider.Chat, b)
				rules := []provider.Rule{{Use: "b/m", Compact: true}}
				if compact {
					// A later matching rule must not become an implicit fallback.
					rules = append(rules, provider.Rule{Use: "a/m", Where: []provider.Cond{{Field: "tokens", Op: "gte", Value: "0"}}})
				}
				ruleModeGroup(t, "a/m", rules)
				selected, other, id, body := a, b, "a", exclusiveNormal
				if compact {
					selected, other, id, body = b, a, "b", exclusiveCompact
				}
				customPolicyOn(t, id, testCustomPolicy(503, 1, action))
				code, out := ruleModePost(t, ruleModeGateway(t), "/v1/chat/completions", body)
				if code != 503 || len(selected.requests()) != 2 || len(other.requests()) != 0 {
					t.Fatalf("rule mode escaped its selected destination: %d %s (selected %+v other %+v)", code, out, selected.requests(), other.requests())
				}
			})
		}
	}
}

func TestCustomRetryRuleModeCompactionAndReturn(t *testing.T) {
	fresh(t)
	a, b := &ruleModeVendor{}, &ruleModeVendor{}
	ruleModeProvider(t, "a", provider.Chat, a)
	ruleModeProvider(t, "b", provider.Chat, b)
	ruleModeGroup(t, "a/m", []provider.Rule{{Use: "b/m", Compact: true}})
	gw := ruleModeGateway(t)
	for _, body := range []string{exclusiveNormal, exclusiveCompact, exclusiveNormal} {
		if code, out := ruleModePost(t, gw, "/v1/chat/completions", body); code != 200 {
			t.Fatalf("rule mode compaction round trip failed: %d %s", code, out)
		}
	}
	if len(a.requests()) != 2 || len(b.requests()) != 1 {
		t.Fatalf("rule mode compaction changed the unmatched destination: a %+v b %+v", a.requests(), b.requests())
	}
}

func TestCustomRetryRuleModeUnaryCompaction(t *testing.T) {
	fresh(t)
	a := &ruleModeVendor{replies: []ruleModeReply{{200, `{"id":"wrong","object":"response.compaction","output":[{"type":"compaction","encrypted_content":"wrong"}]}`, false}}}
	b := &ruleModeVendor{replies: []ruleModeReply{{200, `{"id":"summary","object":"response.compaction","output":[{"type":"compaction","encrypted_content":"mock-checkpoint"}]}`, false}}}
	ruleModeProvider(t, "a", provider.Responses, a)
	ruleModeProvider(t, "b", provider.Responses, b)
	ruleModeGroup(t, "a/m", []provider.Rule{{Use: "b/m", Compact: true}})
	code, out := ruleModePost(t, ruleModeGateway(t), "/v1/responses/compact", `{"model":"group/g","input":"hi"}`)
	if code != 200 || len(a.requests()) != 0 || len(b.requests()) != 1 || b.requests()[0].Path != "/v1/responses/compact" || !strings.Contains(out, "mock-checkpoint") {
		t.Fatalf("rule mode did not match unary compaction: %d %s (a %+v b %+v)", code, out, a.requests(), b.requests())
	}
}

func TestCustomRetryRuleModeRejectsUnmatched(t *testing.T) {
	for _, rules := range [][]provider.Rule{nil, {{Use: "b/m", Compact: true}}} {
		fresh(t)
		a, b := &ruleModeVendor{}, &ruleModeVendor{}
		ruleModeProvider(t, "a", provider.Chat, a)
		ruleModeProvider(t, "b", provider.Chat, b)
		ruleModeGroup(t, "", rules)
		code, out := ruleModePost(t, ruleModeGateway(t), "/v1/chat/completions", exclusiveNormal)
		if code != 503 || !strings.Contains(out, "no routing rule matched and no unmatched destination is set") || len(a.requests())+len(b.requests()) != 0 {
			t.Fatalf("rule mode did not reject an unmatched request: %d %s (a %+v b %+v)", code, out, a.requests(), b.requests())
		}
	}
}

func TestCustomRetryRuleModeUnavailableDestination(t *testing.T) {
	for _, compact := range []bool{false, true} {
		fresh(t)
		a, b := &ruleModeVendor{}, &ruleModeVendor{}
		ruleModeProvider(t, "a", provider.Chat, a)
		ruleModeProvider(t, "b", provider.Chat, b)
		id, body := "a/m", exclusiveNormal
		if compact {
			id, body = "b/m", exclusiveCompact
		}
		ruleModeGroup(t, "a/m", []provider.Rule{{Use: "b/m", Compact: true}}, func(g *provider.Group) { g.Off = []string{id} })
		code, out := ruleModePost(t, ruleModeGateway(t), "/v1/chat/completions", body)
		if code != 503 || len(a.requests())+len(b.requests()) != 0 {
			t.Fatalf("rule mode replaced an unavailable destination: %d %s (a %+v b %+v)", code, out, a.requests(), b.requests())
		}
	}
}

func TestCustomRetryRuleModeRematchesToolRound(t *testing.T) {
	fresh(t)
	a, b := &ruleModeVendor{}, &ruleModeVendor{}
	ruleModeProvider(t, "a", provider.Chat, a)
	ruleModeProvider(t, "b", provider.Chat, b)
	ruleModeGroup(t, "a/m", []provider.Rule{{Use: "b/m", Tokens: 1000}})
	gw := ruleModeGateway(t)
	if code, out := ruleModePost(t, gw, "/v1/chat/completions", exclusiveNormal); code != 200 {
		t.Fatalf("first request: %d %s", code, out)
	}
	body := `{"model":"group/g","messages":[{"role":"user","content":"hi"},{"role":"assistant","tool_calls":[{"id":"one","type":"function","function":{"name":"read_file","arguments":"{}"}}]},{"role":"tool","tool_call_id":"one","content":"` + strings.Repeat("long tool result ", 2000) + `"}]}`
	code, out := ruleModePost(t, gw, "/v1/chat/completions", body)
	if code != 200 || len(a.requests()) != 1 || len(b.requests()) != 1 {
		t.Fatalf("rule mode reused a within-turn decision: %d %s (a %+v b %+v)", code, out, a.requests(), b.requests())
	}
}

func TestCustomRetryRuleModeHTTP200Disconnect(t *testing.T) {
	fresh(t)
	a := &ruleModeVendor{replies: []ruleModeReply{{200, sse(`event: response.created` + "\n" + `data: {"type":"response.created","response":{"id":"cut","object":"response","status":"in_progress","output":[]}}`), true}, {200, "", false}}}
	b := &ruleModeVendor{}
	ruleModeProvider(t, "a", provider.Responses, a)
	ruleModeProvider(t, "b", provider.Chat, b)
	ruleModeGroup(t, "a/m", []provider.Rule{{Use: "b/m", Compact: true}})
	customPolicyOn(t, "a", testCustomPolicy(502, 1, "fallback"))
	code, out := ruleModePost(t, ruleModeGateway(t), "/v1/responses", `{"model":"group/g","stream":true,"input":"hi"}`)
	if code != 200 || len(a.requests()) != 2 || len(b.requests()) != 0 || !strings.Contains(out, "hello") || strings.Contains(out, "connection lost") {
		t.Fatalf("rule mode did not retry a disconnected 200 in place: %d %s (a %+v b %+v)", code, out, a.requests(), b.requests())
	}
}

func TestCustomRetryRuleModeLateStreamReturnsToDefault(t *testing.T) {
	fresh(t)
	a := &ruleModeVendor{replies: []ruleModeReply{{200, sse(`data: {"id":"cut","choices":[{"index":0,"delta":{"role":"assistant","content":"half"}}]}`), true}, {200, "", false}}}
	b := &ruleModeVendor{}
	ruleModeProvider(t, "a", provider.Chat, a)
	ruleModeProvider(t, "b", provider.Chat, b)
	ruleModeGroup(t, "a/m", []provider.Rule{{Use: "b/m", Compact: true}})
	policy := testCustomPolicy(502, 1, "fallback")
	policy.UntilCanceled = true
	policy.Rules[0].DelayMS, policy.Rules[0].MaxDelayMS = 100, 100
	customPolicyOn(t, "a", policy)
	gw := ruleModeGateway(t)
	body := strings.Replace(exclusiveNormal, `"messages"`, `"stream":true,"messages"`, 1)
	code, first := ruleModePost(t, gw, "/v1/chat/completions", body)
	if code != 200 || !strings.Contains(first, "half") || len(a.requests()) != 1 {
		t.Fatalf("a started stream was silently replayed: %d %s (a %+v)", code, first, a.requests())
	}
	code, out := ruleModePost(t, gw, "/v1/chat/completions", body)
	if code != 200 || !strings.Contains(out, "hello") || len(a.requests()) != 2 || len(b.requests()) != 0 || restedAny("a") {
		t.Fatalf("rule mode late failure changed the next request's default: %d %s (a %+v b %+v)", code, out, a.requests(), b.requests())
	}
}

func TestCustomRetryRuleModeStopsOnCancellation(t *testing.T) {
	fresh(t)
	a := &ruleModeVendor{replies: []ruleModeReply{{503, ruleModeFailure, false}}, seen: make(chan struct{}, 8)}
	b := &ruleModeVendor{}
	ruleModeProvider(t, "a", provider.Chat, a)
	ruleModeProvider(t, "b", provider.Chat, b)
	ruleModeGroup(t, "a/m", []provider.Rule{{Use: "b/m", Compact: true}})
	policy := testCustomPolicy(503, 0, "fallback")
	policy.UntilCanceled = true
	policy.Rules[0].DelayMS, policy.Rules[0].MaxDelayMS = 100, 100
	customPolicyOn(t, "a", policy)
	finished := make(chan struct{}, 2)
	gw := ruleModeGateway(t, finished)
	ctx, cancel := context.WithCancel(context.Background())
	r, _ := http.NewRequestWithContext(ctx, http.MethodPost, gw.URL+"/v1/chat/completions", strings.NewReader(exclusiveNormal))
	done := make(chan struct{})
	t.Cleanup(func() { cancel(); <-done })
	go func() {
		defer close(done)
		resp, err := gw.Client().Do(r)
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
	}()
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	for i := 0; i < 3; i++ {
		select {
		case <-a.seen:
		case <-done:
			t.Fatal("rule mode continuing policy stopped before cancellation")
		case <-deadline.C:
			t.Fatal("rule mode continuing policy did not retry")
		}
	}
	cancel()
	select {
	case <-done:
	case <-deadline.C:
		t.Fatal("rule mode did not stop on cancellation")
	}
	select {
	case <-finished:
	case <-deadline.C:
		t.Fatal("the canceled gateway request did not finish")
	}
	before := len(a.requests())
	a.mu.Lock()
	a.replies = []ruleModeReply{{200, "", false}}
	a.mu.Unlock()
	code, out := ruleModePost(t, gw, "/v1/chat/completions", exclusiveNormal)
	if code != 200 || len(a.requests()) != before+1 || len(b.requests()) != 0 {
		t.Fatalf("rule mode did not return to its default after cancellation: %d %s (a %+v b %+v)", code, out, a.requests(), b.requests())
	}
}

func TestCustomRetryRuleModeDoesNotRestartProviderPolicy(t *testing.T) {
	for _, outerMode := range []string{"", provider.Ordered, provider.RuleMode} {
		t.Run("outer="+outerMode, func(t *testing.T) {
			fresh(t)
			a := &ruleModeVendor{replies: []ruleModeReply{{503, ruleModeFailure, false}, {200, "", false}}}
			b, c := &ruleModeVendor{}, &ruleModeVendor{}
			ruleModeProvider(t, "a", provider.Chat, a)
			ruleModeProvider(t, "b", provider.Chat, b)
			ruleModeProvider(t, "c", provider.Chat, c)
			ruleModeGroup(t, "a/m", nil, func(g *provider.Group) { g.Patience = 10 })
			body := exclusiveNormal
			if outerMode != "" {
				pick := ""
				if outerMode == provider.RuleMode {
					pick = "group/g"
				}
				if err := provider.SaveGroup(provider.Group{ID: "outer", Name: "Outer", Members: []string{"group/g", "c/m"}, Routing: outerMode, Pick: pick, Patience: 10, Affinity: provider.AffinityOff}); err != nil {
					t.Fatal(err)
				}
				body = strings.Replace(body, "group/g", "group/outer", 1)
			}
			customPolicyOn(t, "a", testCustomPolicy(503, 0, "fallback"))
			code, out := ruleModePost(t, ruleModeGateway(t), "/v1/chat/completions", body)
			if code != 503 || len(a.requests()) != 1 || len(b.requests())+len(c.requests()) != 0 {
				t.Fatalf("rule mode restarted the exhausted provider policy: %d %s (a %+v b %+v c %+v)", code, out, a.requests(), b.requests(), c.requests())
			}
		})
	}
}

func TestCustomRetryRuleModeKeepsGatewayKeyRoutingOut(t *testing.T) {
	fresh(t)
	a, b := &ruleModeVendor{}, &ruleModeVendor{}
	ruleModeProvider(t, "a", provider.Chat, a)
	ruleModeProvider(t, "b", provider.Chat, b)
	ruleModeGroup(t, "a/m", []provider.Rule{{Use: "b/m", Compact: true}})
	keys, secrets := newCaller(t, "Override")
	if _, err := access.Update("routing-key", access.Change{Key: keys[0].ID, Routing: provider.Rotate}); err != nil {
		t.Fatal(err)
	}
	gw := ruleModeGateway(t)
	code, out := ruleModePost(t, gw, "/v1/chat/completions", exclusiveNormal, [2]string{"Authorization", "Bearer " + secrets[0]})
	if code != 200 || len(a.requests()) != 1 || len(b.requests()) != 0 {
		t.Fatalf("gateway key routing overrode rule mode: %d %s (a %+v b %+v)", code, out, a.requests(), b.requests())
	}
}

func TestCustomRetryRuleModeInvalidRequestFailsClosed(t *testing.T) {
	fresh(t)
	a, b := &ruleModeVendor{}, &ruleModeVendor{}
	ruleModeProvider(t, "a", provider.Chat, a)
	ruleModeProvider(t, "b", provider.Chat, b)
	ruleModeGroup(t, "a/m", nil)
	code, out := ruleModePost(t, ruleModeGateway(t), "/v1/chat/completions", `{"model":"group/g","messages":"not a message list"}`)
	if code != 400 || len(a.requests())+len(b.requests()) != 0 {
		t.Fatalf("rule mode forwarded an unreadable request: %d %s (a %+v b %+v)", code, out, a.requests(), b.requests())
	}
}

func TestCustomRetryRuleModeNonStreamHTTP200Disconnect(t *testing.T) {
	for _, proto := range []provider.Protocol{provider.Chat, provider.Responses} {
		t.Run(string(proto), func(t *testing.T) {
			fresh(t)
			a := &ruleModeVendor{replies: []ruleModeReply{{200, " \n", true}, {200, "", false}}}
			b := &ruleModeVendor{}
			ruleModeProvider(t, "a", proto, a)
			ruleModeProvider(t, "b", provider.Chat, b)
			ruleModeGroup(t, "a/m", []provider.Rule{{Use: "b/m", Compact: true}})
			customPolicyOn(t, "a", testCustomPolicy(502, 1, "fallback"))
			path, body := "/v1/responses", `{"model":"group/g","input":"hi"}`
			if proto == provider.Chat {
				path, body = "/v1/chat/completions", exclusiveNormal
			}
			code, out := ruleModePost(t, ruleModeGateway(t), path, body)
			if code != 200 || len(a.requests()) != 2 || len(b.requests()) != 0 || !strings.Contains(out, "hello") {
				t.Fatalf("rule mode did not retry a disconnected non-stream 200 in place: %d %s (a %+v b %+v)", code, out, a.requests(), b.requests())
			}
			for _, call := range a.requests() {
				if call.Stream {
					t.Fatalf("non-stream retry unexpectedly requested a stream: %+v", call)
				}
			}
		})
	}
}

func TestCustomRetryRuleModeNestedRejectsUnmatched(t *testing.T) {
	fresh(t)
	a, b, c := &ruleModeVendor{}, &ruleModeVendor{}, &ruleModeVendor{}
	ruleModeProvider(t, "a", provider.Chat, a)
	ruleModeProvider(t, "b", provider.Chat, b)
	ruleModeProvider(t, "c", provider.Chat, c)
	ruleModeGroup(t, "", nil)
	if err := provider.SaveGroup(provider.Group{ID: "outer", Name: "Outer", Members: []string{"group/g", "c/m"}, Routing: provider.Ordered, Patience: provider.PatienceOff}); err != nil {
		t.Fatal(err)
	}
	code, out := ruleModePost(t, ruleModeGateway(t), "/v1/chat/completions", strings.Replace(exclusiveNormal, "group/g", "group/outer", 1))
	if code != 503 || !strings.Contains(out, "no routing rule matched and no unmatched destination is set") || len(a.requests())+len(b.requests())+len(c.requests()) != 0 {
		t.Fatalf("nested rule mode escaped its unmatched rejection: %d %s (a %+v b %+v c %+v)", code, out, a.requests(), b.requests(), c.requests())
	}
}

func TestCustomRetryRuleModeAllowsExplicitMoreOnly(t *testing.T) {
	fresh(t)
	a, c := &ruleModeVendor{}, &ruleModeVendor{}
	b := &ruleModeVendor{replies: []ruleModeReply{{503, ruleModeFailure, false}}}
	ruleModeProvider(t, "a", provider.Chat, a)
	ruleModeProvider(t, "b", provider.Chat, b)
	ruleModeProvider(t, "c", provider.Chat, c)
	ruleModeGroup(t, "c/m", []provider.Rule{{Use: "b/m", More: []string{"a/m"}, Where: []provider.Cond{{Field: "tokens", Op: "gte", Value: "0"}}}},
		func(g *provider.Group) { g.Members = []string{"b/m", "c/m", "a/m"} })
	customPolicyOn(t, "b", testCustomPolicy(503, 0, "fallback"))
	code, out := ruleModePost(t, ruleModeGateway(t), "/v1/chat/completions", exclusiveNormal)
	if code != 200 || len(a.requests()) != 1 || len(b.requests()) != 1 || len(c.requests()) != 0 {
		t.Fatalf("rule mode lost its explicit allowed-member list: %d %s (a %+v b %+v c %+v)", code, out, a.requests(), b.requests(), c.requests())
	}
}
