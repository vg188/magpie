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

function serve(lang, posts, initial = {}) {
  let group = { id: "g", name: "GPT and compaction", members, routing: "order", affinity: "off",
    rules: [{ use: members[1], compact: true }, { use: members[0], tokens: 1 }], ...initial };
  const groups = () => ({ models, pools: [], groups: [{ ...structuredClone(group), ready: true, memberInfo: members.map((id) => ({ id, ready: true })) }] });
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
      if (url.pathname === "/api/groups/save") group = { ...group, ...structuredClone(body) };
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

// Rule mode is a group choice. It makes rules exclusive without rewriting
// their flags and exposes a separate, explicitly saved unmatched policy.
for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh", "zh-TW", "ja", "de"]) for (const width of [1100, 420]) {
    test(`${engine} ${lang} ${width}: rule mode keeps rule selection and unmatched policy separate`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      const page = await (await browser.newContext({ viewport: { width, height: 1100 }, reducedMotion: "reduce" })).newPage();
      t.after(() => browser.close());
      page.setDefaultTimeout(15000);
      const errors = [], posts = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", serve(lang, posts, { rules: [{ use: members[1], compact: true }] }));
      await page.goto("http://magpie.test/?view=groups");
      const card = page.locator(".rt-group", { hasText: "GPT and compaction" });
      await card.waitFor();
      const say = (key) => page.evaluate((key) => t(key), key);
      const ed = page.locator(".rt-gedit");
      // The click guard restores incidental programmatic scrolls. Reach the
      // editor's lower controls as a reader does, before opening their menus.
      const reach = async (loc) => {
        await loc.waitFor();
        await page.mouse.move(width / 2, 600);
        for (let i = 0; i < 30; i++) {
          const b = await loc.boundingBox();
          assert(b, "the requested control has a box");
          const [top, foot] = await page.evaluate(() => [
            document.querySelector("#view-groups").getBoundingClientRect().top,
            Math.min(innerHeight, document.querySelector("#view-groups .view-foot")?.getBoundingClientRect().top ?? innerHeight),
          ]);
          if (b.y >= top + 8 && b.y + b.height <= foot - 8) return loc;
          const element = await loc.elementHandle();
          await page.mouse.wheel(0, b.y < top + 8 ? -400 : 400);
          await page.waitForFunction(([e, y]) => Math.abs(e.getBoundingClientRect().y - y) >= 1, [element, b.y]);
        }
        assert.fail("the requested control did not scroll into view");
      };
      const open = async () => { await card.getByRole("button", { name: await say("Edit"), exact: true }).click(); await ed.waitFor(); };
      const save = async () => { await ed.getByRole("button", { name: await say("Save"), exact: true }).click(); await ed.waitFor({ state: "detached" }); return posts.filter((p) => p.path === "/api/groups/save").at(-1).body; };
      const openUnmatched = async () => {
        const button = await reach(ed.locator(".rt-unmatched button.proto"));
        await button.click();
        assert.equal(await button.getAttribute("aria-expanded"), "true");
        const box = await page.locator(".proto-menu").boundingBox();
        assert(box && box.x >= 0 && box.x + box.width <= width && box.y >= 0 && box.y + box.height <= 1100, "the unmatched menu fits the viewport");
      };
      await open();
      await (await reach(ed.getByRole("button", { name: await say("Rule mode"), exact: true }))).click();
      assert.equal(await ed.locator(".rt-only").count(), 1);
      const choice = ed.locator(".rt-unmatched button.proto");
      assert((await choice.textContent()).toLowerCase().includes("gpt"), "the unmatched choice is visible");
      assert((await ed.locator(".rt-gadv").textContent()).includes(await say("Rule mode never falls through to other group members.")) ||
        (await ed.textContent()).includes(await say("Rule mode never falls through to other group members.")));
      await (await reach(ed.locator(".rt-rmore"))).click();
      assert.equal(await page.locator(".row-menu .rm-item", { hasText: await say("Allow other members as fallbacks") }).count(), 0, "rule mode has no fallback toggle");
      await page.keyboard.press("Escape");
      await openUnmatched();
      await page.locator(".proto-menu .pm-item", { hasText: await say("Reject request") }).click();
      assert.equal(posts.filter((p) => p.path === "/api/groups/save").length, 0, "changing the choice only edits the draft");
      const bounds = await choice.boundingBox();
      assert(bounds && bounds.x >= 0 && bounds.x + bounds.width <= width + 1, "the unmatched picker fits the window");
      if (process.env.ARTIFACT_DIR) {
        await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
        await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-${width}-rule-mode-editor.png`), fullPage: true });
      }
      const rejected = await save();
      assert.equal(rejected.routing, "rules");
      assert.equal(rejected.pick, "");
      assert.equal(rejected.rules.length, 1, "no hidden catch-all rule is generated");
      assert.notEqual(rejected.rules[0].only, true, "the group mode does not mutate legacy rule flags");
      assert((await card.locator(".rt-unmatched-tag").textContent()).includes(await say("Reject request")));
      await open();
      assert((await ed.locator(".rt-unmatched button.proto").textContent()).includes(await say("Reject request")), "reject survives reopen");
      await openUnmatched();
      await page.locator(".proto-menu .pm-item", { hasText: "hy" }).click();
      const selected = await save();
      assert.equal(selected.pick, members[1]);
      await open();
      await (await reach(ed.getByRole("button", { name: await say("In order"), exact: true }))).click();
      assert.equal(await ed.locator(".rt-unmatched").isVisible(), false);
      assert.equal(await ed.locator(".rt-only").count(), 0, "legacy mode restores legacy rule semantics");
      const legacy = await save();
      assert.equal(legacy.routing, "order");
      assert.notEqual(legacy.rules[0].only, true);
      assert.deepEqual(errors, []);
    });
  }
}
