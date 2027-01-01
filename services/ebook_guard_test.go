package services

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// resetGuardTestState 把跨进程保护台账指向临时文件、关闭滚动窗口与当日预算，测试结束后还原。
// 独立于 resetRetryTestState：守卫用例不需要动令牌桶与反爬状态。
func resetGuardTestState(t *testing.T) {
	t.Helper()
	path := filepath.Join(t.TempDir(), getPagesGuardFileName)
	oldPath := getPagesGuardPath
	oldHourly, oldDaily := hourlyGetPagesLimit, dailyGetPagesLimit
	getPagesGuardPath = func() string { return path }
	hourlyGetPagesLimit = 0 // 0 = 不限制
	dailyGetPagesLimit = 0
	t.Cleanup(func() {
		getPagesGuardPath = oldPath
		hourlyGetPagesLimit, dailyGetPagesLimit = oldHourly, oldDaily
	})
}

func writeLedger(t *testing.T, g getPagesLedger) {
	t.Helper()
	data, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(getPagesGuardPath(), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func readLedger(t *testing.T) getPagesLedger {
	t.Helper()
	data, err := os.ReadFile(getPagesGuardPath())
	if err != nil {
		t.Fatalf("读台账失败: %v", err)
	}
	var g getPagesLedger
	if err := json.Unmarshal(data, &g); err != nil {
		t.Fatalf("解析台账失败: %v", err)
	}
	return g
}

func TestCheckGetPagesGuardDailyLimit(t *testing.T) {
	resetGuardTestState(t)
	dailyGetPagesLimit = 10

	if err := checkGetPagesGuard(); err != nil {
		t.Fatalf("空台账不应拦截: %v", err)
	}

	writeLedger(t, getPagesLedger{Date: time.Now().Format("2006-01-02"), Count: 10})
	err := checkGetPagesGuard()
	var ge *GuardError
	if !errors.As(err, &ge) {
		t.Fatalf("当日计数达预算应返回 GuardError，实际: %v", err)
	}

	// 跨天计数重置：昨天写满 10 次，今天放行
	writeLedger(t, getPagesLedger{Date: time.Now().AddDate(0, 0, -1).Format("2006-01-02"), Count: 10})
	if err := checkGetPagesGuard(); err != nil {
		t.Fatalf("跨天应重置计数后放行: %v", err)
	}

	// 不限量（预算 <=0）：写满也放行
	dailyGetPagesLimit = 0
	writeLedger(t, getPagesLedger{Date: time.Now().Format("2006-01-02"), Count: 10})
	if err := checkGetPagesGuard(); err != nil {
		t.Fatalf("不限量模式不应拦截: %v", err)
	}
}

func TestCheckGetPagesGuardHourlyWindow(t *testing.T) {
	resetGuardTestState(t)
	hourlyGetPagesLimit = 3
	now := time.Now()

	// 窗口内 2/3 次：放行
	writeLedger(t, getPagesLedger{Recent: []int64{
		now.Add(-10 * time.Minute).Unix(), now.Add(-5 * time.Minute).Unix(),
	}})
	if err := checkGetPagesGuard(); err != nil {
		t.Fatalf("滚动窗口未满不应拦截: %v", err)
	}

	// 窗口内 3/3 次：拦截
	writeLedger(t, getPagesLedger{Recent: []int64{
		now.Add(-20 * time.Minute).Unix(), now.Add(-10 * time.Minute).Unix(), now.Add(-5 * time.Minute).Unix(),
	}})
	var ge *GuardError
	if err := checkGetPagesGuard(); !errors.As(err, &ge) {
		t.Fatalf("滚动窗口用尽应返回 GuardError，实际: %v", err)
	}

	// 超过 1 小时的旧时间戳剪除后放行（窗口随时间自然腾出额度）
	writeLedger(t, getPagesLedger{Recent: []int64{
		now.Add(-2 * time.Hour).Unix(), now.Add(-90 * time.Minute).Unix(), now.Add(-70 * time.Minute).Unix(),
	}})
	if err := checkGetPagesGuard(); err != nil {
		t.Fatalf("窗口外的旧记录应剪除后放行: %v", err)
	}

	// 不限量：窗口写满也放行
	hourlyGetPagesLimit = 0
	writeLedger(t, getPagesLedger{Recent: []int64{now.Unix(), now.Unix(), now.Unix()}})
	if err := checkGetPagesGuard(); err != nil {
		t.Fatalf("不限量模式不应拦截: %v", err)
	}
}

func TestBumpGuardCountFillsRollingWindow(t *testing.T) {
	resetGuardTestState(t)
	hourlyGetPagesLimit = 2

	bumpGuardCount()
	bumpGuardCount()
	if got := readLedger(t); len(got.Recent) != 2 {
		t.Fatalf("两次请求应记录 2 个时间戳，实际 %d", len(got.Recent))
	}

	// 把最早的时间戳挪出窗口，下一次请求应剪除旧记录后照常计数
	g := readLedger(t)
	g.Recent[0] = time.Now().Add(-2 * time.Hour).Unix()
	writeLedger(t, g)
	bumpGuardCount()
	if got := readLedger(t); len(got.Recent) != 2 {
		t.Fatalf("窗口外旧记录应被剪除，保留 2 条，实际 %d", len(got.Recent))
	}
}

func TestCheckGetPagesGuardBlocked(t *testing.T) {
	resetGuardTestState(t)

	writeLedger(t, getPagesLedger{BlockedUntil: time.Now().Add(5 * time.Minute)})
	var ge *GuardError
	if err := checkGetPagesGuard(); !errors.As(err, &ge) {
		t.Fatalf("锁定期内应返回 GuardError，实际: %v", err)
	}

	writeLedger(t, getPagesLedger{BlockedUntil: time.Now().Add(-time.Second)})
	if err := checkGetPagesGuard(); err != nil {
		t.Fatalf("锁定期已过应放行: %v", err)
	}

	if err := checkGetPagesGuard(); err != nil {
		t.Fatalf("无锁定记录不应拦截: %v", err)
	}
}

func TestBumpGuardCountCountsAndResetsDate(t *testing.T) {
	resetGuardTestState(t)

	bumpGuardCount()
	bumpGuardCount()
	if got := readLedger(t); got.Count != 2 {
		t.Fatalf("两次请求应计数 2，实际 %d", got.Count)
	}

	// 跨天后从 0 重计
	writeLedger(t, getPagesLedger{Date: "2000-01-01", Count: 500})
	bumpGuardCount()
	if got := readLedger(t); got.Count != 1 {
		t.Fatalf("跨天应重置计数为 1，实际 %d", got.Count)
	}
}

func TestRecordGuardBlockEscalation(t *testing.T) {
	resetGuardTestState(t)
	cooldownTime = 1 // 秒：锁定基数，level n 的锁定时长 = cooldownTime × 2^(n-1)
	defer func() { cooldownTime = 0 }()

	recordGuardBlock()
	g := readLedger(t)
	if g.Level != 1 || g.BlockedUntil.Before(time.Now()) {
		t.Fatalf("首次 403 应为 level 1 且锁定期在将来，实际 level=%d until=%v", g.Level, g.BlockedUntil)
	}

	// 同一事件窗口（2×cooldown）内的重复 403：不升级，只延长锁定期
	recordGuardBlock()
	g = readLedger(t)
	if g.Level != 1 {
		t.Fatalf("同一事件窗口内的重复 403 不应升级，实际 level=%d", g.Level)
	}
	if !g.BlockedUntil.After(time.Now()) {
		t.Fatalf("同一事件应延长锁定期，实际 until=%v", g.BlockedUntil)
	}

	// 跨过窗口的新事件：逐级加倍
	writeLedger(t, getPagesLedger{Level: 1, LastBlockAt: time.Now().Add(-10 * time.Minute)})
	recordGuardBlock()
	g = readLedger(t)
	if g.Level != 2 {
		t.Fatalf("跨窗口的新事件应升级到 level 2，实际 %d", g.Level)
	}
	if g.BlockedUntil.Before(time.Now().Add(time.Second)) {
		t.Fatalf("level 2 锁定期应约 2s，实际 until=%v", g.BlockedUntil)
	}

	// 级别封顶
	writeLedger(t, getPagesLedger{Level: guardMaxBlockLevel, LastBlockAt: time.Now().Add(-time.Hour)})
	recordGuardBlock()
	if got := readLedger(t); got.Level != guardMaxBlockLevel {
		t.Fatalf("级别应封顶在 %d，实际 %d", guardMaxBlockLevel, got.Level)
	}
}

func TestClearGuardLevel(t *testing.T) {
	resetGuardTestState(t)

	writeLedger(t, getPagesLedger{Level: 3})
	clearGuardLevel()
	if got := readLedger(t); got.Level != 0 {
		t.Fatalf("成功请求后级别应清零，实际 %d", got.Level)
	}

	// 清级别不应顺带清掉锁定期
	writeLedger(t, getPagesLedger{Level: 2, BlockedUntil: time.Now().Add(time.Minute)})
	clearGuardLevel()
	g := readLedger(t)
	if g.Level != 0 || g.BlockedUntil.IsZero() {
		t.Fatalf("清零级别不应动锁定期，实际 %+v", g)
	}
}

// GuardError 属于重试无法恢复的错误：不应消耗重试次数
func TestGuardErrorNotRetried(t *testing.T) {
	resetGuardTestState(t)

	attempts := 0
	_, err := withRetry(func() (int, error) {
		attempts++
		return 0, &GuardError{Msg: "拦截"}
	}, "ch1")

	if attempts != 1 {
		t.Fatalf("GuardError 不应重试，实际尝试 %d 次", attempts)
	}
	var ge *GuardError
	if !errors.As(err, &ge) {
		t.Fatalf("应原样返回 GuardError，实际: %v", err)
	}
}

// 守卫在发请求前拦截：预算用尽时 EbookPagesSized 不发起任何 HTTP 请求
func TestEbookPagesSizedGuardRefusesBeforeRequest(t *testing.T) {
	resetRetryTestState(t)
	dailyGetPagesLimit = 5
	writeLedger(t, getPagesLedger{Date: time.Now().Format("2006-01-02"), Count: 5})

	var hits int32
	s := newTestService(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Write([]byte(`{}`))
	})

	_, err := s.EbookPagesSized("ch1", "tok", 0, 2, 0, EbookPageLayout{})
	var ge *GuardError
	if !errors.As(err, &ge) {
		t.Fatalf("当日预算用尽应返回 GuardError，实际: %v", err)
	}
	if hits != 0 {
		t.Fatalf("守卫拦截后不应发起任何 HTTP 请求，实际 %d 次", hits)
	}
}

// 滚动小时窗口用尽同样在发请求前拦截
func TestEbookPagesSizedGuardHourlyRefusesBeforeRequest(t *testing.T) {
	resetRetryTestState(t)
	hourlyGetPagesLimit = 2
	now := time.Now()
	writeLedger(t, getPagesLedger{Recent: []int64{
		now.Add(-time.Minute).Unix(), now.Add(-2 * time.Minute).Unix(),
	}})

	var hits int32
	s := newTestService(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
	})

	_, err := s.EbookPagesSized("ch1", "tok", 0, 2, 0, EbookPageLayout{})
	var ge *GuardError
	if !errors.As(err, &ge) {
		t.Fatalf("滚动窗口用尽应返回 GuardError，实际: %v", err)
	}
	if hits != 0 {
		t.Fatalf("守卫拦截后不应发起任何 HTTP 请求，实际 %d 次", hits)
	}
}

// 403 触发持久化锁定：台账落盘，锁定期内的新检查被拒绝（模拟批处理的下一条命令）
func TestForbiddenPersistsBlockAcrossProcesses(t *testing.T) {
	resetRetryTestState(t)
	cooldownTime = 1
	t.Cleanup(func() { cooldownTime = 0 })

	recordRequestFailure(&HTTPStatusError{Code: http.StatusForbidden, URL: "get_pages"})

	g := readLedger(t)
	if g.BlockedUntil.Before(time.Now()) {
		t.Fatalf("403 应持久化锁定期，实际 until=%v", g.BlockedUntil)
	}

	// 锁定期内守卫拒绝（批处理下一本书的第一次请求）
	var ge *GuardError
	if err := checkGetPagesGuard(); !errors.As(err, &ge) {
		t.Fatalf("锁定期内守卫应拒绝，实际: %v", err)
	}
}
