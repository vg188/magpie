// User-defined retry rules in the provider's Advanced editor. All controls
// write the draft, not the saved provider. The gateway validates RE2 patterns
// and the full schema; the page checks ordinary inputs before sending Save.
if (!document.querySelector("link[data-retry-rules]")) {
  const css = document.createElement("link");
  css.rel = "stylesheet";
  css.href = new URL("./retryrules.css", import.meta.url).href;
  css.dataset.retryRules = "1";
  document.head.append(css);
}
const retryChecks = new WeakMap();
const retryActions = [
  { v: "retry", name: "Retry request" },
  { v: "pass", name: "Forward error" },
  { v: "fallback", name: "Try next candidate" },
];
const retryBackoffs = [
  { v: "fixed", name: "Fixed interval" },
  { v: "linear", name: "Linear backoff" },
  { v: "exponential", name: "Exponential backoff" },
];
function retryPick(label, opts, value, changed) {
  const b = el("button", "sess-pick retry-pick");
  b.type = "button";
  b.setAttribute("aria-haspopup", "menu");
  b.setAttribute("aria-expanded", "false");
  b.setAttribute("aria-label", t(label));
  const paint = () => b.replaceChildren(el("span", "", t(opts.find((o) => o.v === value)?.name || opts[0].name)), svg(CHEV, 11, 1.6));
  paint();
  b.onclick = (e) => {
    e.stopPropagation();
    if (b.classList.contains("open")) return closeProtoMenu();
    openProtoMenu(b, opts, value, (v) => { value = v; paint(); changed(v); }, label, "sess-menu");
  };
  return b;
}
function newRetryRule(n) {
  return { name: t("Retry rule {n}", { n }), enabled: true, statuses: [503], codes: [], content: "", contentMatch: "contains",
    caseSensitive: false, action: "retry", retries: 2, backoff: "fixed", delayMs: 1000, maxDelayMs: 30000,
    multiplier: 2, jitter: 0, retryAfter: true, exhausted: "pass" };
}
function initialRetryPolicy() {
  const rate = newRetryRule(1), busy = newRetryRule(2);
  Object.assign(rate, { name: t("Retry rate limits"), statuses: [429], retries: 3, backoff: "exponential", jitter: 0.2, exhausted: "fallback" });
  Object.assign(busy, { name: t("Retry temporary errors"), statuses: [408, 500, 502, 503, 504, 529], maxDelayMs: 10000 });
  return { unmatched: "pass", maxRetries: 6, maxElapsedMs: 120000, rules: [rate, busy] };
}
window.retryPolicyCheck = function(ed, d) {
  for (const check of retryChecks.get(d) || []) {
    if (!check.box.isConnected || check.box.disabled) continue;
    if (check.ok()) {
      check.box.removeAttribute("aria-invalid");
      check.box.setCustomValidity("");
      continue;
    }
    check.box.setAttribute("aria-invalid", "true");
    check.box.setCustomValidity(t("Invalid retry settings. Check the highlighted field."));
    for (let p = check.box.parentElement; p && p !== ed; p = p.parentElement) {
      if (p.tagName === "DETAILS") p.open = true;
      if (p.hidden) p.hidden = false;
    }
    readerScrolls(1000);
    check.box.focus(NO_SCROLL);
    check.box.scrollIntoView({ block: "nearest" });
    editorError(t("Invalid retry settings. Check the highlighted field."));
    return false;
  }
  return true;
};
window.retryPolicyEditor = function(slot, d) {
  // This default is created only after Custom strategy was explicitly picked.
  // An existing policy was already deep-copied by draftOf before its baseline.
  d.retryPolicy ||= initialRetryPolicy();
  const policy = d.retryPolicy, checks = [];
  retryChecks.set(d, checks);
  slot.replaceChildren();
  slot.classList.add("retry-policy");
  const intro = el("p", "retry-intro", t("Rules run from top to bottom. The first matching enabled rule wins."));
  slot.append(intro);
  function wrap(label, control, hint) {
    const f = el("div", "retry-field"), l = el("label", "", t(label));
    const boxes = control.matches("input,textarea,button") ? [control] : [...control.querySelectorAll("input,textarea,button")];
    for (const box of boxes) if (!box.hasAttribute("aria-label")) box.setAttribute("aria-label", t(label));
    if (boxes[0]) { boxes[0].id ||= "retry-field-" + ++fieldIDs; l.htmlFor = boxes[0].id; }
    f.append(l, control);
    if (hint) {
      const help = el("p", "retry-help", t(hint));
      help.id = "retry-help-" + ++fieldIDs;
      boxes.forEach((b) => b.setAttribute("aria-describedby", help.id));
      f.append(help);
    }
    return f;
  }
  function text(label, owner, key, limit = 128, multiline = false) {
    const box = multiline ? el("textarea") : input(owner[key] || "");
    if (multiline) { box.value = owner[key] || ""; box.rows = 3; box.spellcheck = false; }
    box.maxLength = limit;
    box.dataset.retryField = key;
    box.oninput = () => { owner[key] = box.value; box.setCustomValidity(""); };
    checks.push({ box, ok: () => new TextEncoder().encode(box.value).length <= limit });
    return wrap(label, box);
  }
  function number(label, owner, key, min, max, integer = true, scale = 1) {
    const box = input(String((owner[key] ?? 0) * scale));
    box.inputMode = integer ? "numeric" : "decimal";
    box.dataset.retryField = key;
    const parsed = () => box.value.trim() ? decimalOf(box.value) : NaN;
    const valid = () => Number.isFinite(parsed()) && parsed() >= min && parsed() <= max && (!integer || Number.isInteger(parsed()));
    box.oninput = () => {
      if (valid()) { owner[key] = parsed() / scale; box.removeAttribute("aria-invalid"); }
      box.setCustomValidity("");
    };
    checks.push({ box, ok: valid });
    return wrap(label, box);
  }
  function flag(label, owner, key, changed) {
    const [wrap, box] = tick(t(label), !!owner[key]);
    box.dataset.retryField = key;
    box.onchange = () => { owner[key] = box.checked; changed?.(box.checked); };
    return wrap;
  }
  const syncBudgets = () => {
    for (const box of slot.querySelectorAll("[data-retry-field]")) {
      if (["maxRetries", "maxElapsedMs", "retries"].includes(box.dataset.retryField)) box.disabled = !!policy.untilCanceled;
    }
    for (const help of slot.querySelectorAll("[data-retry-mode]")) {
      help.hidden = (help.dataset.retryMode === "until") !== !!policy.untilCanceled;
    }
  };
  function modeHelp(label, mode) {
    const help = el("p", "retry-help", t(label));
    help.dataset.retryMode = mode;
    return help;
  }
  const untilHint = modeHelp("Retry-count and time budgets are ignored. Client cancellation and deadlines still stop retries; streamed content is never replayed.", "until");
  slot.append(flag("Retry until success or cancellation", policy, "untilCanceled", syncBudgets), untilHint);
  const limits = el("div", "retry-grid retry-limits");
  limits.append(number("Total retry limit", policy, "maxRetries", 0, 20), number("Time budget (ms)", policy, "maxElapsedMs", 1, 600000));
  const unmatched = retryPick("Unmatched errors", [{ v: "pass", name: "Pass through" }, { v: "magpie", name: "magpie handles" }], policy.unmatched, (v) => { policy.unmatched = v; });
  limits.append(wrap("Unmatched errors", unmatched));
  slot.append(limits, modeHelp("The total limit applies across rules and keys. Once a custom retry runs, an unmatched error is forwarded without extra built-in retries.", "bounded"));
  const list = el("div", "retry-rule-list");
  slot.append(list);
  policy.rules.forEach((r, index) => {
    const card = el("details", "retry-rule"), summary = el("summary", "retry-rule-summary");
    card.open = index === 0;
    const title = el("span", "retry-rule-title", r.name || t("Retry rule {n}", { n: index + 1 }));
    summary.append(el("span", "retry-order", String(index + 1)), title, el("span", "retry-rule-state", t(r.enabled ? "Enabled" : "Disabled")));
    const tools = el("span", "retry-rule-tools");
    function button(label, fn, disabled = false) {
      const b = el("button", "", t(label));
      b.type = "button";
      b.disabled = disabled;
      b.onclick = (e) => { e.preventDefault(); e.stopPropagation(); fn(); };
      tools.append(b);
    }
    function move(to) {
      [policy.rules[index], policy.rules[to]] = [policy.rules[to], policy.rules[index]];
      retryPolicyEditor(slot, d);
    }
    button("Move retry rule up", () => move(index - 1), index === 0);
    button("Move retry rule down", () => move(index + 1), index === policy.rules.length - 1);
    button("Remove retry rule", () => { policy.rules.splice(index, 1); retryPolicyEditor(slot, d); });
    summary.append(tools);
    card.append(summary);
    const body = el("div", "retry-rule-body");
    body.append(flag("Enable retry rule", r, "enabled", (on) => { summary.querySelector(".retry-rule-state").textContent = t(on ? "Enabled" : "Disabled"); }));
    const match = el("div", "retry-grid");
    const nameField = text("Retry rule name", r, "name");
    nameField.querySelector("input").addEventListener("input", () => { title.textContent = r.name || t("Retry rule {n}", { n: index + 1 }); });
    match.append(nameField);
    const statuses = input((r.statuses || []).join(", "));
    statuses.dataset.retryField = "statuses";
    const statusesOf = () => statuses.value.trim() ? statuses.value.trim().split(/[,;\s]+/).map(Number) : [];
    const validStatuses = () => statusesOf().length <= 32 && statusesOf().every((n) => Number.isInteger(n) && n >= 400 && n <= 599);
    statuses.oninput = () => {
      if (validStatuses()) { r.statuses = statusesOf(); statuses.removeAttribute("aria-invalid"); }
      statuses.setCustomValidity("");
    };
    checks.push({ box: statuses, ok: validStatuses });
    match.append(wrap("HTTP status codes", statuses, "Comma-separated codes, such as 429, 503. Empty matches any error status."));
    const codes = input((r.codes || []).join(", "));
    codes.dataset.retryField = "codes";
    const codesOf = () => codes.value.split(/[,;\n]+/).map((s) => s.trim()).filter(Boolean);
    codes.oninput = () => { r.codes = codesOf(); codes.setCustomValidity(""); };
    checks.push({ box: codes, ok: () => codesOf().length <= 32 && codesOf().every((s) => new TextEncoder().encode(s).length <= 128) });
    match.append(wrap("Vendor error codes", codes, "Numeric codes and error type names are supported. Different condition fields must all match."));
    const content = text("Error content", r, "content", 1024, true);
    content.classList.add("retry-wide");
    match.append(content);
    match.append(wrap("Content matching", retryPick("Content matching", [{ v: "contains", name: "Contains text" }, { v: "exact", name: "Exact message" }, { v: "regex", name: "Regular expression (RE2)" }], r.contentMatch || "contains", (v) => { r.contentMatch = v; })));
    match.append(flag("Case-sensitive content", r, "caseSensitive"));
    body.append(el("h4", "", t("Retry conditions")), match, el("p", "retry-help", t("Empty conditions match every error. Regular expressions use Go RE2 syntax and are checked when saved.")));
    const action = retryPick("On matching error", retryActions, r.action, (v) => { r.action = v; parameters.hidden = v !== "retry"; });
    body.append(wrap("On matching error", action));
    const parameters = el("div", "retry-parameters");
    parameters.hidden = r.action !== "retry";
    const timing = el("div", "retry-grid");
    const maxDelay = number("Maximum delay (ms)", r, "maxDelayMs", 0, 300000);
    checks.push({ box: maxDelay.querySelector("input"), ok: () => r.maxDelayMs >= r.delayMs });
    const initialDelay = number("Initial delay (ms)", r, "delayMs", 0, 300000);
    checks.push({ box: initialDelay.querySelector("input"), ok: () => !policy.untilCanceled || !r.enabled || r.action !== "retry" || r.delayMs >= 100 });
    timing.append(number("Additional retry attempts", r, "retries", 0, 20), wrap("Interval strategy", retryPick("Interval strategy", retryBackoffs, r.backoff, (v) => { r.backoff = v; })),
      initialDelay, maxDelay, number("Exponential multiplier", r, "multiplier", 1, 10, false), number("Random jitter (%)", r, "jitter", 0, 100, false, 100));
    parameters.append(el("h4", "", t("Retry parameters")), timing, el("p", "retry-help", t("Fixed: same delay. Linear: 1×, 2×, 3×. Exponential: multiplier^n. Delays are capped.")), flag("Respect Retry-After", r, "retryAfter"),
      modeHelp("Retry attempts exclude the initial request. If Retry-After exceeds the maximum delay or time budget, use the exhausted action.", "bounded"),
      wrap("When retries are exhausted", retryPick("When retries are exhausted", retryActions.filter((a) => a.v !== "retry"), r.exhausted, (v) => { r.exhausted = v; })));
    body.append(parameters);
    const forwarded = el("div", "retry-forward");
    const [customize, on] = tick(t("Customize forwarded error"), !!r.response);
    const showForward = () => {
      forwarded.replaceChildren();
      forwarded.hidden = !on.checked;
      if (!on.checked) return;
      const response = r.response;
      const grid = el("div", "retry-grid");
      grid.append(number("Forwarded HTTP status (0 keeps original)", response, "status", 0, 599), text("Forwarded error type", response, "type"));
      const statusBox = grid.querySelector("input[data-retry-field='status']");
      checks.push({ box: statusBox, ok: () => response.status === 0 || response.status >= 400 && response.status <= 599 });
      const message = text("Forwarded message template", response, "message", 8192, true);
      message.classList.add("retry-wide");
      grid.append(message);
      forwarded.append(grid, el("p", "retry-help", t("Template slots: {provider}, {model}, {status}, {code}, {message}, {attempt}, {retries}. Plain text only; no scripts or extra destination.")));
    };
    on.dataset.retryField = "customize";
    on.onchange = () => {
      r.response = on.checked ? { status: 0, type: "", message: "{provider}: {message} (attempt {attempt})" } : undefined;
      showForward();
    };
    body.append(el("h4", "", t("Final error forwarding")), customize, forwarded);
    showForward();
    card.append(body);
    list.append(card);
  });
  if (!policy.rules.length) list.append(el("p", "retry-empty", t("No rules yet. Unmatched errors use the choice above.")));
  const add = el("button", "retry-add", t("Add retry rule"));
  add.type = "button";
  add.disabled = policy.rules.length >= 32;
  add.onclick = () => {
    policy.rules.push(newRetryRule(policy.rules.length + 1));
    retryPolicyEditor(slot, d);
    const last = slot.querySelector(".retry-rule:last-child");
    last.open = true;
    last.querySelector("input[data-retry-field='name']").focus();
  };
  slot.append(add, el("p", "retry-help", t("Only errors before response content reaches the agent can be retried. Repeating a request may incur additional provider charges.")),
    modeHelp("When retrying until cancellation, use at least 100ms initial delay. Retry-After may extend the wait beyond the backoff cap.", "until"));
  syncBudgets();
};
