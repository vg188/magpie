package provider

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
)

// RetryPolicy is an opt-in policy for one API-key provider. Rules are ordered:
// the first enabled match wins. MaxRetries bounds retries across all rules,
// keys and models of that provider in one gateway request.
type RetryPolicy struct {
	Unmatched    string      `json:"unmatched"`
	MaxRetries   int         `json:"maxRetries"`
	MaxElapsedMS int         `json:"maxElapsedMs"`
	Rules        []RetryRule `json:"rules"`
	// UntilCanceled ignores retry-count and elapsed budgets for retry rules.
	// Client cancellation/deadlines and the no-replay boundary still apply.
	UntilCanceled bool `json:"untilCanceled,omitempty"`
}

// RetryRule matches statuses and vendor codes with OR within each list, and
// AND between lists and content. An empty condition imposes no restriction.
// Retries counts additional attempts, not the initial request. A Response is
// used only when the final action is pass; nil preserves the vendor's error.
type RetryRule struct {
	Name          string         `json:"name"`
	Enabled       bool           `json:"enabled"`
	Statuses      []int          `json:"statuses,omitempty"`
	Codes         []string       `json:"codes,omitempty"`
	Content       string         `json:"content,omitempty"`
	ContentMatch  string         `json:"contentMatch,omitempty"`
	CaseSensitive bool           `json:"caseSensitive,omitempty"`
	Action        string         `json:"action"`
	Retries       int            `json:"retries"`
	Backoff       string         `json:"backoff"`
	DelayMS       int            `json:"delayMs"`
	MaxDelayMS    int            `json:"maxDelayMs"`
	Multiplier    float64        `json:"multiplier"`
	Jitter        float64        `json:"jitter"`
	RetryAfter    bool           `json:"retryAfter"`
	Exhausted     string         `json:"exhausted"`
	Response      *RetryResponse `json:"response,omitempty"`
}

// RetryResponse replaces an error's message and optionally its HTTP status
// and type, in the agent's protocol. Zero Status preserves the upstream's.
// Templates are plain text; named slots are substituted once, never evaluated.
type RetryResponse struct {
	Status  int    `json:"status"`
	Type    string `json:"type,omitempty"`
	Message string `json:"message"`
}

// DefaultRetryPolicy provides a conservative starting point, not a migration.
// Only choosing Custom strategy in the editor (or errors=custom) enables it.
func DefaultRetryPolicy() *RetryPolicy {
	return &RetryPolicy{Unmatched: "pass", MaxRetries: 6, MaxElapsedMS: 120000, Rules: []RetryRule{
		{Name: "Rate limits", Enabled: true, Statuses: []int{429}, Action: "retry", Retries: 3,
			Backoff: "exponential", DelayMS: 1000, MaxDelayMS: 30000, Multiplier: 2, Jitter: 0.2, RetryAfter: true, Exhausted: "fallback"},
		{Name: "Temporary errors", Enabled: true, Statuses: []int{408, 500, 502, 503, 504, 529}, Action: "retry", Retries: 2,
			Backoff: "fixed", DelayMS: 1000, MaxDelayMS: 10000, Multiplier: 2, RetryAfter: true, Exhausted: "pass"},
	}}
}

// CustomErrors says the user selected their own error rules. A missing or
// invalid policy still owns errors: the gateway reports it, never silently
// substitutes magpie's defaults for a broken user configuration.
func (p Provider) CustomErrors() bool {
	return p.ErrorMode == "custom" && p.TakesPassErrors()
}

// ControlsErrors suppresses lower-level automatic error retries. Custom
// retries are owned by the request's outer loop, before any reply is released.
func (p Provider) ControlsErrors() bool {
	return p.PassesErrors() || p.CustomErrors()
}

// checkErrorPolicy also maps explicit legacy modes back to PassErrors, so
// old clients still read and edit them. Dormant custom rules stay saved.
func (p *Provider) checkErrorPolicy() error {
	switch p.ErrorMode {
	case "":
	case "pass", "magpie":
		p.PassErrors = p.ErrorMode == "pass"
		p.ErrorMode = ""
	case "custom":
		if !p.TakesPassErrors() {
			return fmt.Errorf("%s isn't an API-key provider; custom retry rules are for one", p.Name)
		}
		if p.RetryPolicy == nil {
			return fmt.Errorf("custom error handling needs a retry policy")
		}
		p.PassErrors = false
	default:
		return fmt.Errorf("errorMode is magpie, pass or custom, not %q", p.ErrorMode)
	}
	if p.RetryPolicy != nil {
		return p.RetryPolicy.Validate()
	}
	return nil
}

// Validate bounds user input before it is persisted or compiled. Go's regexp
// engine (RE2 syntax) has linear-time matching; no user code is executed.
func (p *RetryPolicy) Validate() error {
	if p == nil {
		return fmt.Errorf("custom error handling needs a retry policy")
	}
	if p.Unmatched != "pass" && p.Unmatched != "magpie" {
		return fmt.Errorf("retry policy: unmatched is pass or magpie")
	}
	if p.MaxRetries < 0 || p.MaxRetries > 20 {
		return fmt.Errorf("retry policy: maxRetries must be between 0 and 20")
	}
	if p.MaxElapsedMS < 1 || p.MaxElapsedMS > 600000 {
		return fmt.Errorf("retry policy: maxElapsedMs must be between 1 and 600000")
	}
	if len(p.Rules) > 32 {
		return fmt.Errorf("retry policy: at most 32 rules")
	}
	for i, r := range p.Rules {
		if p.UntilCanceled && r.Enabled && r.Action == "retry" && r.DelayMS < 100 {
			return fmt.Errorf("retry rule %d: retrying until cancellation needs a delay of at least 100ms", i+1)
		}
		if err := r.validate(); err != nil {
			return fmt.Errorf("retry rule %d (%s): %w", i+1, r.Name, err)
		}
	}
	return nil
}

func (r RetryRule) validate() error {
	if len(r.Name) > 128 || len(r.Content) > 1024 || len(r.Statuses) > 32 || len(r.Codes) > 32 {
		return fmt.Errorf("name/content or condition list is too long")
	}
	for _, s := range r.Statuses {
		if s < 400 || s > 599 {
			return fmt.Errorf("HTTP statuses must be between 400 and 599")
		}
	}
	for _, c := range r.Codes {
		if strings.TrimSpace(c) == "" || len(c) > 128 {
			return fmt.Errorf("vendor codes must be nonempty and at most 128 bytes")
		}
	}
	switch r.ContentMatch {
	case "", "contains", "exact", "regex":
	default:
		return fmt.Errorf("contentMatch is contains, exact or regex")
	}
	if r.ContentMatch == "regex" && r.Content != "" {
		if _, err := regexp.Compile(r.pattern()); err != nil {
			return fmt.Errorf("invalid RE2 expression: %w", err)
		}
	}
	if r.Action != "retry" && r.Action != "pass" && r.Action != "fallback" {
		return fmt.Errorf("action is retry, pass or fallback")
	}
	if r.Exhausted != "pass" && r.Exhausted != "fallback" {
		return fmt.Errorf("exhausted is pass or fallback")
	}
	if r.Retries < 0 || r.Retries > 20 {
		return fmt.Errorf("retries must be between 0 and 20")
	}
	if r.Backoff != "fixed" && r.Backoff != "linear" && r.Backoff != "exponential" {
		return fmt.Errorf("backoff is fixed, linear or exponential")
	}
	if r.DelayMS < 0 || r.MaxDelayMS < r.DelayMS || r.MaxDelayMS > 300000 {
		return fmt.Errorf("delayMs must be nonnegative and no greater than maxDelayMs (at most 300000)")
	}
	if math.IsNaN(r.Multiplier) || math.IsInf(r.Multiplier, 0) || r.Multiplier < 1 || r.Multiplier > 10 {
		return fmt.Errorf("multiplier must be between 1 and 10")
	}
	if math.IsNaN(r.Jitter) || math.IsInf(r.Jitter, 0) || r.Jitter < 0 || r.Jitter > 1 {
		return fmt.Errorf("jitter must be between 0 and 1")
	}
	if r.Response != nil {
		if r.Response.Status != 0 && (r.Response.Status < 400 || r.Response.Status > 599) {
			return fmt.Errorf("forwarded status is 0 (original) or between 400 and 599")
		}
		if len(r.Response.Type) > 128 || len(r.Response.Message) > 8192 {
			return fmt.Errorf("forwarded error type or message is too long")
		}
	}
	return nil
}

func (r RetryRule) pattern() string {
	if r.CaseSensitive {
		return r.Content
	}
	return "(?i)" + r.Content
}

// RetryMatcher compiles a bounded policy once per provider per request, only
// when that provider first fails. Successful requests do no matching work.
type RetryMatcher struct {
	policy *RetryPolicy
	regex  []*regexp.Regexp
}

func NewRetryMatcher(p *RetryPolicy) (*RetryMatcher, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	m := &RetryMatcher{policy: p, regex: make([]*regexp.Regexp, len(p.Rules))}
	for i, r := range p.Rules {
		if r.ContentMatch == "regex" && r.Content != "" {
			m.regex[i], _ = regexp.Compile(r.pattern()) // Validate checked it
		}
	}
	return m, nil
}

// Match returns the first rule's index, or -1. codes are the upstream's
// numeric/string code and type; message is its extracted message, raw its
// bounded error body. Exact matches concern the message, not its JSON wrapper.
func (m *RetryMatcher) Match(status int, codes []string, message, raw string) int {
	for i, r := range m.policy.Rules {
		if !r.Enabled || len(r.Statuses) > 0 && !slices.Contains(r.Statuses, status) {
			continue
		}
		if len(r.Codes) > 0 && !slices.ContainsFunc(r.Codes, func(c string) bool { return slices.Contains(codes, c) }) {
			continue
		}
		if r.Content != "" {
			want, text, body := r.Content, message, raw
			if !r.CaseSensitive && r.ContentMatch != "regex" {
				want, text, body = strings.ToLower(want), strings.ToLower(text), strings.ToLower(body)
			}
			ok := false
			switch r.ContentMatch {
			case "exact":
				ok = text == want
			case "regex":
				ok = m.regex[i].MatchString(message) || m.regex[i].MatchString(raw)
			default:
				ok = strings.Contains(text, want) || strings.Contains(body, want)
			}
			if !ok {
				continue
			}
		}
		return i
	}
	return -1
}

// Delay is the rule's nth retry delay (n starts at zero), before jitter and
// Retry-After. Float calculations saturate at the configured maximum.
func (r RetryRule) Delay(n int) time.Duration {
	d := float64(r.DelayMS)
	switch r.Backoff {
	case "linear":
		d *= float64(n + 1)
	case "exponential":
		d *= math.Pow(r.Multiplier, float64(n))
	}
	return time.Duration(min(d, float64(r.MaxDelayMS))) * time.Millisecond
}

func (p *RetryPolicy) clone() *RetryPolicy {
	if p == nil {
		return nil
	}
	v := *p
	v.Rules = slices.Clone(p.Rules)
	for i := range v.Rules {
		v.Rules[i].Statuses = slices.Clone(p.Rules[i].Statuses)
		v.Rules[i].Codes = slices.Clone(p.Rules[i].Codes)
		if p.Rules[i].Response != nil {
			r := *p.Rules[i].Response
			v.Rules[i].Response = &r
		}
	}
	return &v
}
