import { ExternalLink, Loader2, RefreshCcw, Save, ShieldCheck } from "lucide-react"
import { useEffect, useState } from "react"
import { api, type ImaKnowledgeBase, type ImaStatusResponse } from "@/api"
import { Button } from "@/components/ui/Button"
import { Card } from "@/components/ui/Card"
import { cn } from "@/lib/cn"

function sourceLabel(source: string) {
  switch (source) {
    case "config":
      return "本页设置"
    case "env":
      return "环境变量"
    case "file":
      return "~/.config/ima"
    default:
      return "未配置"
  }
}

export function ImaSettingsCard() {
  const [status, setStatus] = useState<ImaStatusResponse | null>(null)
  const [loading, setLoading] = useState(true)
  const [clientId, setClientId] = useState("")
  const [apiKey, setApiKey] = useState("")
  const [saving, setSaving] = useState(false)
  const [message, setMessage] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [knowledgeBases, setKnowledgeBases] = useState<ImaKnowledgeBase[] | null>(null)
  const [knowledgeBasesLoading, setKnowledgeBasesLoading] = useState(false)

  const loadStatus = async () => {
    setLoading(true)
    setError(null)
    try {
      const next = await api.ima.status()
      setStatus(next)
    } catch (err) {
      setError(err instanceof Error ? err.message : "ima 设置加载失败")
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    void loadStatus()
  }, [])

  const handleSave = () => {
    if (saving) {
      return
    }
    const trimmedClientID = clientId.trim()
    const trimmedAPIKey = apiKey.trim()
    if ((trimmedClientID === "") !== (trimmedAPIKey === "")) {
      setError("Client ID 和 API Key 需要一起填写或一起清空")
      return
    }

    setSaving(true)
    setError(null)
    setMessage(null)
    api.ima
      .saveSettings({ clientId: trimmedClientID, apiKey: trimmedAPIKey })
      .then((next) => {
        setStatus(next)
        setClientId("")
        setApiKey("")
        setMessage(next.configured ? "已保存，可以发送文稿到 ima 了。" : "已清空 ima 凭证。")
        setKnowledgeBases(null)
      })
      .catch((err) => {
        setError(err instanceof Error ? err.message : "保存失败")
      })
      .finally(() => {
        setSaving(false)
      })
  }

  const handleVerify = () => {
    if (knowledgeBasesLoading) {
      return
    }
    setKnowledgeBasesLoading(true)
    setError(null)
    api.ima
      .knowledgeBases()
      .then((list) => {
        setKnowledgeBases(list)
      })
      .catch((err) => {
        setKnowledgeBases(null)
        setError(err instanceof Error ? err.message : "知识库列表获取失败")
      })
      .finally(() => {
        setKnowledgeBasesLoading(false)
      })
  }

  return (
    <section>
      <div className="flex items-center justify-between gap-4 border-b border-border pb-3">
        <div className="flex min-w-0 items-center gap-3">
          <span aria-hidden="true" className="h-4 w-[3px] shrink-0 bg-accent" />
          <h2 className="shrink-0 text-xl font-semibold tracking-wide text-text-primary">ima 设置</h2>
        </div>
        <a
          className="inline-flex items-center gap-1 font-mono text-[11px] tracking-[0.12em] text-text-muted underline underline-offset-4 transition hover:text-accent"
          href="https://ima.qq.com/agent-interface"
          rel="noreferrer"
          target="_blank"
        >
          获取凭证
          <ExternalLink className="size-icon-sm" />
        </a>
      </div>

      <div className="pt-6">
        <Card className="p-6">
          {loading ? (
            <div className="flex items-center gap-2 py-2 text-sm text-text-muted">
              <Loader2 className="size-icon-md animate-spin" />
              正在读取 ima 设置...
            </div>
          ) : (
            <div className="space-y-5">
              <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-sm">
                <span
                  className={cn(
                    "inline-flex items-center gap-1.5",
                    status?.configured ? "text-accent" : "text-text-muted",
                  )}
                >
                  <ShieldCheck className="size-icon-md" />
                  {status?.configured ? "已配置" : "未配置"}
                </span>
                {status?.configured ? (
                  <>
                    <span className="font-mono text-xs text-text-muted">Client ID：{status.clientId || "****"}</span>
                    <span className="font-mono text-xs text-text-muted">来源：{sourceLabel(status.source)}</span>
                  </>
                ) : null}
                <Button
                  className="ml-auto h-8 px-3 text-xs"
                  onClick={() => void loadStatus()}
                  variant="ghost"
                >
                  <RefreshCcw className="mr-1.5 size-icon-sm" />
                  刷新
                </Button>
              </div>

              <div className="grid gap-4 md:grid-cols-2">
                <label className="block space-y-1.5">
                  <span className="font-mono text-xs tracking-[0.12em] text-text-muted">Client ID</span>
                  <input
                    autoComplete="off"
                    className="w-full rounded-md border border-border bg-surface-soft px-3 py-2.5 text-sm text-text-primary placeholder:text-text-muted/60 focus:outline-none focus:ring-2 focus:ring-ring/30"
                    onChange={(event) => setClientId(event.target.value)}
                    placeholder={status?.configured ? "留空则保持现有凭证不变" : "ima 开放接口 Client ID"}
                    value={clientId}
                  />
                </label>
                <label className="block space-y-1.5">
                  <span className="font-mono text-xs tracking-[0.12em] text-text-muted">API Key</span>
                  <input
                    autoComplete="new-password"
                    className="w-full rounded-md border border-border bg-surface-soft px-3 py-2.5 text-sm text-text-primary placeholder:text-text-muted/60 focus:outline-none focus:ring-2 focus:ring-ring/30"
                    onChange={(event) => setApiKey(event.target.value)}
                    placeholder={status?.configured ? "留空则保持现有凭证不变" : "ima 开放接口 API Key"}
                    type="password"
                    value={apiKey}
                  />
                </label>
              </div>

              <div className="flex flex-wrap items-center gap-3">
                <Button className="h-9 px-4 text-xs" disabled={saving} onClick={handleSave}>
                  {saving ? <Loader2 className="mr-2 size-icon-sm animate-spin" /> : <Save className="mr-2 size-icon-sm" />}
                  {saving ? "保存中..." : "保存设置"}
                </Button>
                <Button
                  className="h-9 px-4 text-xs"
                  disabled={!status?.configured || knowledgeBasesLoading}
                  onClick={handleVerify}
                  variant="outline"
                >
                  {knowledgeBasesLoading ? (
                    <Loader2 className="mr-2 size-icon-sm animate-spin" />
                  ) : null}
                  验证并获取知识库列表
                </Button>
                <p className="text-xs text-text-muted">
                  凭证保存在 config.json，发送目标需是已在 ima 客户端创建好的知识库。
                </p>
              </div>

              {knowledgeBases !== null ? (
                knowledgeBases.length === 0 ? (
                  <p className="text-sm text-text-muted">当前账号没有可添加内容的知识库，请先在 ima 客户端创建。</p>
                ) : (
                  <p className="text-sm leading-6 text-text-secondary">
                    可用知识库（{knowledgeBases.length}）：
                    {knowledgeBases.map((kb) => kb.name).join("、")}
                  </p>
                )
              ) : null}

              {message ? <p className="text-sm text-accent">{message}</p> : null}
              {error ? (
                <p className="rounded-md border border-danger/40 bg-danger-soft px-3 py-2 text-sm text-danger">{error}</p>
              ) : null}
            </div>
          )}
        </Card>
      </div>
    </section>
  )
}
