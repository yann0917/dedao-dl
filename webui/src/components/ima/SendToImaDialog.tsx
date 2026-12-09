import { BookOpen, ExternalLink, Loader2, NotebookPen, Send, X } from "lucide-react"
import { useEffect, useState } from "react"
import { api, type DownloadSessionResponse, type ImaKnowledgeBase, type ImaNotebook, type ImaStatusResponse } from "@/api"
import { Button } from "@/components/ui/Button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/shadcn/dialog"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/shadcn/select"
import { cn } from "@/lib/cn"
import { useDownloadProgress } from "@/providers/DownloadProgressProvider"

export type SendToImaTarget =
  | { mode: "article"; aType: 1 | 2; enid: string; title: string }
  | { mode: "course"; enid: string; title: string }

type SendToImaDialogProps = {
  open: boolean
  target: SendToImaTarget | null
  onOpenChange: (open: boolean) => void
}

function SelectLabel({ children }: { children: string }) {
  return <span className="font-mono text-xs tracking-[0.12em] text-text-muted">{children}</span>
}

export function SendToImaDialog({ open, target, onOpenChange }: SendToImaDialogProps) {
  const { beginSession } = useDownloadProgress()
  const [status, setStatus] = useState<ImaStatusResponse | null>(null)
  const [statusLoading, setStatusLoading] = useState(false)
  const [knowledgeBases, setKnowledgeBases] = useState<ImaKnowledgeBase[]>([])
  const [knowledgeBasesLoading, setKnowledgeBasesLoading] = useState(false)
  const [knowledgeBasesError, setKnowledgeBasesError] = useState<string | null>(null)
  const [notebooks, setNotebooks] = useState<ImaNotebook[]>([])
  const [notebooksError, setNotebooksError] = useState<string | null>(null)
  // "none"-不放入笔记本 / "new"-新建 / 其余为笔记本 ID（Radix SelectItem 不允许空 value）
  const [notebookChoice, setNotebookChoice] = useState("none")
  const [newNotebookName, setNewNotebookName] = useState("")
  const [destination, setDestination] = useState<"kb" | "note">("note")
  const [selectedKB, setSelectedKB] = useState("")
  const [allowDuplicate, setAllowDuplicate] = useState(false)
  const [resend, setResend] = useState(false)
  const [sending, setSending] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    if (!open) {
      return
    }

    let cancelled = false
    setError(null)
    setStatus(null)
    setKnowledgeBases([])
    setKnowledgeBasesError(null)
    setNotebooks([])
    setNotebooksError(null)
    setNotebookChoice("none")
    setNewNotebookName("")
    setDestination("note")
    setSelectedKB("")
    setAllowDuplicate(false)
    setResend(false)

    const load = async () => {
      setStatusLoading(true)
      setKnowledgeBasesLoading(true)
      try {
        const nextStatus = await api.ima.status()
        if (!cancelled) {
          setStatus(nextStatus)
        }
        if (!nextStatus.configured) {
          return
        }

        // 知识库与笔记本并行加载，互不影响
        const [kbResult, nbResult] = await Promise.allSettled([api.ima.knowledgeBases(), api.ima.notebooks()])
        if (cancelled) {
          return
        }
        if (kbResult.status === "fulfilled") {
          setKnowledgeBases(kbResult.value)
          if (kbResult.value.length > 0) {
            setSelectedKB(kbResult.value[0].id)
          }
        } else {
          setKnowledgeBasesError(kbResult.reason instanceof Error ? kbResult.reason.message : "知识库列表加载失败")
        }
        if (nbResult.status === "fulfilled") {
          setNotebooks(nbResult.value)
        } else {
          setNotebooksError(nbResult.reason instanceof Error ? nbResult.reason.message : "笔记本列表加载失败")
        }
      } catch (err) {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : "ima 设置加载失败")
        }
      } finally {
        if (!cancelled) {
          setStatusLoading(false)
          setKnowledgeBasesLoading(false)
        }
      }
    }

    void load()
    return () => {
      cancelled = true
    }
  }, [open])

  if (!target) {
    return null
  }

  const handleSubmit = () => {
    if (!target || sending) {
      return
    }
    if (destination === "kb" && !selectedKB) {
      setError("请选择知识库")
      return
    }

    const selectedKBName = knowledgeBases.find((kb) => kb.id === selectedKB)?.name
    let notebookName: string | undefined
    if (destination === "note" && notebookChoice !== "none") {
      if (notebookChoice === "new") {
        notebookName = newNotebookName.trim()
        if (!notebookName) {
          setError("请填写笔记本名称")
          return
        }
      } else {
        notebookName = notebooks.find((nb) => nb.id === notebookChoice)?.name
      }
    }

    setSending(true)
    setError(null)

    const payload =
      target.mode === "article"
        ? {
            target: destination,
            knowledgeBaseId: destination === "kb" ? selectedKB : undefined,
            knowledgeBaseName: destination === "kb" ? selectedKBName : undefined,
            allowDuplicate: destination === "kb" ? allowDuplicate : undefined,
            resend,
            notebookName,
            aType: target.aType,
            enid: target.enid,
            title: target.title,
          }
        : {
            target: destination,
            knowledgeBaseId: destination === "kb" ? selectedKB : undefined,
            knowledgeBaseName: destination === "kb" ? selectedKBName : undefined,
            allowDuplicate: destination === "kb" ? allowDuplicate : undefined,
            resend,
            notebookName,
            courseEnid: target.enid,
            title: target.title,
          }

    api.ima
      .send(payload)
      .then((session: DownloadSessionResponse) => {
        beginSession(session)
        onOpenChange(false)
      })
      .catch((err) => {
        setError(err instanceof Error ? err.message : "发送失败")
      })
      .finally(() => {
        setSending(false)
      })
  }

  return (
    <Dialog
      onOpenChange={(next) => {
        if (!sending) {
          onOpenChange(next)
        }
      }}
      open={open}
    >
      <DialogContent className="max-w-xl rounded-lg border-border bg-surface-panel text-text-primary">
        <DialogHeader>
          <DialogTitle>发送到 ima</DialogTitle>
          <DialogDescription className="text-text-muted">
            「{target.title}」{target.mode === "course" ? " · 全部文稿" : ""}
          </DialogDescription>
        </DialogHeader>

        {statusLoading ? (
          <div className="flex items-center gap-2 py-6 text-sm text-text-muted">
            <Loader2 className="size-icon-md animate-spin" />
            正在加载...
          </div>
        ) : status && !status.configured ? (
          <p className="py-2 text-sm leading-7 text-text-secondary">
            还没有配置 ima 凭证，先到
            <a className="mx-1 text-accent underline underline-offset-4" href="/user">
              ima 设置
            </a>
            填写（
            <a
              className="inline-flex items-center gap-0.5 text-accent underline underline-offset-4"
              href="https://ima.qq.com/agent-interface"
              rel="noreferrer"
              target="_blank"
            >
              获取地址
              <ExternalLink className="size-icon-sm" />
            </a>
            ）。
          </p>
        ) : (
          <div className="space-y-5">
            <div className="grid grid-cols-2 gap-3">
              <button
                className={cn(
                  "flex items-center gap-2.5 rounded-lg border px-4 py-3 text-left text-sm font-medium transition",
                  destination === "note"
                    ? "border-accent bg-accent-soft text-text-primary"
                    : "border-border bg-surface-soft text-text-secondary hover:border-border-strong/60",
                )}
                onClick={() => setDestination("note")}
                type="button"
              >
                <NotebookPen className="size-icon-md" />
                笔记
              </button>
              <button
                className={cn(
                  "flex items-center gap-2.5 rounded-lg border px-4 py-3 text-left text-sm font-medium transition",
                  destination === "kb"
                    ? "border-accent bg-accent-soft text-text-primary"
                    : "border-border bg-surface-soft text-text-secondary hover:border-border-strong/60",
                )}
                onClick={() => setDestination("kb")}
                type="button"
              >
                <BookOpen className="size-icon-md" />
                知识库
              </button>
            </div>

            {destination === "note" ? (
              <div className="space-y-2">
                <SelectLabel>笔记本</SelectLabel>
                {notebooksError ? (
                  <p className="text-sm text-danger">{notebooksError}</p>
                ) : (
                  <>
                    <Select onValueChange={setNotebookChoice} value={notebookChoice}>
                      <SelectTrigger className="h-10 w-full rounded-md border-border bg-surface-soft text-text-primary">
                        <SelectValue placeholder="选择笔记本" />
                      </SelectTrigger>
                      <SelectContent className="rounded-md border-border bg-surface-panel text-text-primary">
                        <SelectItem value="none">不放入笔记本</SelectItem>
                        {notebooks.map((nb) => (
                          <SelectItem key={nb.id} value={nb.id}>
                            {nb.name}（{nb.noteNumber} 篇）
                          </SelectItem>
                        ))}
                        <SelectItem value="new">＋ 新建笔记本…</SelectItem>
                      </SelectContent>
                    </Select>
                    {notebookChoice === "new" ? (
                      <input
                        className="w-full rounded-md border border-border bg-surface-soft px-3 py-2.5 text-sm text-text-primary placeholder:text-text-muted/60 focus:outline-none focus:ring-2 focus:ring-ring/30"
                        onChange={(event) => setNewNotebookName(event.target.value)}
                        placeholder="输入笔记本名称"
                        value={newNotebookName}
                      />
                    ) : null}
                  </>
                )}
              </div>
            ) : (
              <div className="space-y-2">
                <SelectLabel>知识库</SelectLabel>
                {knowledgeBasesLoading ? (
                  <div className="flex items-center gap-2 py-2 text-sm text-text-muted">
                    <Loader2 className="size-icon-md animate-spin" />
                    正在加载...
                  </div>
                ) : knowledgeBasesError ? (
                  <p className="text-sm text-danger">{knowledgeBasesError}</p>
                ) : knowledgeBases.length === 0 ? (
                  <p className="text-sm text-text-muted">暂无可用知识库，请先在 ima 客户端创建。</p>
                ) : (
                  <Select onValueChange={setSelectedKB} value={selectedKB}>
                    <SelectTrigger className="h-10 w-full rounded-md border-border bg-surface-soft text-text-primary">
                      <SelectValue placeholder="选择知识库" />
                    </SelectTrigger>
                    <SelectContent className="rounded-md border-border bg-surface-panel text-text-primary">
                      {knowledgeBases.map((kb) => (
                        <SelectItem key={kb.id} value={kb.id}>
                          {kb.name}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                )}
                {knowledgeBases.length > 0 ? (
                  <label className="flex items-center gap-2 pt-1 text-sm text-text-secondary">
                    <input
                      checked={allowDuplicate}
                      className="size-4"
                      onChange={(event) => setAllowDuplicate(event.target.checked)}
                      style={{ accentColor: "hsl(var(--accent))" }}
                      type="checkbox"
                    />
                    同名时保留副本
                  </label>
                ) : null}
              </div>
            )}

            <label className="flex items-center gap-2 text-sm text-text-secondary">
              <input
                checked={resend}
                className="size-4"
                onChange={(event) => setResend(event.target.checked)}
                style={{ accentColor: "hsl(var(--accent))" }}
                type="checkbox"
              />
              重新发送已同步的文稿
            </label>

            {error ? (
              <p className="rounded-md border border-danger/40 bg-danger-soft px-3 py-2 text-sm text-danger">{error}</p>
            ) : null}
          </div>
        )}

        <DialogFooter>
          <Button disabled={sending} onClick={() => onOpenChange(false)} variant="outline">
            <X className="mr-1.5 size-icon-sm" />
            取消
          </Button>
          {status?.configured ? (
            <Button
              disabled={
                sending ||
                (destination === "kb" && (knowledgeBases.length === 0 || !selectedKB))
              }
              onClick={handleSubmit}
            >
              {sending ? (
                <Loader2 className="mr-2 size-icon-md animate-spin" />
              ) : (
                <Send className="mr-2 size-icon-md" />
              )}
              {sending ? "发送中..." : "发送"}
            </Button>
          ) : null}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
