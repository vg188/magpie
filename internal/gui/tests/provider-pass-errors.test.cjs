// Run with Node's test runner and Playwright on the module path; see README.md.
// ne9ko9 (Discord): a user who wants a provider's errors as the vendor sent
// them, asked once, says so under Advanced: "Errors", magpie handles by
// default, Pass through picked from the app's menu (never a native
// select). Picked and saved, it posts passErrors: true; one saved so opens
// with Advanced open and Pass through shown, and magpie handles posts
// false. A provider of a key, a preset's too, has it; a signed-in account
// has none and its Save sends none. Every language, wide and narrow.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const base = {
  icon: "generic", chat: "", responses: "", anthropic: "", catalog: "",
  models: [{ id: "glm-5", name: "glm-5", on: true }], agents: [], fallback: [], headers: {},
  key: { set: true, masked: "sk-…agg" }, keyList: [], balanceToken: { takes: false, set: false }, proxy: "", searches: false,
};
const agg = { ...base, id: "agg", name: "Local Aggregator", chat: "http://127.0.0.1:8317/v1", passErrors: false, takesPassErrors: true };
const kept = { ...base, id: "kept", name: "Kept Relay", chat: "http://127.0.0.1:8318/v1", passErrors: true, takesPassErrors: true };
const openai = { ...base, id: "openai", name: "OpenAI", preset: "openai", chat: "https://api.openai.example/v1", passErrors: false, takesPassErrors: true };
const configuredRule = (name, statuses) => ({ name, enabled: true, statuses, codes: [], content: "", contentMatch: "contains", caseSensitive: false,
  action: "retry", retries: 2, backoff: "fixed", delayMs: 1000, maxDelayMs: 10000, multiplier: 2, jitter: 0, retryAfter: true, exhausted: "pass" });
const configured = { ...base, id: "configured", name: "Configured Relay", chat: "http://127.0.0.1:8319/v1", takesPassErrors: true, passErrors: false,
  errorMode: "custom", retryPolicy: { unmatched: "pass", maxRetries: 6, maxElapsedMs: 120000,
    rules: [configuredRule("First custom rule", [503]), configuredRule("Second custom rule", [429])] } };
const codex = {
  id: "codex", name: "Codex", icon: "codex-color", chat: "", responses: "", anthropic: "", catalog: "",
  models: [{ id: "gpt-6", name: "GPT-6", on: true }], agents: [], fallback: [], headers: {}, keyList: [],
  account: { agent: "codex", agentName: "Codex", user: "me@example.com", plan: "PLUS", logins: [{ user: "me@example.com", plan: "PLUS", active: true, on: true }] },
  proxy: "",
};

function serve(lang, posts) {
  const providers = {
    providers: [agg, kept, openai, codex, configured].map((p) => structuredClone(p)),
    presets: [{ id: "openai", name: "OpenAI", kind: "vendor", icon: "openai", chat: "https://api.openai.example/v1", added: true }],
    excluded: [], gateway: { running: true, window: true },
  };
  const state = { agents: [], profiles: [], settings: { lang, theme: "light" } };
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/providers") return json(providers);
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname.startsWith("/api/provider/") && route.request().method() === "POST") {
      const body = route.request().postDataJSON();
      posts.push({ action: url.pathname.slice("/api/provider/".length), body });
      const p = providers.providers.find((p) => p.id === body.id);
      if (p && url.pathname === "/api/provider/save") for (const key of ["passErrors", "errorMode", "retryPolicy"]) {
        if (key in body) p[key] = structuredClone(body[key]);
      }
      return json(providers);
    }
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

const strings = [
  "Errors", "magpie handles", "Pass through", "Custom strategy", "Add retry rule", "Move retry rule up", "Remove retry rule", "Cancel",
  "Contains text", "Regular expression (RE2)", "Content matching", "When retries are exhausted", "Forward error",
  "No rules yet. Unmatched errors use the choice above.",
  "Retry until success or cancellation",
  "Retry-count and time budgets are ignored. Client cancellation and deadlines still stop retries; streamed content is never replayed.",
  "When retrying until cancellation, use at least 100ms initial delay. Retry-After may extend the wait beyond the backoff cap.",
];

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh", "zh-TW", "ja", "de"]) {
    for (const width of [1100, 420]) {
      const open = async (t, name) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        let page;
        t.after(async () => {
          if (process.env.ARTIFACT_DIR && page) {
            await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
            await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-${width}-${name}-limit-rest.png`), fullPage: true });
          }
          await browser.close();
        });
        page = await (await browser.newContext({ viewport: { width, height: 760 }, reducedMotion: "reduce" })).newPage();
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        const errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        const posts = [];
        await page.route("**/*", serve(lang, posts));
        await page.goto("http://magpie.test/?view=providers");
        const w = await page.evaluate(([lang, ks]) => Object.fromEntries(ks.map((k) => [k, (I18N[lang] || {})[k] || k])), [lang, [...strings, "Save"]]);
        await page.locator(".row.provider", { hasText: name }).click();
        await page.locator(".editor .bar").waitFor();
        return { page, errors, posts, w };
      };
      const adv = (page) => page.locator(".editor details.advanced");
      const unfold = async (page) => {
        await adv(page).waitFor({ state: "attached" });
        if (!(await adv(page).evaluate((d) => d.open))) await adv(page).locator(":scope > summary").click();
      };
      const pick = (page) => page.locator(".editor button.pass-errors");
      const choose = async (page, w, name) => {
        await page.evaluate(() => { readerScrolls(1000); document.activeElement?.blur(); });
        await pick(page).scrollIntoViewIfNeeded();
        await pick(page).click();
        const item = page.locator(".proto-menu .pm-item", { hasText: w[name] });
        assert.equal(await page.locator(".proto-menu .pm-item").count(), 3);
        const r = await page.locator(".proto-menu").boundingBox();
        assert.ok(r.x >= 0 && r.x + r.width <= width + 1, `the menu fits: ${JSON.stringify(r)}`);
        await item.click();
        await page.locator(".proto-menu").waitFor({ state: "detached" });
      };
      const save = async (page, posts, w) => {
        const n = posts.length;
        await page.locator(".editor .bar").getByRole("button", { name: w.Save, exact: true }).click();
        for (let i = 0; i < 50 && posts.length === n; i++) await page.waitForTimeout(50);
        return posts.at(-1);
      };

      test(`${engine} ${lang} ${width}: a provider of a key has magpie handle its errors by default, and is saved to pass them through`, async (t) => {
        const { page, errors, posts, w } = await open(t, "Local Aggregator");
        if (lang !== "en") {
          const missing = await page.evaluate(([lang, ks]) => ks.filter((k) => !(I18N[lang] || {})[k]), [lang, strings]);
          assert.deepEqual(missing, [], `every string has its ${lang}`);
        }
        assert.equal(await adv(page).evaluate((d) => d.open), false, "Advanced stays folded while it is as by default");
        await unfold(page);
        assert.equal(await pick(page).innerText(), w["magpie handles"]);
        assert.equal(await page.locator(".editor select").count(), 0, "no native select");
        await pick(page).scrollIntoViewIfNeeded();
        const r = await pick(page).boundingBox();
        assert.ok(r.width > 40 && r.x >= 0 && r.x + r.width <= width, `the control fits: ${JSON.stringify(r)}`);
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), true, "no sideways scroll");
        await choose(page, w, "Pass through");
        assert.equal(await pick(page).innerText(), w["Pass through"]);
        const saved = await save(page, posts, w);
        assert.equal(saved.action, "save");
        assert.equal(saved.body.id, "agg");
        assert.equal(saved.body.passErrors, true);
        assert.deepEqual(errors, []);
      });

      test(`${engine} ${lang} ${width}: one saved to pass them opens so with Advanced open, and magpie handles is saved`, async (t) => {
        const { page, errors, posts, w } = await open(t, "Kept Relay");
        assert.equal(await adv(page).evaluate((d) => d.open), true, "Advanced opens with it set");
        assert.equal(await pick(page).innerText(), w["Pass through"]);
        await choose(page, w, "magpie handles");
        const saved = await save(page, posts, w);
        assert.equal(saved.body.id, "kept");
        assert.equal(saved.body.passErrors, false);
        assert.deepEqual(errors, []);
      });

      const retryInput = (scope, key) => scope.locator(`input[data-retry-field="${key}"],textarea[data-retry-field="${key}"]`);
      const retryMenu = async (page, scope, w, label, option) => {
        await page.evaluate(() => { readerScrolls(1000); document.activeElement?.blur(); });
        await scope.getByRole("button", { name: w[label], exact: true }).click();
        await page.locator(".proto-menu .pm-item").filter({ hasText: w[option] }).click();
        await page.locator(".proto-menu").waitFor({ state: "detached" });
      };
      const readyPolicy = async (page) => {
        const slot = page.locator(".editor .retry-policy");
        await slot.waitFor();
        await page.waitForFunction(() => !!document.querySelector("link[data-retry-rules]")?.sheet);
        return slot;
      };
      test(`${engine} ${lang} ${width}: custom rules expand, save all parameters, and reopen without loss`, async (t) => {
        const { page, errors, posts, w } = await open(t, "Local Aggregator");
        await unfold(page);
        await choose(page, w, "Custom strategy");
        const policy = await readyPolicy(page), rule = policy.locator(".retry-rule").first();
        assert.equal(await policy.locator(".retry-rule").count(), 2);
        await retryInput(policy, "maxRetries").fill("5");
        await retryInput(policy, "maxElapsedMs").fill("9000");
        await retryInput(rule, "name").fill("user-defined busy rule");
        await retryInput(rule, "statuses").fill("429, 503");
        await retryInput(rule, "codes").fill("1302, busy_now");
        await retryInput(rule, "content").fill("busy|rate limit");
        await retryMenu(page, rule, w, "Content matching", "Regular expression (RE2)");
        await retryInput(rule, "retries").fill("4");
        await retryInput(rule, "delayMs").fill("250");
        await retryInput(rule, "maxDelayMs").fill("5000");
        await retryInput(rule, "multiplier").fill("3");
        await retryInput(rule, "jitter").fill("10");
        await rule.locator("input[data-retry-field='retryAfter']").uncheck();
        await retryMenu(page, rule, w, "When retries are exhausted", "Forward error");
        await rule.locator("input[data-retry-field='customize']").check();
        await retryInput(rule, "status").fill("503");
        await retryInput(rule, "type").fill("retry_exhausted");
        await retryInput(rule, "message").fill("{provider}: {message} after {attempt} attempts");
        assert.equal(await page.locator(".editor select").count(), 0, "the new fields use app menus, not native selects");
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, "custom editor does not scroll sideways");
        if (process.env.ARTIFACT_DIR && lang === "zh") {
          await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
          await rule.locator(".retry-forward").scrollIntoViewIfNeeded();
          await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-${width}-custom-retry-forward.png`), fullPage: true });
          await rule.locator(".retry-grid").first().scrollIntoViewIfNeeded();
          await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-${width}-custom-retry-conditions.png`), fullPage: true });
        }
        const saved = await save(page, posts, w);
        assert.equal(saved.body.errorMode, "custom");
        assert.equal(saved.body.passErrors, false);
        assert.equal(saved.body.retryPolicy.maxRetries, 5);
        assert.equal(saved.body.retryPolicy.maxElapsedMs, 9000);
        const r = saved.body.retryPolicy.rules[0];
        assert.equal(r.name, "user-defined busy rule");
        assert.deepEqual(r.statuses, [429, 503]);
        assert.deepEqual(r.codes, ["1302", "busy_now"]);
        assert.equal(r.contentMatch, "regex");
        assert.equal(r.retries, 4);
        assert.equal(r.delayMs, 250);
        assert.equal(r.maxDelayMs, 5000);
        assert.equal(r.multiplier, 3);
        assert.equal(r.jitter, 0.1);
        assert.equal(r.retryAfter, false);
        assert.equal(r.exhausted, "pass");
        assert.deepEqual(r.response, { status: 503, type: "retry_exhausted", message: "{provider}: {message} after {attempt} attempts" });
        await page.locator(".editor").waitFor({ state: "detached" });
        await page.locator(".row.provider", { hasText: "Local Aggregator" }).click();
        await readyPolicy(page);
        assert.equal(await adv(page).evaluate((d) => d.open), true);
        assert.equal(await retryInput(page.locator(".retry-rule").first(), "delayMs").inputValue(), "250");
        assert.deepEqual(errors, []);
      });
      test(`${engine} ${lang} ${width}: editing a saved custom rule and canceling writes nothing`, async (t) => {
        const { page, errors, posts, w } = await open(t, "Configured Relay");
        const policy = await readyPolicy(page);
        assert.equal(await adv(page).evaluate((d) => d.open), true, "custom mode opens Advanced");
        await retryInput(policy.locator(".retry-rule").first(), "name").fill("unsaved change");
        await page.locator(".editor .bar").getByRole("button", { name: w.Cancel, exact: true }).click();
        await page.locator("dialog.action-confirm[open] button").last().click();
        await page.locator(".editor").waitFor({ state: "detached" });
        assert.deepEqual(posts, []);
        await page.locator(".row.provider", { hasText: "Configured Relay" }).click();
        await readyPolicy(page);
        assert.equal(await retryInput(page.locator(".retry-rule").first(), "name").inputValue(), "First custom rule");
        assert.deepEqual(errors, []);
      });
      test(`${engine} ${lang} ${width}: continuing retries preserve dormant budgets and save only on Save`, async (t) => {
        const { page, errors, posts, w } = await open(t, "Configured Relay");
        const policy = await readyPolicy(page);
        const until = policy.locator("input[data-retry-field='untilCanceled']");
        assert.equal(await until.isChecked(), false);
        await until.check();
        assert.equal(await policy.locator("[data-retry-mode='bounded']").first().isVisible(), false);
        assert.equal(await policy.locator("[data-retry-mode='until']").first().isVisible(), true);
        for (const field of ["maxRetries", "maxElapsedMs"]) assert.equal(await retryInput(policy, field).isDisabled(), true);
        assert.equal(await retryInput(policy.locator(".retry-rule").first(), "retries").isDisabled(), true);
        assert.equal(await retryInput(policy.locator(".retry-rule").first(), "delayMs").isDisabled(), false);
        assert.deepEqual(posts, [], "checking the box changes only the draft");
        const saved = await save(page, posts, w);
        assert.equal(saved.body.retryPolicy.untilCanceled, true);
        assert.equal(saved.body.retryPolicy.maxRetries, 6);
        assert.equal(saved.body.retryPolicy.maxElapsedMs, 120000);
        assert.equal(saved.body.retryPolicy.rules[0].retries, 2);
        await page.locator(".editor").waitFor({ state: "detached" });
        await page.locator(".row.provider", { hasText: "Configured Relay" }).click();
        await readyPolicy(page);
        assert.equal(await until.isChecked(), true);
        await until.uncheck();
        assert.equal(await retryInput(policy, "maxRetries").isDisabled(), false);
        const bounded = await save(page, posts, w);
        assert.equal(bounded.body.retryPolicy.untilCanceled, false);
        assert.equal(bounded.body.retryPolicy.maxRetries, 6);
        assert.deepEqual(errors, []);
      });
      test(`${engine} ${lang} ${width}: continuing retry rejects an enabled zero-delay rule but preserves disabled rules`, async (t) => {
        const { page, errors, posts, w } = await open(t, "Configured Relay");
        const policy = await readyPolicy(page), first = policy.locator(".retry-rule").first();
        await policy.locator("input[data-retry-field='untilCanceled']").check();
        const delay = retryInput(first, "delayMs");
        await delay.fill("0");
        await page.locator(".editor .bar").getByRole("button", { name: w.Save, exact: true }).click();
        assert.equal(posts.length, 0, "enabled zero-delay retries never reach the save API");
        assert.equal(await delay.getAttribute("aria-invalid"), "true");
        await first.locator("input[data-retry-field='enabled']").uncheck();
        const saved = await save(page, posts, w);
        assert.equal(saved.body.retryPolicy.untilCanceled, true);
        assert.equal(saved.body.retryPolicy.rules[0].enabled, false);
        assert.equal(saved.body.retryPolicy.rules[0].delayMs, 0);
        assert.deepEqual(errors, []);
      });
      test(`${engine} ${lang} ${width}: canceling continuing retries leaves the saved policy unchanged`, async (t) => {
        const { page, errors, posts, w } = await open(t, "Configured Relay");
        const policy = await readyPolicy(page);
        await policy.locator("input[data-retry-field='untilCanceled']").check();
        await page.locator(".editor .bar").getByRole("button", { name: w.Cancel, exact: true }).click();
        await page.locator("dialog.action-confirm[open] button").last().click();
        await page.locator(".editor").waitFor({ state: "detached" });
        assert.deepEqual(posts, []);
        await page.locator(".row.provider", { hasText: "Configured Relay" }).click();
        await readyPolicy(page);
        assert.equal(await policy.locator("input[data-retry-field='untilCanceled']").isChecked(), false);
        assert.deepEqual(errors, []);
      });
      test(`${engine} ${lang} ${width}: rules can be disabled, reordered, added and removed`, async (t) => {
        const { page, errors, posts, w } = await open(t, "Configured Relay");
        const policy = await readyPolicy(page);
        let second = policy.locator(".retry-rule").nth(1);
        await second.locator(".retry-rule-title").click();
        assert.equal(await second.evaluate((d) => d.open), true);
        await second.locator("input[data-retry-field='enabled']").uncheck();
        await second.getByRole("button", { name: w["Move retry rule up"], exact: true }).click();
        assert.equal(await retryInput(policy.locator(".retry-rule").first(), "name").inputValue(), "Second custom rule");
        assert.equal(await policy.locator(".retry-rule").first().locator("input[data-retry-field='enabled']").isChecked(), false);
        await policy.getByRole("button", { name: w["Add retry rule"], exact: true }).click();
        await retryInput(policy.locator(".retry-rule").last(), "name").fill("added by user");
        assert.equal(await policy.locator(".retry-rule").count(), 3);
        while (await policy.locator(".retry-rule").count()) {
          await policy.locator(".retry-rule").last().getByRole("button", { name: w["Remove retry rule"], exact: true }).click();
        }
        assert.equal(await policy.locator(".retry-empty").innerText(), w["No rules yet. Unmatched errors use the choice above."]);
        const saved = await save(page, posts, w);
        assert.deepEqual(saved.body.retryPolicy.rules, []);
        assert.equal(saved.body.errorMode, "custom");
        assert.deepEqual(errors, []);
      });
      test(`${engine} ${lang} ${width}: invalid numbers block Save, and switching modes preserves saved rules`, async (t) => {
        const { page, errors, posts, w } = await open(t, "Configured Relay");
        const policy = await readyPolicy(page), first = policy.locator(".retry-rule").first();
        const retries = retryInput(first, "retries");
        await retries.fill("21");
        await page.locator(".editor .bar").getByRole("button", { name: w.Save, exact: true }).click();
        assert.equal(posts.length, 0, "invalid settings never reach the save API");
        assert.equal(await retries.getAttribute("aria-invalid"), "true");
        await retries.fill("2");
        await choose(page, w, "Pass through");
        assert.equal(await policy.isVisible(), false);
        await choose(page, w, "Custom strategy");
        await readyPolicy(page);
        assert.equal(await retryInput(policy.locator(".retry-rule").first(), "name").inputValue(), "First custom rule");
        await choose(page, w, "magpie handles");
        const saved = await save(page, posts, w);
        assert.equal(saved.body.errorMode, "");
        assert.equal(saved.body.passErrors, false);
        assert.equal(saved.body.retryPolicy.rules.length, 2, "dormant rules remain saved");
        assert.deepEqual(errors, []);
      });

      test(`${engine} ${lang} ${width}: a preset of a key has it, a sign-in's has none and sends none`, async (t) => {
        {
          const { page, errors, posts, w } = await open(t, "OpenAI");
          await unfold(page);
          await pick(page).waitFor(); // passerrors.js draws it once loaded
          assert.equal(await pick(page).count(), 1);
          const saved = await save(page, posts, w);
          assert.equal(saved.action, "save");
          assert.equal(saved.body.passErrors, false, `a preset's Save keeps it as it was: ${JSON.stringify(saved.body)}`);
          assert.deepEqual(errors, []);
        }
        const { page, errors, w } = await open(t, "Codex");
        await unfold(page);
        assert.equal(await pick(page).count(), 0);
        assert.deepEqual(errors, []);
      });
    }
  }
}
