package gateway

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

// customRetryState belongs to a single request and provider, not to a key or
// rule. Changing the error or moving to another key cannot reset its budget.
type customRetryState struct {
	matcher  *provider.RetryMatcher
	started  time.Time
	total    int
	attempts int
	rules    map[int]int
}

type customDecision struct {
	action   string
	rule     string
	wait     time.Duration
	response *provider.RetryResponse
	message  string
	codes    []string
	attempt  int
	retries  int
}

func newCustomRetryState(p provider.Provider, started time.Time) (*customRetryState, error) {
	m, err := provider.NewRetryMatcher(p.RetryPolicy)
	if err != nil {
		return nil, fmt.Errorf("%s: invalid custom retry policy: %w", p.Name, err)
	}
	return &customRetryState{matcher: m, started: started, rules: map[int]int{}}, nil
}

func (s *customRetryState) decide(p provider.Provider, status int, header http.Header, body []byte, now time.Time) customDecision {
	message := provider.VendorWords(body)
	for _, path := range []string{"error.message", "response.error.message", "message"} {
		if value := gjson.GetBytes(body, path); value.Type == gjson.String && value.String() != "" {
			message = value.String()
			break
		}
	}
	if message == "" {
		message = http.StatusText(status)
	}
	codes := retryErrorCodes(body)
	s.attempts++
	d := customDecision{action: p.RetryPolicy.Unmatched, message: message, codes: codes, attempt: s.attempts, retries: s.attempts - 1}
	i := s.matcher.Match(status, codes, message, string(body))
	if i < 0 {
		// Once a custom retry has been spent, an unmatched new error must
		// not start a second, built-in retry budget on the same provider.
		if s.total > 0 {
			d.action = "pass"
		}
		return d
	}
	r := p.RetryPolicy.Rules[i]
	d.action, d.rule, d.response = r.Action, r.Name, r.Response
	if d.rule == "" {
		d.rule = strconv.Itoa(i + 1)
	}
	if r.Action != "retry" {
		return d
	}
	wait, respects := customRetryDelayFor(r, s.rules[i], header, now, p.RetryPolicy.UntilCanceled)
	if !respects || !p.RetryPolicy.UntilCanceled && (s.total >= p.RetryPolicy.MaxRetries || s.attempts-1 >= p.RetryPolicy.MaxRetries || s.rules[i] >= r.Retries ||
		now.Add(wait).Sub(s.started) >= time.Duration(p.RetryPolicy.MaxElapsedMS)*time.Millisecond) {
		d.action = r.Exhausted
		return d
	}
	d.wait = wait
	s.total++
	s.rules[i]++
	return d
}

func customRetryDelay(r provider.RetryRule, n int, header http.Header, now time.Time) (time.Duration, bool) {
	return customRetryDelayFor(r, n, header, now, false)
}

func customRetryDelayFor(r provider.RetryRule, n int, header http.Header, now time.Time, untilCanceled bool) (time.Duration, bool) {
	wait := r.Delay(n)
	if r.Jitter > 0 && wait > 0 {
		wait = time.Duration(float64(wait) * (1 + (rand.Float64()*2-1)*r.Jitter))
		wait = min(wait, time.Duration(r.MaxDelayMS)*time.Millisecond)
	}
	if untilCanceled {
		wait = max(wait, 100*time.Millisecond)
	}
	if r.RetryAfter {
		if after := retryAfter(header, now); after > 0 {
			if !untilCanceled && after > time.Duration(r.MaxDelayMS)*time.Millisecond {
				// Never retry sooner than the vendor asked, or wait longer
				// than the user allowed: use the exhausted action instead.
				return 0, false
			}
			wait = max(wait, after)
		}
	}
	return wait, true
}

// retryErrorCodes keeps numeric codes as their string spelling and also
// considers type/status names, without losing a numeric code to float64.
func retryErrorCodes(body []byte) []string {
	var codes []string
	for _, path := range []string{"error.code", "response.error.code", "code", "error.type", "response.error.type", "error.status", "status_code", "error.status_code"} {
		v := gjson.GetBytes(body, path)
		if v.Type == gjson.String || v.Type == gjson.Number {
			codes = append(codes, v.String())
		}
	}
	return codes
}

func customErrorBody(h *holdWriter) []byte {
	if h.failure != 0 {
		// An initial SSE error's message loses its vendor code in errBody;
		// look at the held data frame before using that message instead.
		for line := range strings.SplitSeq(string(h.held.Bytes()), "\n") {
			if data, ok := strings.CutPrefix(line, "data:"); ok {
				data = strings.TrimSpace(data)
				if gjson.Get(data, "error").Exists() || gjson.Get(data, "response.error").Exists() {
					return []byte(data)
				}
			}
		}
	}
	return h.errBody()
}

func customErrorText(p provider.Provider, model string, status int, d customDecision) string {
	code := ""
	if len(d.codes) > 0 {
		code = d.codes[0]
	}
	msg := strings.NewReplacer("{provider}", p.Name, "{model}", model, "{status}", strconv.Itoa(status),
		"{code}", code, "{message}", d.message, "{attempt}", strconv.Itoa(d.attempt),
		"{retries}", strconv.Itoa(d.retries)).Replace(d.response.Message)
	if len(msg) > 16384 {
		msg = msg[:16384]
		for !utf8.ValidString(msg) {
			msg = msg[:len(msg)-1]
		}
	}
	return msg
}

// customErrorTo retains the vendor's body/headers when no replacement was
// requested. Once keepalives sent the headers, the error stays in that stream.
func customErrorTo(w http.ResponseWriter, kept *keptAlive, from provider.Protocol, p provider.Provider, model string, h *holdWriter, status int, d customDecision) (int, string, string) {
	if d.response == nil {
		// Gateway timeouts have no vendor error body to release. Do not
		// forward the unfinished HTTP 200 stream held before the timeout.
		if h.slow || h.stuck != "" {
			failTo(w, kept, from, status, d.message)
		} else {
			h.release()
		}
		return status, nameOnce(p, d.message), provider.ErrorType(customErrorBody(h))
	}
	msg := customErrorText(p, model, status, d)
	if d.response.Status != 0 {
		status = d.response.Status
	}
	typ := d.response.Type
	if typ == "" {
		typ = errorTypeFor(status)
	}
	if kept.sent {
		sw := newSSEWriter(w)
		sw.begun = true
		ev := Event{Kind: KError, Status: status, Text: msg}
		// Reuse the stream encoders' explicit error metadata, so the
		// configured type survives keepalives as it does an HTTP error.
		ev.Said, _ = json.Marshal(map[string]any{"error": map[string]string{"type": typ}})
		if len(d.codes) > 0 {
			ev.Code = d.codes[0]
		}
		makeEncoder(from, sw, &Request{Model: kept.model}).event(ev)
	} else {
		for k, vs := range h.header {
			if l := strings.ToLower(k); l == "retry-after" || strings.Contains(l, "ratelimit") {
				w.Header()[k] = vs
			}
		}
		var code any
		for _, path := range []string{"error.code", "response.error.code", "code"} {
			if value := gjson.GetBytes(customErrorBody(h), path); value.Type == gjson.String || value.Type == gjson.Number {
				code = json.RawMessage(value.Raw)
				break
			}
		}
		if code == nil && len(d.codes) > 0 {
			code = d.codes[0]
		}
		writeErrorAs(w, from, status, typ, msg, code, nil)
	}
	return status, nameOnce(p, msg), typ
}

// Keep unbounded retries from growing the in-memory routing story without
// bound. Billing records are written separately; no usage rows are dropped.
const customRetryTraceLimit = 128

func appendCustomRetryTry(r *Route, attempt Try, untilCanceled bool) {
	if untilCanceled && len(r.Tries) >= customRetryTraceLimit {
		copy(r.Tries[1:], r.Tries[2:])
		r.Tries = r.Tries[:len(r.Tries)-1]
		r.RetryTriesOmitted++
	}
	r.Tries = append(r.Tries, attempt)
}
