package app

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	jsoniter "github.com/json-iterator/go"
	"github.com/yann0917/dedao-dl/config"
	"github.com/yann0917/dedao-dl/downloader"
	"github.com/yann0917/dedao-dl/services"
	"github.com/yann0917/dedao-dl/utils"
)

var OutputDir = "output"

var (
	courseDelayMin = 1 * time.Second
	courseDelayMax = 3 * time.Second
)

// SetCourseSubsectionDelay 覆盖小节间随机延迟；负值表示不修改对应项，
// max 设为 0 禁用延迟，min 设为 0 去掉下界
func SetCourseSubsectionDelay(min, max time.Duration) {
	if min >= 0 {
		courseDelayMin = min
	}
	if max >= 0 {
		courseDelayMax = max
	}
}

// courseSubsectionDelay 在两个小节之间随机停顿；downloaded=false 表示本小节
// 没有实际请求（文件已存在被跳过），不等待
func courseSubsectionDelay(downloaded bool) {
	min, max := courseDelayMin, courseDelayMax
	if max < min {
		min, max = max, min
	}
	if max <= 0 || !downloaded {
		return
	}
	time.Sleep(min + time.Duration(rand.Float64()*float64(max-min)))
}

type DeDaoDownloader interface {
	Download() error
}

type DownloadProgressFunc func(total, current, pct int, currentName string)

type DownloadLogFunc func(level, message string)

type CourseDownload struct {
	DownloadType int // 1:mp3, 2:PDF文档, 3:markdown文档
	ID           int
	EnID         string
	AID          int
	Title        string
	IsMerge      bool
	IsComment    bool
	IsOrder      bool
	ClassName    string
	// Force 强制重新下载音频，忽略已有文件。
	Force      bool
	ProgressCB DownloadProgressFunc
	LogCB      DownloadLogFunc
}

type OdobDownload struct {
	DownloadType int // 1:mp3, 2:PDF文档, 3:markdown文档
	ID           int
	EnID         string
	Title        string
	// Force 强制重新下载音频，忽略已有文件。
	Force      bool
	ProgressCB DownloadProgressFunc
	LogCB      DownloadLogFunc
}

type EBookDownload struct {
	DownloadType int // 1:html, 2:PDF文档, 3:epub
	ID           int
	EnID         string
	Title        string
	ProgressCB   DownloadProgressFunc
	LogCB        DownloadLogFunc
}

type EBookNotesDownload struct {
	DownloadType int // 1:html, 2:PDF文档, 3:epub, 4:读书笔记 markdown
	ID           int
	EnID         string
}

func calculateProgress(total, current int) int {
	if total <= 0 {
		if current > 0 {
			return 100
		}
		return 0
	}
	if current <= 0 {
		return 0
	}
	if current >= total {
		return 100
	}
	return int(float64(current) / float64(total) * 100)
}

func countDownloadableData(data []downloader.Datum) int {
	total := 0
	for _, item := range data {
		if item.IsCanDL {
			total++
		}
	}
	return total
}

func (d *CourseDownload) log(level, message string) {
	if d.LogCB != nil {
		d.LogCB(level, message)
	}
}

func (d *CourseDownload) report(total, current int, currentName string) {
	if d.ProgressCB != nil {
		d.ProgressCB(total, current, calculateProgress(total, current), currentName)
	}
}

func (d *OdobDownload) log(level, message string) {
	if d.LogCB != nil {
		d.LogCB(level, message)
	}
}

func (d *OdobDownload) report(total, current int, currentName string) {
	if d.ProgressCB != nil {
		d.ProgressCB(total, current, calculateProgress(total, current), currentName)
	}
}

func (d *EBookDownload) log(level, message string) {
	if d.LogCB != nil {
		d.LogCB(level, message)
	}
}

func (d *EBookDownload) report(total, current int, currentName string) {
	if d.ProgressCB != nil {
		d.ProgressCB(total, current, calculateProgress(total, current), currentName)
	}
}

func (d *CourseDownload) Download() error {
	var course *services.CourseInfo
	var err error

	d.log("info", "开始准备课程下载")

	if d.EnID != "" {
		course, err = getService().CourseInfo(d.EnID)
	} else if d.ID > 0 {
		course, err = CourseInfo(d.ID)
	} else {
		return errors.New("course ID or EnID is required")
	}

	if err != nil {
		return err
	}

	if d.Title == "" && course != nil {
		d.Title = course.ClassInfo.Name
	}
	d.report(1, 0, d.Title)
	d.log("info", "课程信息获取完成")

	switch d.DownloadType {
	case 1: // mp3
		d.log("info", "开始准备课程音频下载")
		enid := course.ClassInfo.Enid
		count := course.ClassInfo.CurrentArticleCount
		if count == 0 {
			count = course.ClassInfo.PhaseNum
		}

		articles, err := ArticleListByEnId(enid, count, "")
		if err != nil {
			return err
		}
		downloadData := extractDownloadData(course, articles, d.AID, d.IsOrder)
		total := countDownloadableData(downloadData.Data)
		errs := make([]error, 0)

		path, err := utils.Mkdir(OutputDir, utils.FileName(course.ClassInfo.Name, ""), "MP3")
		if err != nil {
			return err
		}
		d.log("info", "课程音频输出目录已创建："+path)

		progressName := course.ClassInfo.Enid
		if progressName == "" {
			progressName = utils.FileName(course.ClassInfo.Name, "")
		}
		progress, err := downloader.NewProgressStore(filepath.Dir(path), progressName)
		if err != nil {
			return err
		}
		done, failedBefore := progress.Count()
		d.log("info", fmt.Sprintf("进度记录：%s（已完成 %d，失败 %d）", progress.Path(), done, failedBefore))
		for i := range downloadData.Data {
			downloadData.Data[i].Progress = progress
			downloadData.Data[i].Force = d.Force
		}

		current := 0
		completed, skipped, failed := 0, 0, 0
		for _, datum := range downloadData.Data {
			if !datum.IsCanDL {
				d.log("warning", "跳过不可下载内容："+datum.Title)
				continue
			}
			d.log("info", "开始下载："+datum.Title)
			stream := datum.Enid
			wasSkipped, err := downloader.Download(datum, stream, path)
			if err != nil {
				failed++
				d.log("error", "下载失败："+datum.Title+"，"+err.Error())
				errs = append(errs, err)
				courseSubsectionDelay(true) // 失败也节流：连续请求失败可能已触发风控
				continue
			}
			current++
			if wasSkipped {
				skipped++
				d.log("info", "已存在，跳过："+datum.Title)
			} else {
				completed++
				d.log("info", "下载完成："+datum.Title)
			}
			d.report(total, current, datum.Title)
			courseSubsectionDelay(!wasSkipped)
		}
		d.log("info", fmt.Sprintf("课程下载汇总：完成 %d，跳过 %d，失败 %d", completed, skipped, failed))
		if len(errs) > 0 {
			return fmt.Errorf("有 %d 个内容下载失败，首个错误: %w", len(errs), errs[0])
		}
	case 2:
		// 下载 PDF
		path, err := utils.Mkdir(OutputDir, utils.FileName(course.ClassInfo.Name, ""), "PDF")
		if err != nil {
			return err
		}
		d.ClassName = course.ClassInfo.Name
		d.log("info", "开始生成课程 PDF，输出目录："+path)
		if err := DownloadPdfCourse(d, course, path); err != nil {
			return err
		}
	case 3:
		// 下载 Markdown
		path, err := utils.Mkdir(OutputDir, utils.FileName(course.ClassInfo.Name, ""), "MD")
		if err != nil {
			return err
		}
		d.ClassName = course.ClassInfo.Name
		d.log("info", "开始生成课程 Markdown，输出目录："+path)
		if err := DownloadMarkdownCourse(d, course, path); err != nil {
			return err
		}
	}
	d.report(1, 1, d.Title)
	return nil

}

func (d *OdobDownload) Download() error {
	fileName := "每天听本书"
	d.log("info", "开始准备听书下载")
	article, aliasID, err := d.resolveTarget()
	if err != nil {
		return err
	}
	if article != nil && article.Title != "" {
		fileName = article.Title
	}
	if d.Title == "" {
		d.Title = fileName
	}
	audioID := article.ID
	if audioID <= 0 {
		audioID = d.ID
	}
	d.report(1, 0, d.Title)

	switch d.DownloadType {
	case 1:
		d.log("info", "开始准备听书音频下载")
		downloadData := downloader.Data{
			Title: fileName,
		}
		downloadData.Type = "audio"
		downloadData.Data = extractOdobDownloadData(audioID, article)
		total := countDownloadableData(downloadData.Data)
		errs := make([]error, 0)
		path, err := utils.Mkdir(OutputDir, utils.FileName(fileName, ""), "MP3")
		if err != nil {
			return err
		}
		d.log("info", "听书音频输出目录已创建："+path)

		progressName := ""
		if article != nil {
			progressName = article.Enid
		}
		if progressName == "" {
			progressName = d.EnID
		}
		if progressName == "" {
			progressName = utils.FileName(fileName, "")
		}
		progress, err := downloader.NewProgressStore(filepath.Dir(path), progressName)
		if err != nil {
			return err
		}
		done, failedBefore := progress.Count()
		d.log("info", fmt.Sprintf("进度记录：%s（已完成 %d，失败 %d）", progress.Path(), done, failedBefore))
		for i := range downloadData.Data {
			downloadData.Data[i].Progress = progress
			downloadData.Data[i].Force = d.Force
		}

		current := 0
		completed, skipped, failed := 0, 0, 0
		for _, datum := range downloadData.Data {
			if !datum.IsCanDL {
				d.log("warning", "跳过不可下载内容："+datum.Title)
				continue
			}
			d.log("info", "开始下载："+datum.Title)
			stream := datum.Enid
			wasSkipped, err := downloader.Download(datum, stream, path)
			if err != nil {
				failed++
				d.log("error", "下载失败："+datum.Title+"，"+err.Error())
				errs = append(errs, err)
				courseSubsectionDelay(true) // 失败也节流：连续请求失败可能已触发风控
				continue
			}
			current++
			if wasSkipped {
				skipped++
				d.log("info", "已存在，跳过："+datum.Title)
			} else {
				completed++
				d.log("info", "下载完成："+datum.Title)
			}
			d.report(total, current, datum.Title)
			courseSubsectionDelay(!wasSkipped)
		}
		d.log("info", fmt.Sprintf("听书下载汇总：完成 %d，跳过 %d，失败 %d", completed, skipped, failed))
		if len(errs) > 0 {
			return fmt.Errorf("有 %d 个内容下载失败，首个错误: %w", len(errs), errs[0])
		}
	case 2:
		path, err := utils.Mkdir(OutputDir, utils.FileName(fileName, ""), "PDF")
		if err != nil {
			return err
		}
		d.log("info", "开始生成听书文稿 PDF："+fileName)
		content, err2 := getArticleDetail(aliasID)
		if err2 != nil {
			return err2
		}
		res := ContentsToMarkdown(content)
		if err := utils.Md2Pdf(path, article.Title, []byte(res)); err != nil {
			return err
		}
		d.report(1, 1, article.Title)
		d.log("info", "听书文稿 PDF 生成完成："+article.Title)
		return nil

	case 3:
		// 下载 Markdown
		path, err := utils.Mkdir(OutputDir, utils.FileName(fileName, ""), "MD")
		if err != nil {
			return err
		}
		d.log("info", "开始生成听书文稿 Markdown："+fileName)
		if err := DownloadMarkdownAudioBook(aliasID, path, article); err != nil {
			return err
		}
	}
	d.report(1, 1, d.Title)
	return nil
}

// resolveTarget resolves odob resource from id/topic_id_str/audio_id without relying on bookshelf listing.
func (d *OdobDownload) resolveTarget() (article *services.Course, aliasID string, err error) {
	if d.ID > 0 {
		article = config.Instance.GetCourseCache(CateAudioBook, d.ID)
	}

	if article != nil {
		if article.AudioDetail != nil {
			aliasID = article.AudioDetail.AliasID
		}
		if aliasID == "" && len(article.OdobGroupExtInfo.OdobAliasList) > 0 {
			aliasID = article.OdobGroupExtInfo.OdobAliasList[0]
		}
	}

	// For non-numeric input, first treat it as topic_id_str and resolve audio_id.
	if d.EnID != "" {
		detail, detailErr := getService().AudioDetailAlias(d.EnID)
		if detailErr != nil {
			return nil, "", fmt.Errorf("通过 topic_id_str 获取听书详情失败: %w", detailErr)
		}
		if detail == nil {
			return nil, "", errors.New("通过 topic_id_str 获取听书详情失败: 返回为空")
		}

		aliasID = detail.AliasID
		if aliasID == "" {
			return nil, "", errors.New("听书详情中未返回 alias_id")
		}

		info, infoErr := OdobArticleInfo(aliasID)
		if infoErr != nil {
			return nil, "", fmt.Errorf("通过 alias_id 获取文章信息失败: %w", infoErr)
		}
		if info == nil {
			return nil, "", errors.New("通过 alias_id 获取文章信息失败: 返回为空")
		}

		if article == nil {
			article = buildOdobCourseFromArticleInfo(info, aliasID, d.ID)
		}
		if article != nil {
			if article.Enid == "" {
				article.Enid = d.EnID
			}
			if article.Title == "" || article.Title == "每天听本书" {
				article.Title = detail.Title
			}
			article.HasPlayAuth = article.HasPlayAuth || detail.HasPlayAuth
			if article.AudioDetail == nil {
				article.AudioDetail = &services.Audio{}
			}
			if article.AudioDetail.MP3PlayURL == "" {
				article.AudioDetail.MP3PlayURL = detail.MP3PlayURL
			}
			if article.AudioDetail.Size == 0 {
				article.AudioDetail.Size = detail.Size
			}
			if article.AudioDetail.Duration == 0 {
				article.AudioDetail.Duration = detail.Duration
			}
			if article.AudioDetail.TopicEncodeID == "" {
				article.AudioDetail.TopicEncodeID = d.EnID
			}
			article.AudioDetail.AliasID = aliasID
		}
		return article, aliasID, nil
	}

	// Fallback to list/cache matching for ID/enid (if available).
	if article == nil || aliasID == "" {
		list, listErr := CourseList(CateAudioBook)
		if listErr == nil && list != nil {
			for _, course := range list.List {
				if (d.ID > 0 && course.ID == d.ID) || (d.EnID != "" && course.Enid == d.EnID) {
					c := course
					article = &c
					if article.AudioDetail != nil {
						aliasID = article.AudioDetail.AliasID
					}
					if aliasID == "" && len(article.OdobGroupExtInfo.OdobAliasList) > 0 {
						aliasID = article.OdobGroupExtInfo.OdobAliasList[0]
					}
					break
				}
			}
		}
	}

	// Directly resolve alias by detail_id to support non-bookshelf resources.
	if aliasID == "" && d.ID > 0 {
		if info, infoErr := getService().ArticleInfo(strconv.Itoa(d.ID), 1); infoErr == nil && info != nil {
			aliasID = info.Audio.AliasID
			if aliasID == "" && len(info.ArticleInfo.AudioAliasIds) > 0 {
				aliasID = info.ArticleInfo.AudioAliasIds[0]
			}
			if aliasID != "" {
				if article == nil {
					article = buildOdobCourseFromArticleInfo(info, aliasID, d.ID)
				}
				return article, aliasID, nil
			}
		}
	}

	if article == nil && d.EnID != "" {
		article = &services.Course{
			ID:    d.ID,
			Enid:  d.EnID,
			Title: d.EnID,
			Type:  13,
		}
	}

	return article, aliasID, nil
}

func buildOdobCourseFromArticleInfo(info *services.ArticleInfo, aliasID string, fallbackID int) *services.Course {
	courseID := fallbackID
	if courseID <= 0 {
		courseID = info.ClassID
	}
	title := info.ArticleTitle
	if title == "" {
		title = info.ClassTitle
	}
	if title == "" {
		title = "每天听本书"
	}

	return &services.Course{
		ID:          courseID,
		ClassID:     info.ClassID,
		Enid:        info.Audio.TopicEncodeID,
		Title:       title,
		Type:        13,
		HasPlayAuth: info.Audio.HasPlayAuth || info.IsBuy == 1,
		AudioDetail: &services.Audio{
			AudioID:       aliasID,
			AliasID:       aliasID,
			TopicEncodeID: info.Audio.TopicEncodeID,
			MP3PlayURL:    info.Audio.MP3PlayURL,
			Size:          info.Audio.Size,
			Duration:      info.Audio.Duration,
		},
	}
}

func (d *EBookDownload) Download() error {
	var detail *services.EbookDetail
	var err error

	d.log("info", "开始准备电子书下载")

	if d.EnID != "" {
		detail, err = EbookDetailByEnID(d.EnID)
	} else if d.ID > 0 {
		detail, err = EbookDetail(d.ID)
	} else {
		return errors.New("必须提供电子书 ID 或 EnID")
	}

	if err != nil {
		return err
	}
	if d.Title == "" {
		if detail.Title != "" {
			d.Title = detail.Title
		} else {
			d.Title = detail.OperatingTitle
		}
	}
	return downloadEBook(detail, d)
}

func downloadEBook(detail *services.EbookDetail, d *EBookDownload) error {
	title := strconv.Itoa(detail.ID) + "_"
	if detail.Title != "" {
		title += detail.Title
	} else if detail.OperatingTitle != "" {
		title += detail.OperatingTitle
	}

	title += "_" + detail.BookAuthor
	d.report(4, 1, "获取电子书详情")
	d.log("info", "电子书详情获取完成："+title)
	info, svgContent, err := EbookPage(detail.Enid)
	if err != nil {
		return err
	}
	d.report(4, 2, "拉取电子书页面")
	d.log("info", "电子书页面抓取完成")
	sort.Sort(svgContent)

	switch d.DownloadType {
	case 1:
		d.log("info", "开始生成 HTML 文件")
		if err = utils.Svg2Html(title, svgContent, info.BookInfo.Toc); err != nil {
			return err
		}
		d.report(4, 4, title)

	case 2:
		d.log("info", "开始生成 PDF 文件")
		if err = utils.Svg2Pdf(title, svgContent, info.BookInfo.Toc); err != nil {
			return err
		}
		d.report(4, 4, title)

	case 3:
		var opts utils.EpubOptions
		opts.Title = title
		opts.Author = detail.BookAuthor
		opts.Description = detail.BookIntro
		opts.Toc = info.BookInfo.Toc

		d.report(4, 3, "生成 EPUB")
		d.log("info", "开始生成 EPUB 文件")
		if err = utils.Svg2Epub(title, svgContent, opts); err != nil {
			return err
		}
		d.report(4, 4, title)
	}

	// 各格式成功生成后清掉本书的页面缓存：内容已写入输出文件，留着只占磁盘。
	// 失败路径在 switch 内已 return err，走到这里即成功
	if d.DownloadType >= 1 && d.DownloadType <= 3 {
		if clearErr := services.ClearBookCache(detail.Enid); clearErr != nil {
			fmt.Printf("Warning: Failed to clear book cache: %v\n", clearErr)
		}
	}

	d.log("info", "电子书下载完成："+title)
	return err
}

func Download(downloader DeDaoDownloader) error {
	return downloader.Download()
}

// 生成下载数据
func extractDownloadData(course *services.CourseInfo, articles *services.ArticleList, aid int, isOrder bool) downloader.Data {

	downloadData := downloader.Data{
		Title: course.ClassInfo.Name,
	}

	if course.HasAudio() {
		downloadData.Type = "audio"
		downloadData.Data = extractCourseDownloadData(articles, aid, isOrder)
	}

	return downloadData
}

// 生成课程下载数据
func extractCourseDownloadData(articles *services.ArticleList, aid int, isOrder bool) []downloader.Datum {
	data := downloader.EmptyData
	if articles == nil {
		return data
	}

	audioData := make([]*downloader.Datum, 0)
	for _, article := range articles.List {
		if aid > 0 && article.ID != aid {
			continue
		}

		if article.Audio != nil && article.Audio.MP3PlayURL != "" && len(article.AudioAliasIds) > 0 {
			var urls []downloader.URL
			key := article.Enid
			streams := map[string]downloader.Stream{
				key: {
					URLs:    urls,
					Size:    article.Audio.Size,
					Quality: key,
				},
			}
			isCanDL := true
			if len(article.Audio.AliasID) == 0 {
				isCanDL = false
			}
			name := article.Title
			if isOrder {
				name = fmt.Sprintf("%03d.%s", article.OrderNum, name)
			}
			datum := &downloader.Datum{
				ID:        article.ID,
				Enid:      article.Enid,
				ClassEnid: article.ClassEnid,
				ClassID:   article.ClassID,
				Title:     name,
				IsCanDL:   isCanDL,
				M3U8URL:   article.Audio.MP3PlayURL,
				Streams:   streams,
				Type:      "audio",
				Duration:  article.Audio.Duration,
			}

			audioData = append(audioData, datum)
		}

	}

	for _, d := range audioData {
		data = append(data, *d)
	}
	return data
}

// 生成 AudioBook 下载数据
func extractOdobDownloadData(aid int, article *services.Course) []downloader.Datum {
	data := downloader.EmptyData
	audioData := make([]*downloader.Datum, 0)
	var aliasID string
	if article.AudioDetail != nil {
		aliasID = article.AudioDetail.AliasID
	}
	topicIDStr := article.Enid
	if topicIDStr == "" && article.AudioDetail != nil {
		topicIDStr = article.AudioDetail.TopicEncodeID
	}

	if article.Type == 13 {
		var urls []downloader.URL
		key := topicIDStr
		if key == "" {
			key = aliasID
		}
		audioSize := 0
		audioDuration := 0
		if article.AudioDetail != nil {
			audioSize = article.AudioDetail.Size
			audioDuration = article.AudioDetail.Duration
		}
		streams := map[string]downloader.Stream{
			key: {
				URLs:    urls,
				Size:    audioSize,
				Quality: key,
			},
		}
		isCanDL := true
		if !article.HasPlayAuth {
			isCanDL = false
		}
		m3u8URL := ""
		if article.AudioDetail != nil {
			m3u8URL = article.AudioDetail.MP3PlayURL
		}
		if m3u8URL == "" && topicIDStr != "" {
			detail, err := getService().AudioDetailAlias(topicIDStr)
			if err != nil {
				fmt.Println(err)
				return nil
			}
			m3u8URL = detail.MP3PlayURL
			if audioDuration == 0 {
				audioDuration = detail.Duration
			}
			if aliasID == "" {
				aliasID = detail.AudioID
				if aliasID == "" {
					aliasID = detail.AliasID
				}
			}
			if article.Title == "" {
				article.Title = detail.Title
			}
			isCanDL = isCanDL && detail.HasPlayAuth
		}
		datum := &downloader.Datum{
			ID:       aid,
			Enid:     key,
			ClassID:  article.ClassID,
			Title:    article.Title,
			IsCanDL:  isCanDL,
			M3U8URL:  m3u8URL,
			Streams:  streams,
			Type:     "audio",
			Duration: audioDuration,
		}

		audioData = append(audioData, datum)

		for _, d := range audioData {
			data = append(data, *d)
		}
	} else if article.Type == 1013 {
		// 处理合集类型
		details, err := getService().TopicPkgOdobDetails(article.Enid)
		if err != nil {
			fmt.Println(err)
			return nil
		}

		if details == nil || len(details.OdobAudioDetailList) == 0 {
			return nil
		}

		// 遍历合集中的每个音频
		for i, audio := range details.OdobAudioDetailList {
			// 使用音频的 SourceID 作为 ID
			audioID := audio.SourceID

			key := audio.TopicEncodeID
			if key == "" {
				key = fmt.Sprintf("%s_%d", article.Enid, i)
			}

			streams := map[string]downloader.Stream{
				key: {
					URLs:    []downloader.URL{},
					Size:    audio.Size,
					Quality: key,
				},
			}

			isCanDL := true
			if !article.HasPlayAuth {
				isCanDL = false
			}

			// 直接使用 audio 对象中的 MP3PlayURL

			// 构建标题
			title := audio.Title
			if title == "" {
				title = fmt.Sprintf("音频_%d", i+1)
			}

			// 可以根据顺序添加序号
			orderNum := i + 1
			title = fmt.Sprintf("%s%03d.%s", audio.PackageTitle, orderNum, title)

			datum := &downloader.Datum{
				ID:       audioID,
				Enid:     key,
				ClassID:  article.ClassID,
				Title:    title,
				IsCanDL:  isCanDL,
				M3U8URL:  audio.MP3PlayURL,
				Streams:  streams,
				Type:     "audio",
				Duration: audio.Duration,
			}

			audioData = append(audioData, datum)
		}

		// 将数据添加到结果集
		for _, d := range audioData {
			data = append(data, *d)
		}
	}

	return data
}

func ContentsToMarkdown(contents []services.Content) (res string) {
	for _, content := range contents {
		switch content.Type {
		case "audio":
			title := strings.TrimRight(content.Title, ".mp3")
			res += utils.MarkdownHeader(1) + title + "\r\n\r\n"
		case "header":
			content.Text = strings.Trim(content.Text, " ")
			if len(content.Text) > 0 {
				res += utils.MarkdownHeader(content.Level) + content.Text + "\r\n\r\n"
			}
		case "blockquote":
			texts := strings.Split(content.Text, "\n")
			for _, text := range texts {
				res += "> " + text + "\r\n"
				res += "> \r\n"
			}
			res = strings.TrimRight(res, "> \r\n")
			res += "\r\n\r\n"
		case "paragraph":
			resP, err := paragraphToMarkDown(content.Contents)
			if err != nil {
				return
			}
			res += resP
		case "list":
			resL, err := listToMarkdown(content.Contents)
			if err != nil {
				return
			}
			res += resL
		case "elite": // 划重点
			res += utils.MarkdownHeader(2) + "划重点\r\n\r\n" + content.Text + "\r\n\r\n"

		case "image":
			res += "![" + content.URL + "](" + content.URL
			if content.Legend != "" {
				res += " \"" + content.Legend + "\""
			}
			res += ")" + "\r\n\r\n"
		case "label-group":
			res += utils.MarkdownHeader(2) + "`" + content.Text + "`" + "\r\n\r\n"
		}
	}

	res += "---\r\n"
	return
}

func paragraphToMarkDown(content interface{}) (res string, err error) {
	tmpJson, err := jsoniter.Marshal(content)
	if err != nil {
		return
	}
	cont := services.Contents{}
	err = jsoniter.Unmarshal(tmpJson, &cont)
	if err != nil {
		return
	}
	for _, item := range cont {
		subContent := strings.Trim(item.Text.Content, " ")
		link := utils.NormalizeMarkdownLink(item.Text.Link)
		switch item.Type {
		case "text":
			if item.Text.Bold {
				res += " **" + subContent + "** "
			} else if item.Text.Highlight {
				res += " *" + subContent + "* "
			} else if link != "" {
				res += "[" + subContent + "](" + link + ") "
			} else {
				res += subContent + " "
			}
		}
	}
	res = strings.Trim(res, " ")
	res = strings.Trim(res, "\r\n")
	res += "\r\n\r\n"
	return
}

func listToMarkdown(content interface{}) (res string, err error) {
	tmpJson, err := jsoniter.Marshal(content)
	if err != nil {
		return
	}
	var cont []services.Contents
	err = jsoniter.Unmarshal(tmpJson, &cont)
	if err != nil {
		return
	}

	for _, item := range cont {
		for _, item := range item {
			subContent := strings.Trim(item.Text.Content, " ")
			link := utils.NormalizeMarkdownLink(item.Text.Link)
			switch item.Type {
			case "text":
				if item.Text.Bold {
					res += "* **" + subContent + "** "
				} else if item.Text.Highlight {
					res += "* *" + subContent + "* "
				} else if link != "" {
					res += "* [" + subContent + "](" + link + ") "
				} else {
					res += "* " + subContent
				}
			}
		}
		res += "\r\n\r\n"
	}
	return
}

func articleCommentsToMarkdown(contents []services.ArticleComment) (res string) {
	res = utils.MarkdownHeader(2) + "热门留言\r\n\r\n"
	for _, content := range contents {
		res += content.NotesOwner.Name + "：" + content.Note + "\r\n\r\n"
		if content.CommentReply != "" {
			res += "> " + content.CommentReplyUser.Name + "(" + content.CommentReplyUser.Role + ") 回复：" + content.CommentReply + "\r\n\r\n"
		}
	}
	res += "---\r\n"
	return
}

func courseArticleDetailByEnid(articleEnid string) (detail *services.ArticleDetail, err error) {
	info, err := getService().ArticleInfo(articleEnid, 1)
	if err != nil {
		return
	}
	token := info.DdArticleToken
	appid := "1632426125495894021"
	detail, err = getService().ArticleDetail(token, appid)
	return
}

func DownloadMarkdownCourse(d *CourseDownload, course *services.CourseInfo, path string) error {
	enid := course.ClassInfo.Enid
	count := course.ClassInfo.CurrentArticleCount
	if count == 0 {
		count = course.ClassInfo.PhaseNum
	}
	list, err := ArticleListByEnId(enid, count, "")
	if err != nil {
		return err
	}
	total := 0
	for _, item := range list.List {
		if d.AID == 0 || item.ID == d.AID {
			total++
		}
	}
	name, fileName := "", ""
	mName, mFileName := "", ""
	if d.IsMerge {
		mName = utils.FileName(d.ClassName+"-合集", "md")
		mFileName = filepath.Join(path, mName)
		fmt.Printf("正在生成文件：【\033[37;1m%s\033[0m】\n", mFileName)
		d.log("info", "将额外生成课程 Markdown 合集："+mName)
	}
	current := 0
	for _, v := range list.List {
		if d.AID > 0 && v.ID != d.AID {
			continue
		}
		d.log("info", "开始处理文章："+v.Title)
		detail, err := courseArticleDetailByEnid(v.Enid)
		if err != nil {
			fmt.Println(err.Error())
			return err
		}

		var content []services.Content
		err = jsoniter.UnmarshalFromString(detail.Content, &content)
		if err != nil {
			return err
		}

		name = utils.FileName(v.Title, "md")
		if d.IsOrder {
			name = fmt.Sprintf("%03d.%s", v.OrderNum, name)
		}
		fileName = filepath.Join(path, name)
		fmt.Printf("正在生成文件：【\033[37;1m%s\033[0m】 ", name)
		_, exist, err := utils.FileSize(fileName)

		if err != nil {
			fmt.Printf("\033[31;1m%s\033[0m\n", "失败"+err.Error())
			return err
		}

		if exist {
			fmt.Printf("\033[33;1m%s\033[0m\n", "已存在")
			continue
		}

		res := ContentsToMarkdown(content)
		if d.IsComment {
			// 添加留言
			commentList, err := ArticleCommentList(v.Enid, "like", 1, 20)
			if err == nil {
				res += articleCommentsToMarkdown(commentList.List)
			}
		}

		f, err := os.OpenFile(fileName, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		if err != nil {
			fmt.Printf("\033[31;1m%s\033[0m\n", "失败"+err.Error())
			return err
		}
		_, err = f.WriteString(res)
		if err != nil {
			fmt.Printf("\033[31;1m%s\033[0m\n", "失败"+err.Error())
			return err
		}
		if err = f.Close(); err != nil {
			return err
		}
		fmt.Printf("\033[32;1m%s\033[0m\n", "完成")
		current++
		d.report(total, current, v.Title)
		d.log("info", "文章处理完成："+v.Title)
		courseSubsectionDelay(true)
		if d.IsMerge {
			f, err := os.OpenFile(mFileName, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
			if err != nil {
				fmt.Printf("\033[31;1m%s\033[0m\n", "合集失败"+err.Error())
				return err
			}
			_, err = f.WriteString(res)
			if err != nil {
				fmt.Printf("\033[31;1m%s\033[0m\n", "合集失败"+err.Error())
				return err
			}
			if err = f.Close(); err != nil {
				return err
			}
		}
	}
	if d.IsMerge {
		fmt.Printf("\033[32;1m%s\033[0m\n", "合集完成")
		d.log("info", "课程 Markdown 合集生成完成")
	}
	return nil
}

func DownloadPdfCourse(d *CourseDownload, course *services.CourseInfo, path string) error {
	enid := course.ClassInfo.Enid
	count := course.ClassInfo.CurrentArticleCount
	if count == 0 {
		count = course.ClassInfo.PhaseNum
	}
	list, err := ArticleListByEnId(enid, count, "")
	if err != nil {
		return err
	}
	total := 0
	for _, item := range list.List {
		if d.AID == 0 || item.ID == d.AID {
			total++
		}
	}
	name, fileName := "", ""
	// mName, mFileName := "", ""
	// if d.IsMerge {
	// 	mName = utils.FileName(d.ClassName+"-合集", "pdf")
	// 	mFileName = filepath.Join(path, mName)
	// 	fmt.Printf("正在生成文件：【\033[37;1m%s\033[0m】\n", mFileName)
	// }
	current := 0
	for _, v := range list.List {
		if d.AID > 0 && v.ID != d.AID {
			continue
		}
		d.log("info", "开始生成 PDF："+v.Title)
		detail, err := courseArticleDetailByEnid(v.Enid)
		if err != nil {
			fmt.Println(err.Error())
			return err
		}

		var content []services.Content
		err = jsoniter.UnmarshalFromString(detail.Content, &content)
		if err != nil {
			return err
		}

		name = utils.FileName(v.Title, "pdf")
		if d.IsOrder {
			name = fmt.Sprintf("%03d.%s", v.OrderNum, name)
		}
		fileName = filepath.Join(path, name)
		fmt.Printf("正在生成文件：【\033[37;1m%s\033[0m】 ", name)
		_, exist, err := utils.FileSize(fileName)

		if err != nil {
			fmt.Printf("\033[31;1m%s\033[0m\n", "失败"+err.Error())
			return err
		}

		if exist {
			fmt.Printf("\033[33;1m%s\033[0m\n", "已存在")
			continue
		}

		res := ContentsToMarkdown(content)
		if d.IsComment {
			// 添加留言
			commentList, err := ArticleCommentList(v.Enid, "like", 1, 20)
			if err == nil {
				res += articleCommentsToMarkdown(commentList.List)
			}
		}
		err = utils.Md2Pdf(path, name, []byte(res))
		if err != nil {
			return err
		}
		current++
		d.report(total, current, v.Title)
		d.log("info", "PDF 生成完成："+v.Title)
		courseSubsectionDelay(true)
		// 	f, err := os.OpenFile(fileName, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		// 	if err != nil {
		// 		fmt.Printf("\033[31;1m%s\033[0m\n", "失败"+err.Error())
		// 		return err
		// 	}
		// 	_, err = f.WriteString(res)
		// 	if err != nil {
		// 		fmt.Printf("\033[31;1m%s\033[0m\n", "失败"+err.Error())
		// 		return err
		// 	}
		// 	if err = f.Close(); err != nil {
		// 		return err
		// 	}
		// 	fmt.Printf("\033[32;1m%s\033[0m\n", "完成")
		// 	if d.IsMerge {
		// 		f, err := os.OpenFile(mFileName, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		// 		if err != nil {
		// 			fmt.Printf("\033[31;1m%s\033[0m\n", "合集失败"+err.Error())
		// 			return err
		// 		}
		// 		_, err = f.WriteString(res)
		// 		if err != nil {
		// 			fmt.Printf("\033[31;1m%s\033[0m\n", "合集失败"+err.Error())
		// 			return err
		// 		}
		// 		if err = f.Close(); err != nil {
		// 			return err
		// 		}
		// 	}
		// }
		// if d.IsMerge {
		// 	fmt.Printf("\033[32;1m%s\033[0m\n", "合集完成")
	}
	return nil
}

func DownloadMarkdownAudioBook(aliasID, path string, article *services.Course) error {
	if article != nil {
		fmt.Printf("开始生成听书 Markdown：%s\n", article.Title)
	}
	content, err2 := getArticleDetail(aliasID)
	if err2 != nil {
		return err2
	}

	name := utils.FileName(article.Title, "md")
	fileName := filepath.Join(path, name)
	fmt.Printf("正在生成文件：【\033[37;1m%s\033[0m】 ", name)
	_, exist, err := utils.FileSize(fileName)

	if err != nil {
		fmt.Printf("\033[31;1m%s\033[0m\n", "失败"+err.Error())
		return err
	}

	if exist {
		fmt.Printf("\033[33;1m%s\033[0m\n", "已存在")
		return nil
	}

	res := ContentsToMarkdown(content)

	f, err := os.OpenFile(fileName, os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		fmt.Printf("\033[31;1m%s\033[0m\n", "失败"+err.Error())
		return err
	}
	_, err = f.WriteString(res)
	if err != nil {
		fmt.Printf("\033[31;1m%s\033[0m\n", "失败"+err.Error())
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	fmt.Printf("\033[32;1m%s\033[0m\n", "完成")
	return nil
}

func getArticleDetail(aliasID string) (content []services.Content, err error) {

	if aliasID == "" {
		return nil, errors.New("ID 为空")
	}

	// 获取文章详情
	detail, err := OdobArticleDetail(aliasID)
	if err != nil {
		return nil, err
	}

	err = jsoniter.UnmarshalFromString(detail.Content, &content)
	if err != nil {
		return nil, err
	}

	return content, nil
}

// Download 电子书笔记下载实现
func (d *EBookNotesDownload) Download() error {
	var detail *services.EbookDetail
	var err error

	if d.EnID != "" {
		// 使用 EnID 获取电子书详情
		detail, err = EbookDetailByEnID(d.EnID)
	} else if d.ID > 0 {
		// 使用 ID 获取电子书详情
		detail, err = EbookDetail(d.ID)
	} else {
		return errors.New("必须提供电子书 ID 或 EnID")
	}

	if err != nil {
		return fmt.Errorf("获取电子书详情失败: %v", err)
	}

	// 创建输出目录
	outputDir := filepath.Join(OutputDir, "EbookNotes", "")
	if err = os.MkdirAll(outputDir, 0755); err != nil {
		return fmt.Errorf("创建输出目录失败: %v", err)
	}

	// 获取笔记列表
	service := config.Instance.ActiveUserService()
	if service == nil {
		return fmt.Errorf("服务未初始化")
	}

	noteList, err := service.EbookNoteList(detail.Enid)
	if err != nil {
		return fmt.Errorf("获取笔记列表失败: %v", err)
	}

	if len(noteList.List) == 0 {
		fmt.Println("该电子书暂无笔记")
		return nil
	}

	// 使用公共函数排序笔记
	sortedNotes := SortNotesByChapter(noteList.List, detail.CatalogList)

	// 使用公共函数创建章节映射器
	getChapterName := CreateChapterMapper(detail.CatalogList)

	// 生成 Markdown 文件
	return generateNotesMarkdown(detail, sortedNotes, getChapterName, outputDir)
}

// generateNotesMarkdown 生成笔记的 Markdown 文件
func generateNotesMarkdown(detail *services.EbookDetail, notes []services.EbookNote, getChapterName func(string) string, outputDir string) error {
	fileName := filepath.Join(outputDir, utils.FileName(detail.OperatingTitle+"-笔记", "md"))

	// 检查文件是否已存在
	if _, exist, err := utils.FileSize(fileName); err != nil {
		return fmt.Errorf("检查文件失败: %v", err)
	} else if exist {
		fmt.Printf("笔记文件已存在: %s\n", fileName)
		return nil
	}

	var markdown strings.Builder

	// 写入标题和元信息
	markdown.WriteString(fmt.Sprintf("# %s\n\n", detail.OperatingTitle))
	markdown.WriteString(fmt.Sprintf("**作者**: %s  \n", detail.BookAuthor))
	markdown.WriteString(fmt.Sprintf("**发布时间**: %s  \n\n", detail.PublishTime))
	markdown.WriteString(fmt.Sprintf("**生成时间**: %s  \n\n", time.Now().Format("2006-01-02 15:04:05")))
	markdown.WriteString("---\n\n")

	// 按章节组织笔记
	currentChapter := ""
	for _, note := range notes {
		// 使用公共函数获取章节信息
		chapter := GetChapterWithFallback(note, getChapterName, detail.CatalogList)

		// 如果章节发生变化，写入章节标题
		if chapter != currentChapter {
			currentChapter = chapter
			markdown.WriteString(fmt.Sprintf("## %s\n\n", currentChapter))
		}

		// 写入笔记内容
		markdown.WriteString(fmt.Sprintf("**创建时间**: %s  \n", FormatNoteTime(note.CreateTime)))
		markdown.WriteString(fmt.Sprintf("**状态**: %s  \n", GetNoteStatus(note)))

		if note.NoteTitle != "" {
			markdown.WriteString(fmt.Sprintf("**笔记标题**: %s  \n", note.NoteTitle))
		}

		// if note.Extra.BookStartPos > 0 && note.Extra.BookOffset > 0 {
		// 	markdown.WriteString(fmt.Sprintf("**位置**: %d-%d  \n", note.Extra.BookStartPos, note.Extra.BookOffset))
		// }

		// markdown.WriteString(fmt.Sprintf("**互动数据**: %s  \n\n", FormatNoteInteraction(note)))

		// 主要笔记内容
		if note.NoteLine != "" {
			markdown.WriteString(fmt.Sprintf("%s\n\n", note.NoteLine))
		}

		if note.Note != "" {
			markdown.WriteString(fmt.Sprintf("> **详细笔记**: %s\n\n", note.Note))
		}

		markdown.WriteString("---\n\n")
	}

	// 写入文件
	file, err := os.OpenFile(fileName, os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("创建文件失败: %v", err)
	}
	defer file.Close()

	_, err = file.WriteString(markdown.String())
	if err != nil {
		return fmt.Errorf("写入文件失败: %v", err)
	}

	fmt.Printf("笔记文件已生成: %s\n", fileName)
	return nil
}
