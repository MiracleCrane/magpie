import test from "node:test"
import assert from "node:assert/strict"
import { makePlugin, monthSpend, utcMonth } from "./index.js"

const now = new Date("2026-12-12T07:30:00Z")
const key = "sk-admin-fake-fake"
function page(amounts, more = false, cursor = null) {
  return Response.json({
    data: amounts.map(value => ({ results: [{ amount: { value, currency: "usd" } }] })),
    has_more: more, next_page: cursor,
  })
}

test("sums all daily data including another page, without altering filters", async () => {
  const urls = []
  const amount = await monthSpend(async (url, init) => {
    const u = new URL(url)
    assert.equal(u.origin + u.pathname, "https://api.openai.com/v1/organization/costs")
    assert.equal(init.method, "GET")
    assert.equal(init.redirect, "error")
    assert.equal(init.headers.Authorization, "Bearer " + key)
    assert.equal(u.searchParams.get("bucket_width"), "1d")
    assert.equal(u.searchParams.get("limit"), "32")
    assert.equal(u.searchParams.get("start_time"), String(utcMonth(now)))
    assert.equal(u.searchParams.has("group_by"), false)
    urls.push(u)
    if (!u.searchParams.has("page")) return page(Array(8).fill(1), true, "page-2")
    assert.equal(u.searchParams.get("page"), "page-2")
    assert.equal(u.searchParams.get("end_time"), urls[0].searchParams.get("end_time"))
    return page([0.75, -0.25])
  }, key, now)
  assert.equal(amount, 8.5)
  assert.equal(urls.length, 2)
})
test("never reports a partial month on a broken cursor or failed page", async () => {
  await assert.rejects(monthSpend(async () => page([19], true, "repeat"), key, now), /分页/)
  let n = 0
  await assert.rejects(monthSpend(async () => n++ === 0 ? page([19], true, "second") : new Response("", { status: 429 }), key, now), /429/)
})
test("no models, no routing fields, and no secret in sign-in or display", async () => {
  const cfg = { provider: { codex: { models: { example: {} } } } }
  const plug = makePlugin({ clock: () => now, keyReader: async () => key, fetcher: async () => page([0.17]) })
  await plug.config(cfg)
  assert.deepEqual(cfg.provider.codex, { models: { example: {} } })
  assert.deepEqual(cfg.provider["openai-api-spend"].models, {})
  const auth = await plug.auth.methods[0].authorize()
  const card = await plug.auth.usage()
  assert.equal(auth.key, "local-read-only-card")
  assert.deepEqual(Object.keys(card.windows[0]).sort(), ["aside", "display", "name"])
  assert.equal(card.windows[0].aside, true)
  assert.match(card.windows[0].display, /\$0\.17/)
  assert.ok(!JSON.stringify(card).includes(key))
})
test("missing key is visible without network; stale is labelled and never carried into next month", async () => {
  let calls = 0, when = now
  const unconfigured = makePlugin({ keyReader: async () => "", fetcher: async () => { calls++; return page([]) } })
  assert.match((await unconfigured.auth.usage()).windows[0].display, /Admin Key/)
  assert.equal(calls, 0)
  const plug = makePlugin({
    clock: () => when, keyReader: async () => key,
    fetcher: async () => ++calls === 1 ? page([5.25]) : new Response("server body must not leak", { status: 500 }),
  })
  assert.match((await plug.auth.usage()).windows[0].display, /\$5\.25/)
  assert.match((await plug.auth.usage()).windows[0].display, /\$5\.25/)
  assert.equal(calls, 1)
  await assert.rejects(plug.auth.action(null, null, { id: "refresh" }), /500/)
  when = new Date("2026-12-12T07:36:00Z")
  const stale = (await plug.auth.usage()).windows[0].display
  assert.match(stale, /\$5\.25 .*上次成功/)
  assert.ok(!stale.includes("server body"))
  when = new Date("2027-01-01T00:00:01Z")
  assert.doesNotMatch((await plug.auth.usage()).windows[0].display, /\$5\.25/)
})
