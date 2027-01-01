package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/yann0917/dedao-dl/utils"
)

// get_pages 跨进程保护台账。
//
// 令牌桶、随机延迟与反爬冷却期都是进程内状态：bat 批处理逐本启动新进程时全部归零，
// 而真正触发服务端风控的是持续不停的拉取——单请求节奏不变，连续约 75 分钟 / 900 次
// （5 本书）即被封号（issue #374）。台账把「滚动 1 小时窗口」「当日累计」和
// 「403/429 锁定期」持久化到磁盘，让批处理的下一条命令在发请求前就被拦下，
// 而不是继续消耗已被服务端标记的账号。
//
// 台账路径基于 cwd（与 config.json、页面缓存一致），同一目录下批处理共享同一份。
// 删掉该文件即可重置：默认保护用户账号，不阻止有意绕过的人。

const getPagesGuardFileName = "get_pages_guard.json"

// 锁定升级级别上限：cooldownTime × 2^(level-1)，默认 60s 时最长 32 分钟
const guardMaxBlockLevel = 6

// 每本电子书约需的 get_pages 请求数，用于提示语换算（count 2 单栏版式下 15 分钟/本）
const getPagesPerBook = 180

// 请求预算的校准依据（issue #374 实测）：单请求节奏不变的前提下，
// 连续拉取约 75 分钟 / 约 900 次（5 本书）即触发服务端风控。服务端的确切统计口径未知，
// 「滚动 1 小时窗口」建模的是"持续不停的机器节奏拉取"这一信号，日累计只做兜底。
// 两个默认值都刻意低于观测阈值：单本（约 180 次）完全不受影响。
var (
	// 滚动 1 小时窗口内允许的 get_pages 请求次数（约 1 本）；<=0 表示不限制
	hourlyGetPagesLimit = 200
	// 当日（本地日历日）get_pages 请求累计上限（约 3 本）；<=0 表示不限制
	dailyGetPagesLimit = 600

	// 台账路径，测试可替换
	getPagesGuardPath = defaultGetPagesGuardPath

	// 每个进程只完整提示一次保护原因，多章节连续失败时不刷屏
	guardWarnOnce sync.Once

	guardMu sync.Mutex
)

// guardHourlyWindow 滚动窗口宽度
const guardHourlyWindow = time.Hour

func defaultGetPagesGuardPath() string {
	return filepath.Join(filepath.Dir(utils.GetDefaultBadgerDBPath()), getPagesGuardFileName)
}

// SetGetPagesBudget 覆盖滚动小时窗口与当日请求预算。
// 参数语义：>0 覆盖对应项；0 不限量（连续批处理有封号风险）；-1 不修改保持默认
func SetGetPagesBudget(hourly, daily int) {
	if hourly >= 0 {
		hourlyGetPagesLimit = hourly
	}
	if daily >= 0 {
		dailyGetPagesLimit = daily
	}
}

// getPagesLedger 台账内容（JSON 持久化）
type getPagesLedger struct {
	Date         string    `json:"date"`          // Count 归属的日期（本地时区）
	Count        int       `json:"count"`         // 当日 get_pages 请求次数（含失败重试）
	Recent       []int64   `json:"recent"`        // 滚动 1 小时窗口内的请求时间戳（unix 秒）
	Level        int       `json:"level"`         // 锁定升级级别，请求成功后归零
	LastBlockAt  time.Time `json:"last_block_at"` // 最近一次 403/429 时间
	BlockedUntil time.Time `json:"blocked_until"` // 该时刻之前拒绝新的 get_pages
}

// guardEpisodeWindow 同一锁定事件的判定窗口：冷却时长的 2 倍内再次 403/429
// 视为同一事件的延续，不升级锁定级别（单章重试、同进程内的连续失败都落在窗口里）
func guardEpisodeWindow() time.Duration {
	return 2 * time.Duration(cooldownTime) * time.Second
}

// loadGetPagesLedger 读台账；文件缺失或损坏按空台账处理（保护机制自身不能让程序崩溃）
func loadGetPagesLedger() getPagesLedger {
	var g getPagesLedger
	data, err := os.ReadFile(getPagesGuardPath())
	if err != nil {
		return g
	}
	_ = json.Unmarshal(data, &g)
	return g
}

// saveGetPagesLedger 原子写台账：先写临时文件再 rename，避免并发读到半截 JSON
func saveGetPagesLedger(g getPagesLedger) error {
	path := getPagesGuardPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(g, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// resetLedgerDate 跨天时重置当日计数
func resetLedgerDate(g *getPagesLedger) {
	if g.Date != time.Now().Format("2006-01-02") {
		g.Date = time.Now().Format("2006-01-02")
		g.Count = 0
	}
}

// pruneRecent 清掉滚动窗口外的请求时间戳
func pruneRecent(g *getPagesLedger, now time.Time) {
	cutoff := now.Add(-guardHourlyWindow).Unix()
	kept := make([]int64, 0, len(g.Recent))
	for _, ts := range g.Recent {
		if ts > cutoff {
			kept = append(kept, ts)
		}
	}
	g.Recent = kept
}

// checkGetPagesGuard 发请求前的跨进程检查：滚动小时窗口或当日累计用尽、
// 处于 403 锁定期时拒绝。返回 GuardError（重试无法恢复），由 withRetry 快速终止，不再消耗账号
func checkGetPagesGuard() error {
	guardMu.Lock()
	defer guardMu.Unlock()

	now := time.Now()
	g := loadGetPagesLedger()
	resetLedgerDate(&g)
	pruneRecent(&g, now)

	if hourlyGetPagesLimit > 0 && len(g.Recent) >= hourlyGetPagesLimit {
		until := time.Unix(g.Recent[0], 0).Add(guardHourlyWindow)
		return &GuardError{Msg: fmt.Sprintf(
			"过去 1 小时 get_pages 请求已达上限 %d 次（约 %d 本电子书的量），持续不停的拉取是触发服务端风控的主要信号（见 dedao-dl issue #374），%s 后窗口腾出额度再继续",
			hourlyGetPagesLimit, hourlyGetPagesLimit/getPagesPerBook, until.Format("15:04:05"))}
	}

	if dailyGetPagesLimit > 0 && g.Count >= dailyGetPagesLimit {
		limitDesc := fmt.Sprintf("%d 次", dailyGetPagesLimit)
		if books := dailyGetPagesLimit / getPagesPerBook; books > 0 {
			limitDesc = fmt.Sprintf("%d 次（约 %d 本电子书）", dailyGetPagesLimit, books)
		}
		return &GuardError{Msg: fmt.Sprintf(
			"今日 get_pages 请求已达保护上限 %s，继续请求大概率触发服务端风控导致封号（见 dedao-dl issue #374）",
			limitDesc)}
	}

	if !g.BlockedUntil.IsZero() && now.Before(g.BlockedUntil) {
		return &GuardError{Msg: fmt.Sprintf(
			"账号处于风控保护锁定期（此前收到 403/429），%s 前拒绝请求，避免继续消耗已被标记的账号",
			g.BlockedUntil.Format("15:04:05"))}
	}
	return nil
}

// bumpGuardCount 记录一次 get_pages 请求（发请求前调用，失败重试同样计入预算）
func bumpGuardCount() {
	guardMu.Lock()
	defer guardMu.Unlock()

	g := loadGetPagesLedger()
	now := time.Now()
	resetLedgerDate(&g)
	pruneRecent(&g, now)
	g.Recent = append(g.Recent, now.Unix())
	g.Count++
	_ = saveGetPagesLedger(g)
}

// recordGuardBlock 收到 403/429 时把锁定期持久化：
// 同一事件窗口内的重复 403 只延长一个冷却期；跨过窗口的新事件逐级加倍，
// 让批处理逐本启动的进程尽快进入长锁定、停止探测已被标记的账号
func recordGuardBlock() {
	guardMu.Lock()
	defer guardMu.Unlock()

	g := loadGetPagesLedger()
	now := time.Now()
	if !g.LastBlockAt.IsZero() && now.Sub(g.LastBlockAt) < guardEpisodeWindow() {
		g.Level = max(1, g.Level)
	} else {
		g.Level++
	}
	if g.Level > guardMaxBlockLevel {
		g.Level = guardMaxBlockLevel
	}

	block := time.Duration(cooldownTime) * time.Second << uint(g.Level-1)
	until := now.Add(block)
	// 同一事件窗口内至少不缩短上一段锁定期
	if until.Before(g.BlockedUntil) {
		until = g.BlockedUntil
	}
	g.BlockedUntil = until
	g.LastBlockAt = now
	_ = saveGetPagesLedger(g)
}

// clearGuardLevel 请求成功后清零升级级别：偶发的 403 不应让后续下载都背上长锁定
func clearGuardLevel() {
	guardMu.Lock()
	defer guardMu.Unlock()

	g := loadGetPagesLedger()
	if g.Level != 0 {
		g.Level = 0
		_ = saveGetPagesLedger(g)
	}
}

// warnGuardOnce 每个进程只把保护原因和续传建议完整打印一次
func warnGuardOnce(err error) {
	var ge *GuardError
	if !errors.As(err, &ge) {
		return
	}
	guardWarnOnce.Do(func() {
		fmt.Printf("%s；今天先停一停，已下载章节的缓存 24 小时内有效，稍后/明天重跑同一命令可续传，确有需要可用 --hourly-limit、--daily-limit 调整预算\n", ge.Msg)
	})
}
