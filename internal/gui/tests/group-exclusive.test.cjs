// Exclusive routing rules are saved as candidate allow-lists, not preferences.
// Verify the real editor in both engines, all languages, wide and narrow.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const members = ["a/gpt", "b/hy"];
const models = members.map((id) => ({ id, name: id, providerName: id[0], icon: "generic", context: 400000 }));
const keys = ["Edit", "Save", "Any token count", "Only these members", "Allow other members as fallbacks",
  "Only the listed members are tried; failures never open other group members."];

function serve(lang, posts) {
  let rules = [{ use: members[1], compact: true }, { use: members[0], tokens: 1 }];
  const groups = () => ({ models, pools: [], groups: [{ id: "g", name: "GPT and compaction", members, routing: "order", affinity: "off", ready: true,
    rules: structuredClone(rules), memberInfo: members.map((id) => ({ id, ready: true })) }] });
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname === "/api/groups") return json(groups());
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.get("wait")) return new Promise(() => {});
      return json({ mine: true, now: new Date().toISOString(), seq: 1, totals: { requests: 0, rerouted: 0, errors: 0 }, routes: [] });
    }
    if (url.pathname === "/api/gateway/history") return json({ cut: false, days: [], routes: [] });
    if (url.pathname === "/api/groups/savings") return json({});
    if (url.pathname.startsWith("/api/groups/") && route.request().method() === "POST") {
      const body = route.request().postDataJSON();
      posts.push({ path: url.pathname, body });
      if (url.pathname === "/api/groups/save") rules = structuredClone(body.rules);
      return json(groups());
    }
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true } });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh", "zh-TW", "ja", "de"]) for (const width of [1100, 420]) {
    test(`${engine} ${lang} ${width}: exclusive rules survive Save and reopen`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      const page = await (await browser.newContext({ viewport: { width, height: 900 }, reducedMotion: "reduce" })).newPage();
      t.after(async () => {
        if (process.env.ARTIFACT_DIR) {
          await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
          await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-${width}-exclusive-rules.png`), fullPage: true });
        }
        await browser.close();
      });
      page.setDefaultTimeout(10000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [], posts = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", serve(lang, posts));
      await page.goto("http://magpie.test/?view=groups");
      const card = page.locator(".rt-group", { hasText: "GPT and compaction" });
      await card.waitFor();
      const w = await page.evaluate(([l, ks]) => Object.fromEntries(ks.map((k) => [k, (I18N[l] || {})[k] || k])), [lang, keys]);
      if (lang !== "en") {
        const missing = await page.evaluate(([l, ks]) => ks.filter((k) => !(I18N[l] || {})[k]), [lang, keys]);
        assert.deepEqual(missing, []);
      }
      const ed = page.locator(".rt-gedit");
      const open = async () => { await card.getByRole("button", { name: w.Edit, exact: true }).click(); await ed.waitFor(); };
      const only = async (index, label) => {
        const menu = ed.locator(".rt-rule").nth(index).locator(".rt-rmore");
        await menu.scrollIntoViewIfNeeded();
        await menu.click();
        await page.locator(".row-menu .rm-item", { hasText: label }).click();
      };
      const save = async () => {
        await ed.getByRole("button", { name: w.Save, exact: true }).click();
        await ed.waitFor({ state: "detached" });
        return posts.filter((p) => p.path === "/api/groups/save").at(-1).body;
      };
      await open();
      assert.equal(await ed.locator(".rt-only").count(), 0, "old rules stay non-exclusive");
      await only(0, w["Only these members"]);
      await only(1, w["Only these members"]);
      assert.equal(await ed.locator(".rt-only").count(), 2);
      const anyTokens = async () => {
        await ed.locator(".rt-rule").nth(1).locator(".rt-addc").click();
        await page.locator(".proto-menu .pm-item", { hasText: w["Any token count"] }).click();
      };
      await anyTokens();
      const count = ed.locator(".rt-rule").nth(1).locator(".rt-cond.tk input");
      assert.equal(await count.inputValue(), "0", "the explicit catch-all is visible");
      await count.fill("");
      await ed.getByRole("button", { name: w.Save, exact: true }).click();
      assert.equal(await ed.isVisible(), true, "an emptied condition is not a catch-all");
      assert.deepEqual(posts, [], "invalid empty conditions never save");
      await anyTokens();
      assert.deepEqual(posts, [], "a menu action changes only the draft");
      const saved = await save();
      assert.deepEqual(saved.rules.map((r) => [r.use, r.only]), [[members[1], true], [members[0], true]]);
      assert.equal(saved.rules[0].compact, true);
      assert.deepEqual(saved.rules[1].where, [{ field: "tokens", op: "gte", value: "0" }]);
      await open();
      assert.equal(await ed.locator(".rt-only").count(), 2);
      await only(0, w["Allow other members as fallbacks"]);
      const relaxed = await save();
      assert.equal(relaxed.rules[0].only, false);
      assert.equal(relaxed.rules[1].only, true);
      assert.deepEqual(errors, []);
    });
  }
}
