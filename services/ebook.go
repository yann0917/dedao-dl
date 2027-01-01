package services

import (
	"errors"
	"fmt"
	"math/rand"
	"sync"
	"time"

	"github.com/yann0917/dedao-dl/utils"
)

// 重试次数、初始退避与冷却时间用变量以便测试注入更短的时间
var (
	maxRetries     = 3
	initialBackoff = 3 * time.Second
	// 触发反爬虫后的冷却时间（秒）
	cooldownTime = 60
)

const (
	// 缓存前缀
	ebookPageCachePrefix = "ebook:page:"
	// 缓存过期时间：24小时
	ebookPageCacheTTL = 24 * time.Hour
	// 最大连续失败次数，超过此数认为触发了反爬虫
	maxConsecutiveFailures = 3
	// 全局请求令牌桶大小：1 表示不做开局突发，恒定按速率逐个放行
	tokenBucketSize = 1
	// 令牌产生速率（个/秒）：0.2 = 每 5 秒最多 1 个 get_pages 请求。
	tokenRefillRate = 0.2
	// 每次放行叠加的随机延迟范围 [requestDelayMin, requestDelayMax)：
	// 相邻请求间隔 = 基础间隔 ± 两次延迟之差，约 3.3~6.7 秒且不可预测，避免固定节奏触发风控
	requestDelayMin = 300 * time.Millisecond
	requestDelayMax = 2 * time.Second
)

// requestLimiter 请求限流器
type requestLimiter struct {
	tokens         int           // 当前可用令牌数；为负表示已预支（排队等待）的个数
	maxTokens      int           // 最大令牌数
	refillRate     float64       // 令牌填充速率（个/秒）
	lastRefillTime time.Time     // 上次填充时间
	delayMin       time.Duration // 每次放行叠加的随机延迟下界
	delayMax       time.Duration // 每次放行叠加的随机延迟上界（不含）
	mutex          sync.Mutex    // 互斥锁
}

// newRequestLimiter 创建生产配置的请求限流器（含随机延迟）
func newRequestLimiter(maxTokens int, refillRate float64) *requestLimiter {
	return newRequestLimiterWithDelay(maxTokens, refillRate, requestDelayMin, requestDelayMax)
}

// newRequestLimiterWithDelay 创建指定随机延迟范围的请求限流器；测试传 0, 0 可跳过延迟
func newRequestLimiterWithDelay(maxTokens int, refillRate float64, delayMin, delayMax time.Duration) *requestLimiter {
	return &requestLimiter{
		tokens:         maxTokens,
		maxTokens:      maxTokens,
		refillRate:     refillRate,
		lastRefillTime: time.Now(),
		delayMin:       delayMin,
		delayMax:       delayMax,
	}
}

// getToken 获取一个请求令牌；桶空时预支一个令牌，返回调用方需要等待的时长
func (r *requestLimiter) getToken() time.Duration {
	r.mutex.Lock()
	defer r.mutex.Unlock()

	// 计算从上次填充到现在应该填充的令牌数
	now := time.Now()
	elapsedTime := now.Sub(r.lastRefillTime).Seconds()
	newTokens := int(elapsedTime * r.refillRate)

	if r.tokens+newTokens >= r.maxTokens {
		// 桶满：丢弃零头
		r.tokens = r.maxTokens
		r.lastRefillTime = now
	} else if newTokens > 0 {
		r.tokens += newTokens
		// 只推进已折算成整数令牌的那段时间，保留不足一个令牌的零头
		r.lastRefillTime = r.lastRefillTime.Add(time.Duration(float64(newTokens) / r.refillRate * float64(time.Second)))
	}

	// 不管桶里有没有令牌都先扣一个：扣成负数表示已预支，后到者排在更后面
	r.tokens--
	// 在令牌桶节奏之上叠加随机延迟，使请求间隔落在 [delayMin, delayMax) 且不可预测
	jitter := r.delayMin
	if r.delayMax > r.delayMin {
		jitter += time.Duration(rand.Float64() * float64(r.delayMax-r.delayMin))
	}

	// 已预支：第 n 个预支者要等到第 n 个新令牌产生的时刻
	if r.tokens < 0 {
		due := r.lastRefillTime.Add(time.Duration(float64(-r.tokens) / r.refillRate * float64(time.Second)))
		return due.Sub(now) + jitter
	}

	return jitter
}

// 全局请求控制相关变量
var (
	lastRequestTime     time.Time
	consecutiveFailures int
	antispiderCooldown  bool
	antispiderMutex     sync.Mutex

	// 全局请求限流器
	globalLimiter = newRequestLimiter(tokenBucketSize, tokenRefillRate)
)

// 全局请求控制：检查是否需要等待并设置等待时间
func waitForNextRequest() {
	antispiderMutex.Lock()

	// 如果在冷却期，检查是否已经过了冷却时间
	if antispiderCooldown {
		if time.Since(lastRequestTime) > time.Duration(cooldownTime)*time.Second {
			antispiderCooldown = false
			consecutiveFailures = 0
			antispiderMutex.Unlock()
		} else {
			// 仍在冷却期，需要额外等待
			waitTime := time.Duration(cooldownTime)*time.Second - time.Since(lastRequestTime)
			antispiderMutex.Unlock()
			fmt.Printf("处于反爬虫冷却期，等待 %.1f 秒...\n", waitTime.Seconds())
			time.Sleep(waitTime)
			// 冷却已结束，先清除标记再去拿令牌：
			// 若带着标记睡醒直接放行，这批请求会绕过令牌桶集中发出，
			// 而它们更新 lastRequestTime 后，后续进入者又会被重新判入冷却
			antispiderMutex.Lock()
			antispiderCooldown = false
			consecutiveFailures = 0
			antispiderMutex.Unlock()
		}
	} else {
		antispiderMutex.Unlock()
	}

	// 从令牌桶获取令牌，可能会有等待时间
	waitTime := globalLimiter.getToken()
	if waitTime > 0 {
		time.Sleep(waitTime)
	}

	// 更新最后请求时间
	antispiderMutex.Lock()
	lastRequestTime = time.Now()
	antispiderMutex.Unlock()
}

// 记录请求失败
func recordRequestFailure(err error) {
	antispiderMutex.Lock()
	defer antispiderMutex.Unlock()

	// 账号/权限类业务错误（如 user no legal）靠重试和冷却都无法恢复，不计入连续失败
	var be *BusinessError
	if errors.As(err, &be) {
		return
	}

	// HTTP 403/429 视为触发了反爬/限流，直接进入冷却期；
	// 同时把锁定期持久化到跨进程台账，批处理的下一条命令会被台账拦下
	var se *HTTPStatusError
	if errors.As(err, &se) && se.antiSpider() {
		fmt.Println("检测到可能的反爬虫限制，进入冷却期")
		consecutiveFailures = maxConsecutiveFailures
		antispiderCooldown = true
		lastRequestTime = time.Now()
		recordGuardBlock()
		return
	}

	// 其余错误（传输失败、解析失败、页面数据为空等）累计连续失败次数
	consecutiveFailures++

	// 如果连续失败次数超过阈值，启动冷却期
	if consecutiveFailures >= maxConsecutiveFailures {
		fmt.Printf("连续请求失败 %d 次，可能触发了反爬虫机制，进入冷却期\n", consecutiveFailures)
		antispiderCooldown = true
		lastRequestTime = time.Now()
	}
}

// 记录请求成功
func recordRequestSuccess() {
	antispiderMutex.Lock()
	defer antispiderMutex.Unlock()

	// 重置连续失败计数
	consecutiveFailures = 0

	// 账号当前没有触发风控：清零跨进程锁定的升级级别，
	// 偶发的 403 不应让后续下载都背上长锁定
	clearGuardLevel()
}

// 使用 BadgerDB 实现缓存相关函数
// 缓存键带版式尺寸：不同布局的分页结果不同，换版式后旧键自然过期（TTL 24h），不会混用
func getEbookPageCacheKey(enid, chapterID string, layout EbookPageLayout) string {
	l := layout.withDefaults()
	return fmt.Sprintf("%s%s:%s:%dx%d@f%d", ebookPageCachePrefix, enid, chapterID, l.Width, l.Height, l.FontSize)
}

// LoadFromCache 从缓存加载页面数据
func LoadFromCache(enid, chapterID string, layout EbookPageLayout) ([]string, bool) {
	// 获取 BadgerDB 实例
	db, err := utils.GetBadgerDB(utils.GetDefaultBadgerDBPath())
	if err != nil {
		return nil, false
	}

	var pages []string
	cacheKey := getEbookPageCacheKey(enid, chapterID, layout)

	err = db.Get(cacheKey, &pages)
	if err != nil {
		return nil, false
	}

	return pages, true
}

// SaveToCache 保存页面数据到缓存
func SaveToCache(enid, chapterID string, layout EbookPageLayout, pages []string) error {
	// 获取 BadgerDB 实例
	db, err := utils.GetBadgerDB(utils.GetDefaultBadgerDBPath())
	if err != nil {
		return err
	}

	cacheKey := getEbookPageCacheKey(enid, chapterID, layout)
	return db.SetWithTTL(cacheKey, pages, ebookPageCacheTTL)
}

// 阅读器分片缓存：与下载整章缓存分开键空间，
// 且必须把布局（宽高/字号/行距/字体）编进 key——任一参数变了分页都不同
const ebookReaderChunkPrefix = "ebook:rchunk:"

// ReaderChunk 阅读器单次分片请求的内容
type ReaderChunk struct {
	Pages []string `json:"pages"`
	IsEnd bool     `json:"isEnd"`
}

func readerChunkCacheKey(enid, chapterID string, index, count int, layout EbookPageLayout) string {
	l := layout.withDefaults()
	return fmt.Sprintf("%s%s:%s:%dx%d:f%d:l%.2f:%s:%d:%d",
		ebookReaderChunkPrefix, enid, chapterID, l.Width, l.Height, l.FontSize, l.LineHeight, l.FontFamily, count, index)
}

// LoadReaderChunk 读取阅读器分片缓存
func LoadReaderChunk(enid, chapterID string, index, count int, layout EbookPageLayout) (*ReaderChunk, bool) {
	db, err := utils.GetBadgerDB(utils.GetDefaultBadgerDBPath())
	if err != nil {
		return nil, false
	}

	var chunk ReaderChunk
	cacheKey := readerChunkCacheKey(enid, chapterID, index, count, layout)
	if err := db.Get(cacheKey, &chunk); err != nil {
		return nil, false
	}
	return &chunk, true
}

// SaveReaderChunk 写入阅读器分片缓存
func SaveReaderChunk(enid, chapterID string, index, count int, layout EbookPageLayout, chunk *ReaderChunk) error {
	db, err := utils.GetBadgerDB(utils.GetDefaultBadgerDBPath())
	if err != nil {
		return err
	}

	cacheKey := readerChunkCacheKey(enid, chapterID, index, count, layout)
	return db.SetWithTTL(cacheKey, chunk, ebookPageCacheTTL)
}

// ClearBookCache 清除指定电子书的所有缓存
func ClearBookCache(enid string) error {
	// 获取 BadgerDB 实例
	db, err := utils.GetBadgerDB(utils.GetDefaultBadgerDBPath())
	if err != nil {
		return err
	}

	prefix := fmt.Sprintf("%s%s:", ebookPageCachePrefix, enid)
	return db.DeleteWithPrefix(prefix)
}

// ClearAllCache 清除所有电子书缓存
func ClearAllCache() error {
	// 获取 BadgerDB 实例
	db, err := utils.GetBadgerDB(utils.GetDefaultBadgerDBPath())
	if err != nil {
		return err
	}

	return db.DeleteWithPrefix(ebookPageCachePrefix)
}

func withRetry[T any](operation func() (T, error), chapterID string) (result T, err error) {
	backoff := initialBackoff
	var zero T

	for i := 0; i < maxRetries; i++ {
		result, err = operation()
		if err == nil {
			return result, nil
		}

		// 重试无法恢复的错误（跨进程保护拦截、账号无权访问、HTTP 400/401/403/404/496）直接返回
		if isPermanentError(err) {
			hintAccountError(err)
			warnGuardOnce(err)
			fmt.Printf("章节 %s 请求失败（重试无法恢复，不再重试）: %v\n", chapterID, err)
			return zero, fmt.Errorf("获取章节 %s 失败: %w", chapterID, err)
		}

		// 打印详细错误信息
		fmt.Printf("\n尝试 %d/%d 失败，章节 %s:\n", i+1, maxRetries, chapterID)
		fmt.Printf("错误: %v\n", err)

		if i < maxRetries-1 {
			// 429 限流使用更长的退避时间
			if isRateLimited(err) {
				backoff = backoff * 3 // 更激进的退避
				fmt.Printf("检测到限流（429），使用更长的等待时间\n")
			}

			fmt.Printf("将在 %v 后重试...\n", backoff)
			time.Sleep(backoff)

			// 指数退避策略
			backoff = backoff * 2
		} else {
			fmt.Printf("达到最大重试次数 %d，章节 %s 放弃获取。\n", maxRetries, chapterID)
		}
	}

	return zero, fmt.Errorf("获取章节 %s 失败: %w", chapterID, err)
}

// Catelog ebook catalog
type Catelog struct {
	Level     int    `json:"level"`
	Text      string `json:"text"`
	Href      string `json:"href"`
	PlayOrder int    `json:"playOrder"`
}

// Press ebook press info
type Press struct {
	Name  string `json:"name"`
	Brief string `json:"brief"`
}

// EbookDetail ebook detail
type EbookDetail struct {
	ID                  int           `json:"id"`
	Title               string        `json:"title"`
	Style               int           `json:"style"`
	Cover               string        `json:"cover"`
	Count               int           `json:"count"`
	Price               string        `json:"price"`
	Status              int           `json:"status"`
	OperatingTitle      string        `json:"operating_title"`
	OtherShareTitle     string        `json:"other_share_title"`
	OtherShareSummary   string        `json:"other_share_summary"`
	AuthorInfo          string        `json:"author_info"`
	BookAuthor          string        `json:"book_author"`
	PublishTime         string        `json:"publish_time"`
	CatalogList         []Catelog     `json:"catalog_list"`
	BookIntro           string        `json:"book_intro"`
	BSpecialPrice       string        `json:"b_special_price"`
	CurrentPrice        string        `json:"current_price"`
	IsBuy               bool          `json:"is_buy"`
	IsTrial             bool          `json:"is_trial"`
	IsTtsSwitch         bool          `json:"is_tts_switch"`
	LogID               string        `json:"log_id"`
	LogType             string        `json:"log_type"`
	OriginalPrice       string        `json:"original_price"`
	AuthorList          []string      `json:"author_list"`
	CanTrialRead        bool          `json:"can_trial_read"`
	TrialReadProportion string        `json:"trial_read_proportion"`
	WithVideo           bool          `json:"with_video"`
	Enid                string        `json:"enid"`
	BOverseasPurchase   int           `json:"b_overseas_purchase"`
	RankName            string        `json:"rank_name"`
	RankNum             int           `json:"rank_num"`
	IsVipBook           int           `json:"is_vip_book"`
	IsOnBookshelf       bool          `json:"is_on_bookshelf"`
	ProductScore        string        `json:"product_score"`
	ReadTime            int           `json:"read_time"`
	ReadNumber          []interface{} `json:"read_number"`
	Press               Press         `json:"press"`
	DoubanScore         string        `json:"douban_score"`
	ClassifyName        string        `json:"classify_name"`
	ClassifyID          int           `json:"classify_id"`
	AddStudylistDdURL   string        `json:"add_studylist_dd_url"`
}

// EbookBlock ebook block
type EbookBlock struct {
	ChapterID   string `json:"chapterId"`
	SectionID   string `json:"sectionID"`
	EndOffset   int    `json:"endOffset"`
	StartOffset int    `json:"startOffset"`
}

// EbookOrders ebook orders
type EbookOrders struct {
	ChapterID  string `json:"chapterId"`
	PathInEpub string `json:"pathInEpub"`
}

// EbookToc ebook toc
type EbookToc struct {
	Href      string `json:"href"`
	Level     int    `json:"level"`
	PlayOrder int    `json:"playOrder"`
	Offset    int    `json:"offset"`
	Text      string `json:"text"`
}

type EbookInfoPage struct {
	Cid         string `json:"cid"`
	EndOffset   int    `json:"end_offset"`
	PageNum     int    `json:"page_num"`
	StartOffset int    `json:"start_offset"`
}

type EbookPage struct {
	IsEnd bool `json:"is_end"`
	Pages []struct {
		BeginOffset           int64  `json:"begin_offset"`
		EndOffset             int64  `json:"end_offset"`
		IsFirst               bool   `json:"is_first"`
		IsLast                bool   `json:"is_last"`
		Svg                   string `json:"svg"`
		ViewHeighToChapterTop int64  `json:"view_heigh_to_chapter_top"`
	} `json:"pages"`
}

// EbookInfo ebook info
type EbookInfo struct {
	BookInfo struct {
		EbookBlock [][]EbookBlock   `json:"block"`
		Orders     []EbookOrders    `json:"orders"`
		Toc        []utils.EbookToc `json:"toc"`
		Pages      []EbookInfoPage  `json:"pages"`
	} `json:"bookInfo"`
}

type EbookShelfAddResp struct {
	Data EbookShelfAddData `json:"data"`
}

type EbookShelfAddData struct {
	N     int `json:"n"`
	Count int `json:"count"`
}

// EbookVIPInfo ebook vip info
type EbookVIPInfo struct {
	UID                int    `json:"uid"`
	Nickname           string `json:"nickname"`
	Slogan             string `json:"slogan"`
	Avatar             string `json:"avatar"`
	AvatarS            string `json:"avatar_s"`
	MonthCount         int    `json:"month_count"`
	TotalCount         int    `json:"total_count"`
	WeekCount          int    `json:"week_count"`
	FinishedCount      int    `json:"finished_count"`
	SavePrice          string `json:"save_price"`
	IsVip              bool   `json:"is_vip"`
	BeginTime          int    `json:"begin_time"`
	EndTime            int    `json:"end_time"`
	EnterpriseEndTime  int    `json:"enterprise_end_time"`
	ExpireTime         int    `json:"expire_time"`
	SurplusTime        int    `json:"surplus_time"`
	IsExpire           bool   `json:"is_expire"`
	CardID             int    `json:"card_id"`
	CardType           int    `json:"card_type"`
	PriceDesc          string `json:"price_desc"`
	IsBuyMonthDiscount bool   `json:"is_buy_month_discount"`
	MonthDiscountPrice int    `json:"month_discount_price"`
	DdURL              string `json:"dd_url"`
	ErrTips            string `json:"err_tips"`
}

// NotesOwner 笔记作者信息
type NotesOwner struct {
	ID          string `json:"id"`
	UID         int    `json:"uid"`
	Name        string `json:"name"`
	Avatar      string `json:"avatar"`
	Follow      int    `json:"follow"`
	IsV         int    `json:"isV"`
	Attribution string `json:"attribution"`
	Slogan      string `json:"slogan"`
	Vinfo       string `json:"Vinfo"`
	StudentID   int    `json:"student_id"`
	IsPoster    bool   `json:"is_poster"`
	QRCode      string `json:"qrcode"`
	LogID       string `json:"log_id"`
	LogType     string `json:"log_type"`
	UIDHazy     string `json:"uid_hazy"`
	NoteIDHazy  string `json:"note_id_hazy"`
}

// NoteExtra 笔记额外信息
type NoteExtra struct {
	Title            string   `json:"title"`
	SubTitle         string   `json:"sub_title"`
	SourceType       int      `json:"source_type"`
	SourceTypeName   string   `json:"source_type_name"`
	TName            string   `json:"tname"`
	SourceID         int      `json:"source_id"`
	SourceTitle      string   `json:"source_title"`
	Img              string   `json:"img"`
	OdobCategory     int      `json:"odob_category"`
	AuthorName       string   `json:"author_name"`
	ShareAINoteImg   string   `json:"share_ai_note_img"`
	ColumnTitle      string   `json:"column_title"`
	BookID           int      `json:"book_id"`
	BookName         string   `json:"book_name"`
	BookSection      string   `json:"book_section"`
	BookStartPos     int      `json:"book_start_pos"`
	BookOffset       int      `json:"book_offset"`
	BookIsOldVersion int      `json:"book_is_old_version"`
	BookAuthor       string   `json:"book_author"`
	IsVipBook        int      `json:"is_vip_book"`
	Images           []string `json:"images"`
	ImagesSuffix     []string `json:"images_suffix"`
	ResourceIcon     string   `json:"resource_icon"`
	LogID            string   `json:"log_id"`
	LogType          string   `json:"log_type"`
	Media            struct {
		MediaID  string `json:"media_id"`
		AliasID  string `json:"alias_id"`
		Alias    string `json:"alias"`
		ID       int    `json:"id"`
		Duration int    `json:"duration"`
		PlayURL  string `json:"play_url"`
		Size     int    `json:"size"`
		ETag     string `json:"etag"`
	} `json:"media"`
	OldClassType    int `json:"OldClassType"`
	OldClassID      int `json:"OldClassID"`
	BookShelfStatus int `json:"book_shelf_status"`
}

// DDURL 深度链接信息
type DDURL struct {
	NeedVisitorPopLoginView bool   `json:"needVisitorPopLoginView"`
	NeedCheckBuy            bool   `json:"needCheckBuy"`
	URL1                    string `json:"url1"`
	URL2                    string `json:"url2"`
}

// NotesCount 笔记计数信息
type NotesCount struct {
	RepostCount  int `json:"repost_count"`
	CommentCount int `json:"comment_count"`
	LikeCount    int `json:"like_count"`
	WordCount    int `json:"word_count"`
}

// NoteVideo 笔记视频信息
type NoteVideo struct {
	VideoID              int    `json:"video_id"`
	VideoRst             string `json:"video_rst"`
	VideoCover           string `json:"video_cover"`
	VideoDuration        int    `json:"video_duration"`
	VideoDurationLabel   string `json:"video_duration_label"`
	VideoWidth           int    `json:"video_width"`
	VideoHeight          int    `json:"video_height"`
	VideoState           int    `json:"video_state"`
	ViewCount            int    `json:"view_count"`
	Resource             string `json:"resource"`
	ResourceIcon         string `json:"resource_icon"`
	ResourceStudyCount   int    `json:"resource_study_count"`
	ResourceCommentCount int    `json:"resource_comment_count"`
	CardType             int    `json:"card_type"`
}

// EbookNote 电子书笔记
type EbookNote struct {
	NoteID            int64      `json:"note_id"`
	NoteIDStr         string     `json:"note_id_str"`
	NoteIDHazy        string     `json:"note_id_hazy"`
	FeedID            int64      `json:"feed_id"`
	OriginContentType int        `json:"origin_content_type"`
	OriginNoteIDStr   string     `json:"origin_note_id_str"`
	OriginNoteIDHazy  string     `json:"origin_note_id_hazy"`
	RootContentType   int        `json:"root_content_type"`
	RootNoteID        int64      `json:"root_note_id"`
	RootNoteIDStr     string     `json:"root_note_id_str"`
	RootNoteIDHazy    string     `json:"root_note_id_hazy"`
	UID               int        `json:"uid"`
	IsFromMe          int        `json:"is_from_me"`
	NotesOwner        NotesOwner `json:"notes_owner"`
	OriginNotesOwner  NotesOwner `json:"origin_notes_owner"`
	RootNotesOwner    NotesOwner `json:"root_notes_owner"`
	NoteType          int        `json:"note_type"`
	SourceType        int        `json:"source_type"`
	DetailID          int        `json:"detail_id"`
	Class             int        `json:"class"`
	ContentType       int        `json:"content_type"`
	State             int        `json:"state"`
	CurrentState      int        `json:"current_state"`
	AuditState        int        `json:"audit_state"`
	OriginState       int        `json:"origin_state"`
	OriginAuditState  int        `json:"origin_audit_state"`
	RootState         int        `json:"root_state"`
	RootAuditState    int        `json:"root_audit_state"`
	Note              string     `json:"note"`
	Content           string     `json:"content"`
	NoteTitle         string     `json:"note_title"`
	NoteLine          string     `json:"note_line"`
	NoteLineStyle     string     `json:"note_line_style"`
	CommentReplyTime  int64      `json:"comment_reply_time"`
	CommentReply      string     `json:"comment_reply"`
	RefID             int64      `json:"ref_id"`
	CreateTime        int64      `json:"create_time"`
	UpdateTime        int64      `json:"update_time"`
	Tips              string     `json:"tips"`
	TipsDetail        string     `json:"tips_detail"`
	Ptype             int        `json:"ptype"`
	PID               int64      `json:"pid"`
	PIDStr            string     `json:"pid_str"`
	Lesson            struct {
		Ptype  int64  `json:"ptype"`
		PID    int64  `json:"pid"`
		PIDStr string `json:"pid_str"`
	} `json:"lesson"`
	Extra            NoteExtra     `json:"extra"`
	DDURL            DDURL         `json:"ddurl"`
	NotesCount       NotesCount    `json:"notes_count"`
	NotesLikeCount   interface{}   `json:"notes_like_count"`
	IsReposted       bool          `json:"is_reposted"`
	IsLike           bool          `json:"is_like"`
	IsUpmost         bool          `json:"is_upmost"`
	Tags             []interface{} `json:"tags"`
	ShareURL         string        `json:"share_url"`
	UserExpectStatus int           `json:"user_expect_status"`
	Switch           struct {
		ImgOrigin bool `json:"img_origin"`
	} `json:"switch"`
	CanEdit         bool          `json:"can_edit"`
	IsPermission    bool          `json:"is_permission"`
	IsOpenLedgers   bool          `json:"is_open_ledgers"`
	AttachmentType  int           `json:"attachment_type"`
	Video           NoteVideo     `json:"video"`
	LogID           string        `json:"log_id"`
	LogType         string        `json:"log_type"`
	LevelType       int           `json:"level_type"`
	Level           int           `json:"level"`
	LevelPermission bool          `json:"level_permission"`
	Highlights      []interface{} `json:"highlights"`
	RootHighlights  []interface{} `json:"root_highlights"`
}

// EbookNoteListResponse 电子书笔记列表响应
type EbookNoteListResponse struct {
	List []EbookNote `json:"list"`
}

// EbookNoteListRequest 电子书笔记列表请求
type EbookNoteListRequest struct {
	BookEnid string `json:"book_enid"`
}

// EbookCommentList 电子书评分和书评列表
type EbookCommentList struct {
	EbookScore EbookScore  `json:"ebook_score"`
	SelfInfo   SelfInfo    `json:"self_info"`
	List       []EbookNote `json:"list"`
	Total      int         `json:"total"`
	Book       Book        `json:"book"`
}

type SelfInfo struct {
	Score      int `json:"score"`
	AuditState int `json:"audit_state"`
}

type Book struct {
	BookType int `json:"book_type"`
}

type EbookScore struct {
	Id           int      `json:"id"`
	Pid          int      `json:"pid"`
	Ptype        int      `json:"ptype"`
	Isbn         string   `json:"isbn"`
	AverageScore string   `json:"average_score"`
	ScoreInfo    []string `json:"score_info"`
	CreateTime   string   `json:"create_time"`
	UpdateTime   string   `json:"update_time"`
	Total        string   `json:"total"`
	Status       int      `json:"status"`
	BookStatus   int      `json:"book_status"`
}

// EbookPages 使用默认选项的 EbookPages（下载用大画布布局）
func (s *Service) EbookPages(chapterID, token string, index, count, offset int) (pages *EbookPage, err error) {
	return s.EbookPagesSized(chapterID, token, index, count, offset, EbookPageLayout{})
}

// EbookPagesSized 按指定布局获取页面（阅读器传浏览器尺寸与排版设置，
// 零值回落到下载默认布局）；限流、退避与下载路径完全一致
func (s *Service) EbookPagesSized(chapterID, token string, index, count, offset int, layout EbookPageLayout) (pages *EbookPage, err error) {
	operation := func() (*EbookPage, error) {
		// 跨进程保护检查：当日预算用尽或处于 403 锁定期时拒绝，
		// 让批处理（bat 逐本启动新进程）的下一条命令在发请求前就被拦下（issue #374）
		if err := checkGetPagesGuard(); err != nil {
			return nil, err
		}

		// 在请求之前检查并等待合适的时间间隔
		// 使用全局令牌桶限流器来平衡并发请求速率
		waitForNextRequest()

		// 即将发起请求，计入当日跨进程预算（失败重试同样计入）
		bumpGuardCount()

		// 请求API获取数据
		body, err := s.reqEbookPagesSized(chapterID, token, index, count, offset, layout)
		if err != nil {
			// 记录请求失败
			recordRequestFailure(err)
			return nil, err
		}
		defer body.Close()

		var p *EbookPage
		if err = handleJSONParse(body, &p); err != nil {
			// 记录请求失败
			recordRequestFailure(err)
			return nil, err
		}

		// h.c=0 但 c 为 null 时解出 nil：正常空章节的 c 是空数组，
		// null 意味着响应异常（如被服务端拦截），按失败处理
		if p == nil {
			err := fmt.Errorf("章节 %s 返回的页面数据为空", chapterID)
			recordRequestFailure(err)
			return nil, err
		}

		// 请求成功，记录成功状态
		recordRequestSuccess()

		return p, nil
	}

	return withRetry(operation, chapterID)
}

// EbookDetail get ebook detail
func (s *Service) EbookDetail(enid string) (detail *EbookDetail, err error) {
	operation := func() (*EbookDetail, error) {
		body, err := s.reqEbookDetail(enid)
		if err != nil {
			return nil, err
		}
		defer body.Close()
		var d *EbookDetail
		if err = handleJSONParse(body, &d); err != nil {
			return nil, err
		}
		return d, nil
	}
	return withRetry(operation, "book-detail")
}

// EbookCommentList 获取电子书评分和书评列表
func (s *Service) EbookCommentList(enid, sort string, page, limit int) (list *EbookCommentList, err error) {
	operation := func() (*EbookCommentList, error) {
		body, err := s.reqEbookCommentList(enid, sort, page, limit)
		if err != nil {
			return nil, err
		}
		defer body.Close()

		var result *EbookCommentList
		if err = handleJSONParse(body, &result); err != nil {
			return nil, err
		}
		return result, nil
	}

	return withRetry(operation, "ebook-comment-list")
}

// EbookShelfAdd 加入电子书书架
func (s *Service) EbookShelfAdd(ids []string) (resp *EbookShelfAddResp, err error) {
	operation := func() (*EbookShelfAddResp, error) {
		body, err := s.reqEbookShelfAdd(ids)
		if err != nil {
			return nil, err
		}
		defer body.Close()

		var result *EbookShelfAddResp
		if err = handleJSONParse(body, &result); err != nil {
			return nil, err
		}
		return result, nil
	}

	return withRetry(operation, "ebook-shelf-add")
}

// EbookShelfRemove 移出电子书书架
func (s *Service) EbookShelfRemove(ids []string) (resp *EbookShelfAddResp, err error) {
	operation := func() (*EbookShelfAddResp, error) {
		body, err := s.reqEbookShelfRemove(ids)
		if err != nil {
			return nil, err
		}
		defer body.Close()

		var result *EbookShelfAddResp
		if err = handleJSONParse(body, &result); err != nil {
			return nil, err
		}
		return result, nil
	}

	return withRetry(operation, "ebook-shelf-remove")
}

// EbookReadToken get ebook read token
func (s *Service) EbookReadToken(enid string) (t *Token, err error) {
	operation := func() (*Token, error) {
		body, err := s.reqEbookReadToken(enid)
		if err != nil {
			return nil, err
		}
		defer body.Close()
		var token *Token
		if err = handleJSONParse(body, &token); err != nil {
			return nil, err
		}
		return token, nil
	}
	return withRetry(operation, "read-token")
}

// EbookInfo get ebook info
// include book block, book TOC, epubPath etc
func (s *Service) EbookInfo(token string) (info *EbookInfo, err error) {
	operation := func() (*EbookInfo, error) {
		body, err := s.reqEbookInfo(token)
		if err != nil {
			return nil, err
		}
		defer body.Close()
		var i *EbookInfo
		if err = handleJSONParse(body, &i); err != nil {
			return nil, err
		}
		return i, nil
	}
	return withRetry(operation, "book-info")
}

// EbookVIPInfo get ebook vip info
func (s *Service) EbookVIPInfo() (info *EbookVIPInfo, err error) {
	operation := func() (*EbookVIPInfo, error) {
		body, err := s.reqEbookVIPInfo()
		if err != nil {
			return nil, err
		}
		defer body.Close()
		var i *EbookVIPInfo
		if err = handleJSONParse(body, &i); err != nil {
			return nil, err
		}
		return i, nil
	}
	return withRetry(operation, "vip-info")
}

// EbookNoteList 获取电子书笔记列表
// bookEnid: 电子书的加密ID
func (s *Service) EbookNoteList(bookEnid string) (noteList *EbookNoteListResponse, err error) {
	operation := func() (*EbookNoteListResponse, error) {
		body, err := s.reqEbookNoteList(bookEnid)
		if err != nil {
			return nil, err
		}
		defer body.Close()

		var response *EbookNoteListResponse
		if err = handleJSONParse(body, &response); err != nil {
			return nil, err
		}

		return response, nil
	}
	return withRetry(operation, "ebook-note-list")
}

// ConfigureThrottle 在运行时覆盖 get_pages 请求的限速与重试参数，
// 供 CLI flag 注入。不同账号风控松紧、夜间批量等场景下，调用方可调快或调慢节奏，
// 而不必改动源码常量。语义：
//   - rate <= 0            : 不修改令牌速率（保持 tokenRefillRate 默认）
//   - retries < 0          : 不修改单请求重试次数（保持 maxRetries 默认）
//   - cooldown <= 0        : 不修改反爬冷却时长（保持 cooldownTime 默认）
//   - delayMin < 0         : 不修改随机延迟下界；= 0 表示显式去掉下界
//   - delayMax < 0         : 不修改随机延迟上界
//
// 只要传入 rate > 0 或任一 delay >= 0，就会用最终参数重建全局令牌桶。
func ConfigureThrottle(rate float64, retries int, cooldown, delayMin, delayMax time.Duration) {
	changed := false

	if retries >= 0 {
		maxRetries = retries
		changed = true
	}
	if cooldown > 0 {
		cooldownTime = int(cooldown / time.Second)
		changed = true
	}

	// 仅在用户显式设置 rate 或 delay 时才重建限流器，避免无谓重置计数。
	dMin, dMax := requestDelayMin, requestDelayMax
	needRebuild := rate > 0
	if delayMin >= 0 {
		dMin = delayMin
		needRebuild = true
	}
	if delayMax >= 0 {
		dMax = delayMax
		needRebuild = true
	}
	if needRebuild {
		if rate <= 0 {
			rate = tokenRefillRate
		}
		globalLimiter = newRequestLimiterWithDelay(tokenBucketSize, rate, dMin, dMax)
	}

	if changed || needRebuild {
		fmt.Printf("已调整 get_pages 限速参数：速率 %.2f 次/秒，随机延迟 %v~%v，重试 %d 次，冷却 %ds\n",
			rate, dMin, dMax, maxRetries, cooldownTime)
	}
}
