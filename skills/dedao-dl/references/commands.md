# dedao-dl 全命令参考

由 `dedao-dl <command> -h` 的真实输出整理。全局 flag：`--json`（以 JSON 输出结果）；所有子命令支持 `-h/--help`。位置参数规则以源码为准：`dl` 1-2 个参数，`su` 恰好 1 个，`free` 0-1 个。

## login — 登录得到 PC 端

```text
用法: dedao-dl login [flags]
  -c, --cookie string   cookie from https://www.dedao.cn
  -q, --qrcode          扫码登录 https://www.dedao.cn
```

示例：`dedao-dl login -q`、`dedao-dl login -c "<cookie>"`

## who / user / users / su — 账号

```text
dedao-dl who            当前登录用户
dedao-dl user           用户信息（默认摘要字段；--json 看完整字段 avatar/vip_user 等）
dedao-dl users          登录过的用户列表
dedao-dl su <uid>       切换账号（位置参数恰好 1 个，切换后自动执行 who）
```

## search — 搜索

```text
用法: dedao-dl search [flags]
  -q, --query string   搜索关键词
  -t, --type int       搜索类型，默认 0
```

示例：`dedao-dl search --query "基层中国的运行逻辑" --type 0`

结果字段：后续命令用的 enid 在 `list[].list[].extra.enid`；`id/goods_id` 是数字标识，优先用 `extra.enid`。

## course / odob / ebook / ace — 书架与列表

四个命令的 flags 结构一致：

```text
  -g, --group-id int   分组ID，显示指定分组内的内容
  -i, --id int         详情 ID（ace=锦囊、course=课程、odob=听书、ebook=电子书）
  -l, --limit int      每页数量（与 --page 一起使用）
  -p, --page int       页码（与 --limit 一起使用）
      --order string   course: study(默认)|buy；odob/ebook: 仅 study（默认）
```

- `--page` 与 `--limit` 必须同时传；都不传则自动拉全量
- 传了分页时不展开分组，仅返回当前页原始列表

示例：`dedao-dl course`、`dedao-dl course -i 12345`、`dedao-dl ebook --group-id 12345 --page 1 --limit 20`

## ebook notes — 电子书笔记列表

```text
用法: dedao-dl ebook notes [flags]
  -i, --id int   电子书ID
```

示例：`dedao-dl ebook notes -i 12456`

## article — 文章详情 / 列表

```text
用法: dedao-dl article [flags]
  -a, --aid int              文章id
  -c, --classEnID string     课程enid
  -e, --articleEnID string   文章enid
  -i, --id int               课程id
```

组合：`--id` 或 `--classEnID` 列文章列表；再配 `--aid` 看单篇正文（Markdown 输出）；只有文章 enid 时直接 `--articleEnID`。

示例：`dedao-dl article --i 12345`、`dedao-dl article --i 12345 --a 67890`、`dedao-dl article --e yyyyy`

## dl — 下载已购课程

```text
用法: dedao-dl dl <courseID|courseEnid> [articleID]   （位置参数 1-2 个）
  -t, --downloadType int   1:mp3（默认） 2:PDF文档 3:markdown文档
  -m, --merge              合并课程章节文稿（仅 markdown）
  -c, --comment            下载课程热门留言（仅 markdown）
  -o, --order              文件名前缀加序号（00x.）
```

enid 即**课程**详情链接的 `id` 参数，如 `https://www.dedao.cn/course/detail?id=ZWyMAOLnR4xJ1vqse8X65QaE8YG29k`。
`/course/article?id=<文章enid>` 里的 enid 是**文章** enid，不能直接传给 `dl`（会报 `104000 服务异常`），需先取所属课程的 `class_enid` 与 `article_info.id`。

`articleID`（第 2 个位置参数）是**课程文章列表里的数字 id**（如 `115529`），不是 enid，也不是 `dd_article_id` 雪花值；用 `dedao-dl --json article -c <课程enid>` 列出。传错不会退化成整课程下载（过滤条件会命中 0 篇）。

示例：`dedao-dl dl 123 -t 1 -m`、`dedao-dl dl ZWy... -t 3 -m -c`、`dedao-dl dl ZWy... -t 1 67890`（只下载单篇）

## dlo — 下载每天听本书

```text
用法: dedao-dl dlo <odobID|topic_id_str>
  -t, --downloadType int   1:mp3（默认） 2:PDF文档 3:markdown文档
```

建议优先用音频详情链接的 `id`（topic_id_str）：`https://www.dedao.cn/audioBook/detail?id=ZV1po7jlgBdObqZXy0GNR4wLzxya5v`

示例：`dedao-dl dlo ZV1po7jlgBdObqZXy0GNR4wLzxya5v -t 1`

## dle — 下载电子书

```text
用法: dedao-dl dle <ebookID|ebookEnid>
  -t, --downloadType int   1:html（默认） 2:PDF文档 3:epub 4:markdown笔记
```

enid 即阅读链接的 `id` 参数：`https://www.dedao.cn/ebook/reader?id=N5lDqb9b47...`

示例：`dedao-dl dle 123 -t 1`、`dedao-dl dle N5lDqb9b47... -t 3`

## ima — 发送文稿到 ima 知识库/笔记

```text
dedao-dl ima ls                列出有权添加内容的知识库
dedao-dl ima history           本地发送记录（时间倒序；--json 输出 JSON）

dedao-dl ima send [flags]
      --kb string            目标知识库名称或 ID（与 --note 二选一）
      --note                 发送为 ima 笔记
      --note-folder string   归档笔记本名称或 ID（--note 时生效，不存在时自动创建）
      --allow-duplicate      知识库有同名文件时追加时间戳保留副本
      --resend               忽略本地发送记录，强制重发
  -e, --articleEnID string   文章enid（单篇发送）
  -t, --aType int            文稿类型：1-课程文稿 2-听书文稿（单篇发送时生效，默认 1）
  -c, --classEnID string     课程enid（整课批量发送）
```

范围二选一：`-e <文章enid>`（单篇，配 `-t` 指定类型）或 `-c <课程enid>`（整课批量）。

示例：

```bash
dedao-dl ima ls
dedao-dl ima send --kb 得到知识库 -e <文章enid> -t 2
dedao-dl ima send --kb <kbID> -c <课程enid>
dedao-dl ima send --note --note-folder 得到课程文稿 -e <文章enid>
dedao-dl ima history
```

要点：

- 凭证优先级：config.json（Web UI 用户中心「ima 设置」）→ 环境变量 `IMA_OPENAPI_CLIENTID`/`IMA_OPENAPI_APIKEY` → `~/.config/ima/{client_id,api_key}`；未配置时命令报错并给出指引
- 发送成功的文稿写本地记录（BadgerDB，`ima history` 查看），重复发送自动跳过——批量中断后重跑只补未发送篇目；`--resend` 强制重发；`clean cache` 会清掉记录
- 去重按「目标类型+目的地」隔离：发过笔记不拦截再发知识库，发到不同笔记本互不拦截
- 知识库不支持接口创建，需先在 ima 客户端建好；`--kb` 可传名称（自动搜索匹配，命中多个时列出让用户用 ID 指定）或 `ima_kb_` 前缀 ID；笔记本可按名称自动创建
- 整课批量发知识库的文件名带序号前缀（`00x.`）保持课程顺序；Web UI 入口：文稿详情页 / 课程文章列表页「发送到 ima」按钮
- 常见错误：`20004` 凭证鉴权失败（检查凭证）、`110021` 频控（工具已内置逐篇 500ms 间隔，稍后重试）、`210009` 单篇笔记超大小限制、`220004` 知识库 ID 无效（用 `ima ls` 取真实 ID）

## free — 免费专区

```text
用法: dedao-dl free [enid]   （位置参数 0-1 个）
不带参数 = 免费课程列表；带 enid = 该课程详情
```

## cat — 课程分类

```text
dedao-dl cat    课程分类标签及数量统计
```

## topic — 推荐话题

```text
用法: dedao-dl topic [flags]
  -i, --id string   话题id（不带 = 话题列表；带 = 该话题前 40 条精选内容）
```

## channel — 学习圈

```text
dedao-dl channel info --id <channelID>        学习圈信息
dedao-dl channel homepage --id <channelID>    首页分类
dedao-dl channel vip --id <channelID>         VIP/权限信息
```

## recent — 最近学习

```text
用法: dedao-dl recent [flags]
      --filter-product-type   是否按 product_type 过滤（默认 true）
      --max-id int            分页游标，默认 0
      --page-size int         每页数量，默认 20
      --product-type string   产品类型过滤（如 66=电子书；默认不过滤）
      --uid-hazy string       用户 uid_hazy（默认自动读当前登录用户）
```

示例：`dedao-dl recent --page-size 50 --product-type 66`

## vip-ebook / vip-odob — VIP 信息

```text
dedao-dl vip-ebook    电子书 VIP（配额、是否会员/过期等；--json 看完整字段）
dedao-dl vip-odob     每天听本书 VIP（卡片名称/价格/订阅状态等）
```

## clean — 清理目录

```text
dedao-dl clean output   清理 output 目录
dedao-dl clean cache    清理 .cache 目录
```

## web — Web UI 与 API

```text
用法: dedao-dl web [flags]
      --host string   监听地址（默认 127.0.0.1）
      --open          启动后自动打开浏览器（默认 true；脚本环境用 --open=false）
      --port int      监听端口（默认 17878）
```

## completion / help

cobra 自动生成：`dedao-dl completion [bash|zsh|fish|powershell]`、`dedao-dl help [command]`。
