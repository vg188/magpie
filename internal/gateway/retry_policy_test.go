package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

func customPolicyOn(t *testing.T, id string, policy *provider.RetryPolicy) {
	t.Helper()
	p, err := provider.Find(id)
	if err != nil {
		t.Fatal(err)
	}
	p.ErrorMode, p.RetryPolicy = "custom", policy
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
}

func testCustomPolicy(status int, retries int, exhausted string) *provider.RetryPolicy {
	p := provider.DefaultRetryPolicy()
	p.Rules = p.Rules[:1]
	r := &p.Rules[0]
	r.Name, r.Statuses, r.Retries, r.Exhausted = "test rule", []int{status}, retries, exhausted
	r.DelayMS, r.MaxDelayMS, r.Jitter, r.RetryAfter = 0, 0, 0, false
	return p
}

func TestCustomRetryExactCount(t *testing.T) {
	for _, count := range []int{0, 1, 4} {
		fresh(t)
		said := `{"error":{"message":"busy","code":"busy_now"}}`
		a := &scripted{replies: []reply{{503, "", said}}}
		scriptedOn(t, "a", provider.Chat, a)
		customPolicyOn(t, "a", testCustomPolicy(503, count, "pass"))
		s := New()
		status, body := postAs(t, s, "", `{"model":"a/m","messages":[{"role":"user","content":"hi"}]}`)
		if status != 503 || body != said || a.n != count+1 {
			t.Fatalf("%d retries: %d %s after %d requests", count, status, body, a.n)
		}
		if restedAny("a") {
			t.Fatal("custom handled error triggered a built-in rest")
		}
		tries := s.trace.routes[len(s.trace.routes)-1].Tries
		if len(tries) != count+1 || tries[0].PolicyRule != "test rule" || tries[len(tries)-1].PolicyAction != "pass" {
			t.Fatalf("policy trace: %+v", tries)
		}
	}
}

func TestCustomRetrySuccessAndFallback(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		fresh(t)
		a := &scripted{replies: []reply{{503, "", `{"error":{"message":"busy"}}`}, {200, "", chatOK}}}
		b := &scripted{replies: []reply{{200, "", chatOK}}}
		scriptedOn(t, "a", provider.Chat, a)
		scriptedOn(t, "b", provider.Chat, b)
		policy := testCustomPolicy(503, 1, "pass")
		model, wantA, wantB := "a/m", 2, 0
		if fallback {
			policy.Rules[0].Retries, policy.Rules[0].Exhausted = 0, "fallback"
			model, wantA, wantB = "group/g", 1, 1
			if err := provider.SaveGroup(provider.Group{Name: "G", Members: []string{"a/m", "b/m"}, Routing: provider.Ordered}); err != nil {
				t.Fatal(err)
			}
		}
		customPolicyOn(t, "a", policy)
		status, body := postAs(t, New(), "", `{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`)
		if status != 200 || !strings.Contains(body, "hello") || a.n != wantA || b.n != wantB {
			t.Fatalf("fallback %v: %d %s (a %d b %d)", fallback, status, body, a.n, b.n)
		}
	}
}

func TestCustomRetryVendorCodeAndForwarding(t *testing.T) {
	fresh(t)
	said := `{"type":"error","error":{"message":"Rejected by RULE","type":"vendor_rule","code":20031}}`
	a := &scripted{replies: []reply{{403, "", said}}}
	scriptedOn(t, "a", provider.Anthropic, a)
	policy := testCustomPolicy(403, 1, "pass")
	r := &policy.Rules[0]
	r.Codes, r.Content, r.ContentMatch = []string{"20031"}, "rejected.*rule", "regex"
	r.Response = &provider.RetryResponse{Status: 503, Type: "user_retry_exhausted", Message: "{provider}/{model} status={status} code={code} attempts={attempt} retries={retries}: {message}"}
	customPolicyOn(t, "a", policy)
	status, body := postAs(t, New(), "", `{"model":"a/m","messages":[{"role":"user","content":"hi"}]}`)
	if status != 503 || a.n != 2 || gjson.Get(body, "error.type").String() != "user_retry_exhausted" || gjson.Get(body, "error.code").Raw != "20031" ||
		gjson.Get(body, "error.message").String() != "A/m status=403 code=20031 attempts=2 retries=1: Rejected by RULE" {
		t.Fatalf("forwarded %d %s after %d", status, body, a.n)
	}
}

func TestCustomRetryBudgetAcrossChangingErrors(t *testing.T) {
	fresh(t)
	a := &scripted{replies: []reply{
		{429, "", `{"error":{"message":"slow down"}}`},
		{503, "", `{"error":{"message":"busy"}}`},
		{429, "", `{"error":{"message":"slow down"}}`},
	}}
	scriptedOn(t, "a", provider.Chat, a)
	policy := testCustomPolicy(429, 20, "pass")
	policy.MaxRetries = 2
	r := policy.Rules[0]
	r.Statuses = []int{503}
	policy.Rules = append(policy.Rules, r)
	customPolicyOn(t, "a", policy)
	status, _ := postAs(t, New(), "", `{"model":"a/m","messages":[{"role":"user","content":"hi"}]}`)
	if status != 429 || a.n != 3 {
		t.Fatalf("changing error reset the total budget: %d after %d", status, a.n)
	}
}

func TestCustomRetryUnmatchedAndNoExtraBudget(t *testing.T) {
	for _, unmatched := range []string{"pass", "magpie"} {
		fresh(t)
		a := &scripted{replies: []reply{{503, "", `{"error":{"message":"busy"}}`}, {429, "", `{"error":{"message":"slow down"}}`}}}
		scriptedOn(t, "a", provider.Chat, a)
		policy := testCustomPolicy(503, 4, "pass")
		policy.Unmatched = unmatched
		customPolicyOn(t, "a", policy)
		status, _ := postAs(t, New(), "", `{"model":"a/m","messages":[{"role":"user","content":"hi"}]}`)
		if status != 429 || a.n != 2 {
			t.Fatalf("%s started a second budget: %d after %d", unmatched, status, a.n)
		}
	}
	fresh(t)
	a := &scripted{replies: []reply{{401, "", `{"error":{"message":"invalid key"}}`}}}
	scriptedOn(t, "a", provider.Chat, a)
	customPolicyOn(t, "a", testCustomPolicy(503, 4, "pass"))
	status, _ := postAs(t, New(), "", `{"model":"a/m","messages":[{"role":"user","content":"hi"}]}`)
	if status != 401 || a.n != 1 {
		t.Fatalf("unmatched auth error: %d after %d", status, a.n)
	}
}

func TestCustomRetryAfterAndJitter(t *testing.T) {
	r := testCustomPolicy(429, 2, "pass").Rules[0]
	r.DelayMS, r.MaxDelayMS, r.Jitter = 1000, 5000, 0.25
	for range 50 {
		d, ok := customRetryDelay(r, 0, nil, time.Now())
		if !ok || d < 750*time.Millisecond || d > 1250*time.Millisecond {
			t.Fatalf("jitter out of range: %v %v", d, ok)
		}
	}
	r.RetryAfter, r.Jitter = true, 0
	now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	for _, header := range []http.Header{{"Retry-After": {"3"}}, {"Retry-After": {now.Add(3 * time.Second).Format(http.TimeFormat)}}} {
		if d, ok := customRetryDelay(r, 0, header, now); !ok || d != 3*time.Second {
			t.Fatalf("Retry-After not respected: %v %v", d, ok)
		}
	}
	if _, ok := customRetryDelay(r, 0, http.Header{"Retry-After": {"9"}}, now); ok {
		t.Fatal("Retry-After above the user cap was retried too early")
	}
}

func TestCustomRetryTimeBudgetAndPlainTemplates(t *testing.T) {
	p := provider.Provider{Name: "Relay", RetryPolicy: testCustomPolicy(503, 3, "pass")}
	p.RetryPolicy.MaxElapsedMS = 100
	p.RetryPolicy.Rules[0].DelayMS, p.RetryPolicy.Rules[0].MaxDelayMS = 10, 10
	now := time.Now()
	s, err := newCustomRetryState(p, now)
	if err != nil {
		t.Fatal(err)
	}
	if d := s.decide(p, 503, nil, []byte(`{"error":{"message":"busy"}}`), now.Add(95*time.Millisecond)); d.action != "pass" || s.total != 0 {
		t.Fatalf("retry would exceed time budget: %+v", d)
	}
	d := customDecision{message: "{status}", attempt: 2, retries: 1, response: &provider.RetryResponse{Message: "{message} {attempt} {retries}"}}
	if text := customErrorText(p, "m", 503, d); text != "{status} 2 1" {
		t.Fatalf("template evaluated substituted content: %q", text)
	}
	d.message = strings.Repeat("中文", 5000)
	d.response.Message = "{message}"
	if text := customErrorText(p, "m", 503, d); len(text) > 16384 || !utf8.ValidString(text) {
		t.Fatal("expanded template is unbounded or cuts UTF-8")
	}
}

func TestCustomRetryInitialAndLateStreamError(t *testing.T) {
	good := sse(`event: message_start`+"\n"+`data: {"type":"message_start","message":{"id":"ok","role":"assistant","content":[]}}`,
		`event: content_block_delta`+"\n"+`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello"}}`,
		`event: message_stop`+"\n"+`data: {"type":"message_stop"}`)
	failure := sse(`event: error` + "\n" + `data: {"type":"error","error":{"type":"overloaded_error","code":9901,"message":"Overloaded"}}`)
	for _, late := range []bool{false, true} {
		fresh(t)
		first := failure
		if late {
			first = sse(`event: message_start`+"\n"+`data: {"type":"message_start","message":{"id":"partial","role":"assistant","content":[]}}`,
				`event: content_block_delta`+"\n"+`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"half"}}`) + failure
		}
		a := &scripted{replies: []reply{{200, "text/event-stream", first}, {200, "text/event-stream", good}}}
		scriptedOn(t, "a", provider.Anthropic, a)
		policy := testCustomPolicy(529, 1, "pass")
		policy.Rules[0].Codes = []string{"9901"}
		customPolicyOn(t, "a", policy)
		w := httptest.NewRecorder()
		New().Handler().ServeHTTP(w, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"a/m","max_tokens":10,"stream":true,"messages":[{"role":"user","content":"hi"}]}`)))
		if late {
			if a.n != 1 || !strings.Contains(w.Body.String(), "half") || strings.Contains(w.Body.String(), "hello") {
				t.Fatalf("partial stream replayed: %s after %d", w.Body, a.n)
			}
		} else if a.n != 2 || !strings.Contains(w.Body.String(), "hello") || strings.Contains(w.Body.String(), "Overloaded") {
			t.Fatalf("initial error not retried: %s after %d", w.Body, a.n)
		}
	}
}

func TestCustomRetryCanceledDuringPause(t *testing.T) {
	fresh(t)
	up := &unreachable{}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	p := provider.Provider{ID: "a", Name: "A", Key: "k", Models: []string{"m"}, Chat: srv.URL}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	policy := testCustomPolicy(503, 3, "pass")
	policy.Rules[0].DelayMS, policy.Rules[0].MaxDelayMS = 3000, 3000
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
	if !inPause(s, 1, 10*time.Second) {
		cancel()
		<-done
		t.Fatal("custom retry never entered its pause")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("canceled custom retry kept waiting")
	}
	r := s.trace.routes[len(s.trace.routes)-1]
	if up.n.Load() != 1 || r.Status != 499 || !r.Tries[0].Gone || restedAny("a") {
		t.Fatalf("cancellation: upstream %d, route %+v", up.n.Load(), r)
	}
}

func TestCustomRetryCountsEarlierAttemptsAndResponseCodes(t *testing.T) {
	p := provider.Provider{Name: "Relay", RetryPolicy: testCustomPolicy(503, 4, "pass")}
	p.RetryPolicy.MaxRetries, p.RetryPolicy.Unmatched = 1, "magpie"
	s, err := newCustomRetryState(p, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if d := s.decide(p, 502, nil, []byte(`{"error":{"message":"other failure"}}`), time.Now()); d.action != "magpie" {
		t.Fatalf("unmatched choice changed: %+v", d)
	}
	d := s.decide(p, 503, nil, []byte(`{"response":{"error":{"code":9007199254740993,"message":"busy"}}}`), time.Now())
	if d.action != "pass" || d.attempt != 2 || d.retries != 1 || len(d.codes) == 0 || d.codes[0] != "9007199254740993" {
		t.Fatalf("earlier attempt or numeric Responses code lost: %+v", d)
	}
}

func TestCustomRetryForwardingAfterKeepalive(t *testing.T) {
	for _, proto := range []provider.Protocol{provider.Chat, provider.Anthropic, provider.Responses, provider.Gemini} {
		t.Run(string(proto), func(t *testing.T) {
			w := httptest.NewRecorder()
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			w.WriteString(": keepalive\n\n")
			h := newHoldWriter(w, true)
			h.status = http.StatusBadGateway
			h.held.WriteString(`{"error":{"code":"busy_now","message":"busy"}}`)
			p := provider.Provider{Name: "Relay"}
			d := customDecision{message: "busy", codes: []string{"busy_now"}, attempt: 3, retries: 2,
				response: &provider.RetryResponse{Status: http.StatusServiceUnavailable, Type: "user_retry_exhausted",
					Message: "{provider}/{model} after {attempt} attempts: {message}"}}
			status, _, typ := customErrorTo(w, &keptAlive{sent: true, model: "relay/m", proto: proto}, proto, p, "m", h, http.StatusBadGateway, d)
			var payload string
			for line := range strings.SplitSeq(w.Body.String(), "\n") {
				if data, ok := strings.CutPrefix(line, "data:"); ok {
					data = strings.TrimSpace(data)
					if gjson.Get(data, "error").Exists() || gjson.Get(data, "response.error").Exists() {
						payload = data
					}
				}
			}
			errPath := "error"
			if proto == provider.Responses {
				errPath = "response.error"
			}
			if status != http.StatusServiceUnavailable || w.Code != http.StatusOK || typ != "user_retry_exhausted" ||
				!strings.HasPrefix(w.Body.String(), ": keepalive\n\n") ||
				gjson.Get(payload, errPath+".message").String() != "Relay/m after 3 attempts: busy" {
				t.Fatalf("custom forwarding after keepalive: status %d, type %s, body %s", status, typ, w.Body)
			}
			if proto == provider.Gemini {
				if gjson.Get(payload, "error.code").Int() != http.StatusServiceUnavailable || gjson.Get(payload, "error.status").String() != "UNAVAILABLE" {
					t.Fatalf("custom forwarding changed Gemini's error shape: %s", payload)
				}
			} else if gjson.Get(payload, errPath+".type").String() != "user_retry_exhausted" || gjson.Get(payload, errPath+".code").String() != "busy_now" {
				t.Fatalf("custom forwarding lost its configured type or vendor code: %s", payload)
			}
		})
	}
}
