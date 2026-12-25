package cmd

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/spf13/cobra"
	"github.com/yann0917/dedao-dl/cmd/app"
)

var downloadType, courseMerge, courseComment, courseOrder = 1, false, false, false
var downloadResume, downloadForce = true, false

// 电子书下载开关：get_pages 风控为按请求次数零容忍，v1.3.7 实测 2~3 个请求即触发封号
// （降频 + 随机延迟无效，且连累同账号网页端阅读），风控尺度放开前保持 false
const ebookDownloadEnabled = false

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
		err = app.Download(d)
		return err
	},
}

var dlEbookCmd = &cobra.Command{
	Use:   "dle",
	Short: "下载电子书（已停用）",
	Long: `使用 dedao-dl dle 下载电子书
-t 指定下载格式, 1:html, 2:PDF文档, 3:epub, 4:markdown笔记, 默认 html
参数支持:
1) 电子书ID（数字）
2) enid（字符串）
其中 enid 为阅读链接里的 id 参数, 例如:
https://www.dedao.cn/ebook/reader?id=N5lDqb9b47pXZxGn1kBzPlMyQArYv0qQOL0qe85E2aVKdo9jNgOLRmDJ6nXLm16K`,
	Example: "dedao-dl dle 123 -t 1\ndedao-dl dle N5lDqb9b47pXZxGn1kBzPlMyQArYv0qQOL0qe85E2aVKdo9jNgOLRmDJ6nXLm16K -t 1",
	PreRunE: AuthFunc,
	RunE: func(cmd *cobra.Command, args []string) error {
		if !ebookDownloadEnabled {
			return errors.New("电子书下载已停用（账号风控保护，实测降频无法避免封号），请使用 Web 端在线阅读")
		}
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

	dlOdobCmd.PersistentFlags().IntVarP(&downloadType, "downloadType", "t", 1, "下载格式, 1:mp3, 2:PDF文档, 3:markdown文档")
	dlOdobCmd.PersistentFlags().BoolVar(&downloadResume, "resume", true, "断点续传：跳过已完成且时长校验通过的音频（默认开启）")
	dlOdobCmd.PersistentFlags().BoolVar(&downloadForce, "force", false, "强制重新下载音频，忽略已有文件与进度记录")
	dlEbookCmd.PersistentFlags().IntVarP(&downloadType, "downloadType", "t", 1, "下载格式, 1:html, 2:PDF文档, 3:epub, 4:markdown笔记")
}
