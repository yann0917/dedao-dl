package cmd

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/spf13/cobra"
	"github.com/yann0917/dedao-dl/cmd/app"
	"github.com/yann0917/dedao-dl/services"
)

var downloadType, courseMerge, courseComment, courseOrder = 1, false, false, false
var downloadResume, downloadForce = true, false

// 电子书 get_pages 限速/重试可调参数（仅作用于 dle 电子书下载链路）。
// 哨兵值表示“不覆盖、保持源码默认”：rate=0、retries=-1、cooldown=0、delay=-1、daily-limit=0、hourly-limit=0。
var (
	dleRate        float64
	dleRetries     int
	dleCooldown    time.Duration
	dleDelayMin    time.Duration
	dleDelayMax    time.Duration
	dleDailyLimit  int
	dleHourlyLimit int
	dleRetriesSet  bool
	dleDelayMinSet bool
	dleDelayMaxSet bool
)

// applyThrottleFlags 将 dle 的限速 flag 转成“是否覆盖”的语义并下发给 services。
// 未显式设置的参数传“不修改”的哨兵值，避免误改默认节奏。
func applyThrottleFlags() {
	rate := 0.0
	if dleRate > 0 {
		rate = dleRate
	}
	retries := -1
	if dleRetriesSet {
		retries = dleRetries
	}
	cooldown := dleCooldown // 0 表示不修改
	// delay: 负值=不修改；0=显式去掉该项；正值=覆盖
	dMin, dMax := time.Duration(-1), time.Duration(-1)
	if dleDelayMinSet {
		dMin = dleDelayMin
	}
	if dleDelayMaxSet {
		dMax = dleDelayMax
	}
	services.ConfigureThrottle(rate, retries, cooldown, dMin, dMax)

	// 滚动小时/当日预算 flag：0=保持默认；负数=不限量；正数=覆盖
	// setter 的 -1 表示不修改，避免只改一项时把另一项的默认值抹成不限量
	hourly, daily := -1, -1
	if dleHourlyLimit > 0 {
		hourly = dleHourlyLimit
	} else if dleHourlyLimit < 0 {
		hourly = 0
	}
	if dleDailyLimit > 0 {
		daily = dleDailyLimit
	} else if dleDailyLimit < 0 {
		daily = 0
	}
	if hourly >= 0 || daily >= 0 {
		services.SetGetPagesBudget(hourly, daily)
	}
}

// 课程/听书小节间随机延迟（--delay-min/--delay-max），-1=不覆盖保持默认
var (
	courseDelayMin time.Duration
	courseDelayMax time.Duration
)

var downloadCmd = &cobra.Command{
	Use:   "dl",
	Short: "下载已购买课程，并转换成 PDF & 音频",
	Long: `使用 dedao-dl dl 下载已购买课程, 并转换成 PDF & 音频 & markdown
-t 指定下载格式, 1:mp3, 2:PDF文档, 3:markdown文档, 默认 mp3
-m 是否合并课程文稿(仅支持markdown), 默认不合并
-c 是否下载课程热门留言(仅支持markdown), 默认不下载
参数支持:
1) 课程ID（数字）
2) enid（字符串）
其中 enid 为课程详情链接里的 id 参数，例如:
https://www.dedao.cn/course/detail?id=ZWyMAOLnR4xJ1vqse8X65QaE8YG29k`,
	Example: "dedao-dl dl 123 -t 1 -m\ndedao-dl dl ZWyMAOLnR4xJ1vqse8X65QaE8YG29k -t 1 -m",
	Args:    cobra.RangeArgs(1, 2),
	PreRunE: AuthFunc,
	RunE: func(cmd *cobra.Command, args []string) error {
		id, err := strconv.Atoi(args[0])
		enid := ""
		if err != nil {
			id = 0
			enid = args[0]
		}
		aid := 0
		if len(args) > 1 {
			aid, err = strconv.Atoi(args[1])
			if err != nil {
				return errors.New("文章ID错误")
			}
		}

		d := &app.CourseDownload{
			DownloadType: downloadType,
			ID:           id,
			EnID:         enid,
			AID:          aid,
			IsMerge:      courseMerge,
			IsComment:    courseComment,
			IsOrder:      courseOrder,
			Force:        downloadForce || !downloadResume,
			LogCB: func(level, message string) {
				fmt.Printf("[%s] %s\n", level, message)
			},
		}
		app.SetCourseSubsectionDelay(courseDelayMin, courseDelayMax)
		err = app.Download(d)

		return err
	},
}

var dlOdobCmd = &cobra.Command{
	Use:   "dlo",
	Short: "下载每天听本书音频 & 文稿",
	Long: `使用 dedao-dl dlo 下载每天听本书音频, 并转换成 PDF & 音频 & markdown
-t 指定下载格式, 1:mp3, 2:PDF文档, 3:markdown文档, 默认 mp3
参数支持:
1) 听书ID（数字）
2) topic_id_str（字符串）
建议优先使用音频详情链接里的 id 参数（topic_id_str）
例如:
https://www.dedao.cn/audioBook/detail?id=ZV1po7jlgBdObqZXy0GNR4wLzxya5v`,
	Example: "dedao-dl dlo 123 -t 1\ndedao-dl dlo ZV1po7jlgBdObqZXy0GNR4wLzxya5v -t 1",
	PreRunE: AuthFunc,
	RunE: func(cmd *cobra.Command, args []string) error {

		id, err := strconv.Atoi(args[0])
		enid := ""
		if err != nil {
			id = 0
			enid = args[0]
		}
		if len(args) > 1 {
			return errors.New("参数错误")
		}
		d := &app.OdobDownload{
			DownloadType: downloadType,
			ID:           id,
			EnID:         enid,
			Force:        downloadForce || !downloadResume,
			LogCB: func(level, message string) {
				fmt.Printf("[%s] %s\n", level, message)
			},
		}
		app.SetCourseSubsectionDelay(courseDelayMin, courseDelayMax)
		err = app.Download(d)
		return err
	},
}

var dlEbookCmd = &cobra.Command{
	Use:   "dle",
	Short: "下载电子书",
	Long: `使用 dedao-dl dle 下载电子书
-t 指定下载格式, 1:html, 2:PDF文档, 3:epub, 4:markdown笔记, 默认 html
参数支持:
1) 电子书ID（数字）
2) enid（字符串）
其中 enid 为阅读链接里的 id 参数, 例如:
https://www.dedao.cn/ebook/reader?id=N5lDqb9b47pXZxGn1kBzPlMyQArYv0qQOL0qe85E2aVKdo9jNgOLRmDJ6nXLm16K`,
	Example: "dedao-dl dle 123 -t 1\ndedao-dl dle N5lDqb9b47pXZxGn1kBzPlMyQArYv0qQOL0qe85E2aVKdo9jNgOLRmDJ6nXLm16K -t 1",
	PreRunE: func(cmd *cobra.Command, args []string) error {
		if err := AuthFunc(cmd, args); err != nil {
			return err
		}
		// 记录哪些限速 flag 被显式设置，以区分“未传”与“传了 0”。
		dleRetriesSet = cmd.Flags().Changed("retries")
		dleDelayMinSet = cmd.Flags().Changed("delay-min")
		dleDelayMaxSet = cmd.Flags().Changed("delay-max")
		applyThrottleFlags()
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) > 1 {
			return errors.New("参数错误")
		}

		id, err := strconv.Atoi(args[0])
		var d app.DeDaoDownloader

		if downloadType == 4 {
			// 笔记下载格式
			if err != nil {
				// args[0] is not an integer, treat as EnID
				d = &app.EBookNotesDownload{
					DownloadType: downloadType,
					EnID:         args[0],
				}
			} else {
				// args[0] is an integer ID
				d = &app.EBookNotesDownload{
					DownloadType: downloadType,
					ID:           id,
				}
			}
		} else {
			if err != nil {
				d = &app.EBookDownload{
					DownloadType: downloadType,
					EnID:         args[0],
				}
			} else {
				d = &app.EBookDownload{
					DownloadType: downloadType,
					ID:           id,
				}
			}
		}
		err = app.Download(d)
		return err
	},
}

func init() {
	rootCmd.AddCommand(downloadCmd)
	rootCmd.AddCommand(dlOdobCmd)
	rootCmd.AddCommand(dlEbookCmd)
	downloadCmd.PersistentFlags().IntVarP(&downloadType, "downloadType", "t", 1, "下载格式, 1:mp3, 2:PDF文档, 3:markdown文档")
	downloadCmd.PersistentFlags().BoolVarP(&courseMerge, "merge", "m", false, "是否合并课程章节")
	downloadCmd.PersistentFlags().BoolVarP(&courseComment, "comment", "c", false, "是否下载课程热门留言, 仅针对 markdown 文档")
	downloadCmd.PersistentFlags().BoolVarP(&courseOrder, "order", "o", false, "是否按顺序展示, 如果为true, 则文件名前缀会加上序号, 如 00x.")
	downloadCmd.PersistentFlags().BoolVar(&downloadResume, "resume", true, "断点续传：跳过已完成且时长校验通过的音频（默认开启）")
	downloadCmd.PersistentFlags().BoolVar(&downloadForce, "force", false, "强制重新下载音频，忽略已有文件与进度记录")
	downloadCmd.PersistentFlags().DurationVar(&courseDelayMin, "delay-min", -1, "小节间随机延迟下界，-1=用默认1s；设0可去掉下界")
	downloadCmd.PersistentFlags().DurationVar(&courseDelayMax, "delay-max", -1, "小节间随机延迟上界，-1=用默认3s；设0禁用延迟。下载课程被429时调大（issue #376）")

	dlOdobCmd.PersistentFlags().IntVarP(&downloadType, "downloadType", "t", 1, "下载格式, 1:mp3, 2:PDF文档, 3:markdown文档")
	dlOdobCmd.PersistentFlags().BoolVar(&downloadResume, "resume", true, "断点续传：跳过已完成且时长校验通过的音频（默认开启）")
	dlOdobCmd.PersistentFlags().BoolVar(&downloadForce, "force", false, "强制重新下载音频，忽略已有文件与进度记录")
	dlOdobCmd.PersistentFlags().DurationVar(&courseDelayMin, "delay-min", -1, "小节间随机延迟下界，-1=用默认1s；设0可去掉下界")
	dlOdobCmd.PersistentFlags().DurationVar(&courseDelayMax, "delay-max", -1, "小节间随机延迟上界，-1=用默认3s；设0禁用延迟。下载听书被429时调大（issue #376）")
	dlEbookCmd.PersistentFlags().IntVarP(&downloadType, "downloadType", "t", 1, "下载格式, 1:html, 2:PDF文档, 3:epub, 4:markdown笔记")

	// 电子书 get_pages 限速/重试可调 flag（默认与源码常量一致，不传则行为不变）。
	dlEbookCmd.PersistentFlags().Float64Var(&dleRate, "rate", 0, "get_pages 令牌速率(次/秒)，0=用默认0.2(每5秒1次)；调大可提速但更易触发风控")
	dlEbookCmd.PersistentFlags().IntVar(&dleRetries, "retries", 0, "单请求最大重试次数，默认3")
	dlEbookCmd.PersistentFlags().DurationVar(&dleCooldown, "cooldown", 0, "触发反爬后的冷却时长，如 60s/2m；0=用默认60s")
	dlEbookCmd.PersistentFlags().DurationVar(&dleDelayMin, "delay-min", -1, "每次请求随机延迟下界，-1=用默认300ms；设0可去掉下界")
	dlEbookCmd.PersistentFlags().DurationVar(&dleDelayMax, "delay-max", -1, "每次请求随机延迟上界，-1=用默认2s；设0去掉抖动")
	dlEbookCmd.PersistentFlags().IntVar(&dleDailyLimit, "daily-limit", 0, "当日 get_pages 请求累计上限，0=用默认600(约3本)；-1=不限量。连续批处理同样计入，防止累计请求量触发封号（见 issue #374）")
	dlEbookCmd.PersistentFlags().IntVar(&dleHourlyLimit, "hourly-limit", 0, "滚动 1 小时窗口内 get_pages 请求上限，0=用默认200(约1本)；-1=不限量。持续不停的拉取是触发风控的主要信号，批处理逐本连下共享同一窗口")
}
