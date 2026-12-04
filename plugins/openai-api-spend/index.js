import { execFile as execFileCallback } from "node:child_process"
import { homedir } from "node:os"
import { join } from "node:path"
import { promisify } from "node:util"

const ID = "openai-api-spend"
const LABEL = "OpenAI API 已花费"
const ENDPOINT = "https://api.openai.com/v1/organization/costs"
const DASHBOARD = "https://platform.openai.com/settings/organization/analytics/usage"
const TTL = 5 * 60 * 1000

export function utcMonth(now) {
  return Math.floor(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), 1) / 1000)
}

export async function monthSpend(fetcher, token, now, signal) {
  const query = new URL(ENDPOINT)
  query.searchParams.set("start_time", String(utcMonth(now)))
  query.searchParams.set("end_time", String(Math.floor(now.getTime() / 1000) + 1))
  query.searchParams.set("bucket_width", "1d")
  query.searchParams.set("limit", "32")
  const seen = new Set()
  let total = 0
  for (let count = 0; count < 32; count++) {
    const response = await fetcher(query.href, {
      method: "GET", redirect: "error", signal,
      headers: { Authorization: "Bearer " + token, Accept: "application/json" },
    })
    if (response.status === 401 || response.status === 403)
      throw new Error("查询权限不足，请检查本机组织 Admin Key。")
    if (!response.ok) throw new Error("OpenAI 花费查询失败（HTTP " + response.status + "）。")
    const page = await response.json()
    if (!Array.isArray(page?.data) || typeof page.has_more !== "boolean")
      throw new Error("OpenAI 返回了无法识别的花费数据。")
    for (const bucket of page.data) {
      if (!Array.isArray(bucket?.results)) throw new Error("花费明细不完整。")
      for (const result of bucket.results) {
        const amount = result?.amount
        if (amount?.currency?.toLowerCase() !== "usd" || typeof amount.value !== "number" || !Number.isFinite(amount.value))
          throw new Error("花费明细包含无效金额或非 USD 币种。")
        total += amount.value
      }
    }
    if (!page.has_more) return total
    const cursor = page.next_page
    if (typeof cursor !== "string" || !cursor || seen.has(cursor))
      throw new Error("花费分页未完成。")
    seen.add(cursor)
    query.searchParams.set("page", cursor)
  }
  throw new Error("花费分页未完成。")
}

const execFile = promisify(execFileCallback)
async function readLocalKey() {
  const env = process.env.MAGPIE_OPENAI_COST_ADMIN_KEY?.trim()
  if (env) return env
  if (process.platform !== "win32") return ""
  const file = join(homedir(), ".config", "magpie-openai-spend", "admin-key.dpapi")
  const { readFile } = await import("node:fs/promises")
  const encoded = await readFile(file, "utf8").then(s => s.trim(), () => "")
  if (!/^[0-9a-f]{20,8192}$/i.test(encoded)) return ""
  const executable = join(process.env.SystemRoot || "C:\\Windows", "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
  // Encrypted hex only in the subprocess environment; never put the key
  // itself in argv or Magpie's plugin authentication/sync files.
  const { stdout } = await execFile(executable, [
    "-NoLogo", "-NoProfile", "-NonInteractive", "-Command",
    "$ErrorActionPreference='Stop'; $s=ConvertTo-SecureString $env:MAGPIE_COST_ENCRYPTED; (New-Object System.Net.NetworkCredential('', $s)).Password",
  ], { windowsHide: true, timeout: 3500, maxBuffer: 8192, env: { ...process.env, MAGPIE_COST_ENCRYPTED: encoded } })
  return stdout.trim()
}

const usd = new Intl.NumberFormat("en-US", { style: "currency", currency: "USD", minimumFractionDigits: 2, maximumFractionDigits: 4 })
const stamp = date => date.toISOString().slice(0, 16).replace("T", " ") + " UTC"
const actions = [{ id: "refresh", label: "立即查花费" }, { id: "dashboard", label: "打开官方用量" }]

export function makePlugin({ fetcher = (...args) => fetch(...args), keyReader = readLocalKey, clock = () => new Date() } = {}) {
  let last = null
  let pending = null
  function period(now) { return new Date(utcMonth(now) * 1000).toISOString().slice(0, 10) }
  async function read(force, outerSignal) {
    const now = clock()
    const month = period(now)
    if (!force && last?.month === month && now.getTime() - last.at.getTime() < TTL) return last
    if (pending) return pending
    pending = (async () => {
      let key
      try { key = await keyReader() } catch { throw new Error("读取本机密钥失败，请重新保存。") }
      if (!/^sk-admin-[A-Za-z0-9_-]+$/.test(key ?? "")) throw new Error("请先在本机配置 OpenAI 组织 Admin Key。")
      const timeout = AbortSignal.timeout(9000)
      const signal = outerSignal ? AbortSignal.any([outerSignal, timeout]) : timeout
      let value
      try { value = await monthSpend(fetcher, key, now, signal) } catch (error) {
        if (/^(查询权限|OpenAI 花费查询|OpenAI 返回|花费)/.test(error?.message ?? "")) throw error
        throw new Error("连不到 OpenAI 花费接口，请检查代理或网络。")
      }
      return last = { month, at: now, value }
    })()
    try { return await pending } finally { pending = null }
  }

  function card(display) {
    return { windows: [{ name: "本月 API 已花费", display, aside: true }], actions }
  }
  return {
    config: async cfg => {
      ;(cfg.provider ??= {})[ID] = { name: LABEL, models: {} }
    },
    auth: {
      provider: ID,
      single: true,
      methods: [{
        type: "api", label: "启用只读卡片", keyless: true,
        authorize: async () => ({ type: "success", key: "local-read-only-card" }),
      }],
      usage: async (_auth, _info, options) => {
        try {
          const v = await read(false, options?.signal)
          return card(usd.format(v.value) + " · " + v.month + " 至 " + stamp(v.at))
        } catch (error) {
          const message = error.message
          if (last?.month === period(clock()))
            return card(usd.format(last.value) + " · 上次成功 " + stamp(last.at) + "；" + message)
          return card(message)
        }
      },
      action: async (_auth, _info, { id, signal }) => {
        if (id === "dashboard") return { url: DASHBOARD }
        if (id !== "refresh") throw new Error("未知操作")
        const v = await read(true, signal)
        return { message: "本月 API 已花费 " + usd.format(v.value) + " · " + stamp(v.at) }
      },
    },
  }
}

export default { server: async () => makePlugin() }
