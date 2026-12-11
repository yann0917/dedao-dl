package cmd

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	jsoniter "github.com/json-iterator/go"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"

	"github.com/yann0917/dedao-dl/cmd/app"
	"github.com/yann0917/dedao-dl/config"
	ima "github.com/yann0917/ima-go"
	"github.com/yann0917/dedao-dl/services"
	"github.com/yann0917/dedao-dl/utils"
)

const imaArticleAppID = "1632426125495894021"

// imaSendInterval 批量发送逐篇固定间隔（严格串行，无并发）
const imaSendInterval = time.Second

var (
	imaKBName       string
	imaSendAsNote   bool
	imaNoteFolder   string
	imaAllowDup     bool
	imaResend       bool
	imaArticleEnID  string
	imaClassEnID    string
	imaArticleAType int
)

var imaCmd = &cobra.Command{
	Use:   "ima",
	Short: "把文稿发送到 ima 知识库/笔记",
	Long: `使用 dedao-dl ima 把得到文稿发送到 ima 知识库或笔记。

需要 ima 凭证（优先级：config.json → 环境变量 IMA_OPENAPI_CLIENTID/IMA_OPENAPI_APIKEY → ~/.config/ima/）。
凭证获取：https://ima.qq.com/agent-interface
注意：ima 接口不支持创建知识库，请先在 ima 客户端里创建目标知识库。

示例：
  dedao-dl ima ls                                 # 列出可添加的知识库
  dedao-dl ima send --kb 学习笔记 -e 文章enid -t 2    # 单篇听书文稿发到知识库
  dedao-dl ima send --kb 学习笔记 -c 课程enid        # 整门课程文稿批量发到知识库
  dedao-dl ima send --note -e 文章enid -t 1         # 单篇课程文稿发为笔记`,
	Args: cobra.NoArgs,
}

var imaHistoryCmd = &cobra.Command{
	Use:     "history",
	Short:   "查看 ima 发送记录",
	Args:    cobra.NoArgs,
	PreRunE: AuthFunc,
	RunE: func(cmd *cobra.Command, args []string) error {
		records := config.Instance.GetAllImaSendRecords()
		if len(records) == 0 {
			fmt.Println("暂无发送记录。")
			return nil
		}
		if outputJSON {
			return printJSON(records)
		}
		table := tablewriter.NewWriter(os.Stdout)
		table.Header([]string{"#", "时间", "标题", "目标", "位置", "文件名 / 引用 ID"})
		for i, record := range records {
			location := record.DestName
			if record.Target == "kb" && record.FileName != "" {
				location = fmt.Sprintf("%s（%s）", record.DestName, record.DestID)
			}
			ref := record.RefID
			if record.FileName != "" {
				ref = record.FileName
			}
			table.Append([]string{
				strconv.Itoa(i + 1),
				time.Unix(record.SentAt, 0).Format("2006-01-02 15:04"),
				record.Title,
				map[string]string{"kb": "知识库", "note": "笔记"}[record.Target],
				location,
				ref,
			})
		}
		table.Render()
		return nil
	},
}

var imaListCmd = &cobra.Command{Use: "ls",
	Short:   "列出有权添加内容的知识库",
	Args:    cobra.NoArgs,
	PreRunE: AuthFunc,
	RunE: func(cmd *cobra.Command, args []string) error {
		client, err := newImaClient()
		if err != nil {
			return err
		}
		list, err := client.ListAddableKnowledgeBases(context.Background())
		if err != nil {
			return err
		}
		if len(list) == 0 {
			fmt.Println("暂无可添加内容的知识库，请先在 ima 客户端创建。")
			return nil
		}
		if outputJSON {
			return printJSON(list)
		}
		table := tablewriter.NewWriter(os.Stdout)
		table.Header([]string{"#", "知识库名称", "ID"})
		for i, kb := range list {
			table.Append([]string{strconv.Itoa(i + 1), kb.Name, kb.ID})
		}
		table.Render()
		return nil
	},
}

var imaSendCmd = &cobra.Command{
	Use:   "send",
	Short: "发送文稿到知识库或笔记",
	Long: `发送单篇文稿或整门课程文稿到 ima。

发送目标二选一：
  --kb <名称或ID>   发送到知识库（文稿以 Markdown 文件入库名称）
  --note            发送为 ima 笔记

范围二选一：
  -e <文章enid> -t <1|2>   单篇文稿（1-课程文稿，2-听书文稿）
  -c <课程enid>            整门课程文稿批量发送

发送成功的文稿会记录在本地（dedao-dl ima history 查看），再次发送时自动跳过，
加 --resend 忽略记录强制重发。`,
	Args:    cobra.NoArgs,
	PreRunE: AuthFunc,
	RunE: func(cmd *cobra.Command, args []string) error {
		if imaKBName != "" && imaSendAsNote {
			return fmt.Errorf("--kb 与 --note 只能二选一")
		}
		if imaKBName == "" && !imaSendAsNote {
			return fmt.Errorf("请指定发送目标：--kb <知识库名称或ID> 或 --note")
		}
		if (imaArticleEnID == "") == (imaClassEnID == "") {
			return fmt.Errorf("请指定发送范围：-e <文章enid> 单篇发送 或 -c <课程enid> 整课批量发送")
		}

		client, err := newImaClient()
		if err != nil {
			return err
		}
		ctx := context.Background()

		sendTarget := "note"
		if imaKBName != "" {
			sendTarget = "kb"
		}

		var destID, destName string
		if imaKBName != "" {
			if imaNoteFolder != "" {
				return fmt.Errorf("--note-folder 仅在 --note 时生效")
			}
			kb, err := client.ResolveKnowledgeBase(ctx, imaKBName)
			if err != nil {
				return err
			}
			destID = kb.ID
			destName = kb.Name
			fmt.Printf("目标知识库：%s\n", kb.Name)
		} else {
			destName = "笔记"
			if imaNoteFolder != "" {
				notebook, err := client.ResolveOrCreateNotebook(ctx, imaNoteFolder)
				if err != nil {
					return err
				}
				destID = notebook.ID
				destName = notebook.Name
				fmt.Printf("发送目标：ima 笔记（笔记本「%s」，不存在时已自动创建）\n", notebook.Name)
			} else {
				fmt.Println("发送目标：ima 笔记")
			}
		}

		if imaArticleEnID != "" {
			if imaArticleAType != 1 && imaArticleAType != 2 {
				return fmt.Errorf("-t 仅支持 1(课程文稿) 或 2(听书文稿)")
			}
			return imaSendSingle(ctx, client, sendTarget, destID, destName, imaArticleEnID, imaArticleAType)
		}
		return imaSendCourse(ctx, client, sendTarget, destID, destName, imaClassEnID)
	},
}

func init() {
	rootCmd.AddCommand(imaCmd)
	imaCmd.AddCommand(imaListCmd)
	imaCmd.AddCommand(imaSendCmd)

	imaSendCmd.Flags().StringVar(&imaKBName, "kb", "", "目标知识库名称或 ID")
	imaSendCmd.Flags().BoolVar(&imaSendAsNote, "note", false, "发送为 ima 笔记（与 --kb 二选一）")
	imaSendCmd.Flags().StringVar(&imaNoteFolder, "note-folder", "", "笔记归档笔记本名称或 ID（--note 时生效，不存在时自动创建）")
	imaSendCmd.Flags().BoolVar(&imaAllowDup, "allow-duplicate", false, "知识库存在同名文件时追加时间戳保留副本")
	imaSendCmd.Flags().BoolVar(&imaResend, "resend", false, "忽略同步记录，重新发送")
	imaSendCmd.Flags().StringVarP(&imaArticleEnID, "articleEnID", "e", "", "文章enid（单篇发送）")
	imaSendCmd.Flags().StringVarP(&imaClassEnID, "classEnID", "c", "", "课程enid（整课批量发送）")
	imaSendCmd.Flags().IntVarP(&imaArticleAType, "aType", "t", 1, "文稿类型：1-课程文稿，2-听书文稿（单篇发送时生效）")

	imaCmd.AddCommand(imaHistoryCmd)
}

func newImaClient() (*ima.Client, error) {
	clientID, apiKey := config.Instance.ImaCredentials()
	cred, err := ima.ResolveCredentials(clientID, apiKey)
	if err != nil {
		return nil, err
	}
	return ima.NewClient(cred), nil
}

// imaArticleMarkdown 抓取单篇文稿并转为 Markdown（类型不符时自动回退）
func imaArticleMarkdown(enid string, aType int) (title, markdown string, err error) {
	service := config.Instance.ActiveUserService()
	primary, secondary := aType, (3 - aType)
	info, infoErr := service.ArticleInfo(enid, primary)
	if infoErr != nil {
		info2, err2 := service.ArticleInfo(enid, secondary)
		if err2 != nil {
			return "", "", infoErr
		}
		info = info2
	}
	title = info.ArticleInfo.Title

	detail, err := service.ArticleDetail(info.DdArticleToken, imaArticleAppID)
	if err != nil {
		return "", "", err
	}
	var contents []services.Content
	if err = jsoniter.UnmarshalFromString(detail.Content, &contents); err != nil {
		return "", "", err
	}
	return title, app.ContentsToMarkdown(contents), nil
}

func imaSendSingle(ctx context.Context, client *ima.Client, target, destID, destName, articleEnID string, aType int) error {
	if !imaResend {
		if record, exists := config.Instance.GetImaSendRecord(articleEnID, target, destID); exists {
			return fmt.Errorf("该文稿已于 %s 同步到「%s」（dedao-dl ima history 可查记录），加 --resend 可重新发送",
				time.Unix(record.SentAt, 0).Format("2006-01-02 15:04"), record.DestName)
		}
	}

	title, markdown, err := imaArticleMarkdown(articleEnID, aType)
	if err != nil {
		return err
	}

	start := time.Now()
	record := &config.ImaSendRecord{
		Enid:     articleEnID,
		Title:    title,
		Target:   target,
		DestID:   destID,
		DestName: destName,
		SentAt:   time.Now().Unix(),
	}

	if target == "kb" {
		fileName, mediaID, err := client.UploadMarkdown(ctx, destID, utils.FileName(title, "md"), markdown, imaAllowDup)
		if err != nil {
			return err
		}
		record.RefID = mediaID
		record.FileName = fileName
		if err := config.Instance.SetImaSendRecord(record); err != nil {
			fmt.Printf("（发送记录写入失败，不影响已发送内容：%v）\n", err)
		}
		fmt.Printf("已发送到知识库：【%s】(%s)\n", fileName, time.Since(start).Round(time.Millisecond))
		return nil
	}

	noteID, err := client.ImportDoc(ctx, imaNoteContent(title, markdown), destID)
	if err != nil {
		return err
	}
	record.RefID = noteID
	if err := config.Instance.SetImaSendRecord(record); err != nil {
		fmt.Printf("（发送记录写入失败，不影响已发送内容：%v）\n", err)
	}
	fmt.Printf("已保存为 ima 笔记：【%s】(%s)\n", title, time.Since(start).Round(time.Millisecond))
	return nil
}

func imaSendCourse(ctx context.Context, client *ima.Client, target, destID, destName, courseEnID string) error {
	service := config.Instance.ActiveUserService()
	courseInfo, err := service.CourseInfo(courseEnID)
	if err != nil {
		return err
	}
	courseName := courseInfo.ClassInfo.Name

	count := courseInfo.ClassInfo.CurrentArticleCount
	if count == 0 {
		count = courseInfo.ClassInfo.PhaseNum
	}
	list, err := app.ArticleListByEnId(courseEnID, count, "")
	if err != nil {
		return err
	}
	if len(list.List) == 0 {
		return fmt.Errorf("课程「%s」没有可发送的文稿", courseName)
	}

	fmt.Printf("课程「%s」共 %d 篇文稿，开始逐篇发送…\n", courseName, len(list.List))

	// 默认跳过已同步过的文稿
	pending := make([]services.ArticleIntro, 0, len(list.List))
	skippedByRecord := 0
	for _, article := range list.List {
		if !imaResend {
			if record, exists := config.Instance.GetImaSendRecord(article.Enid, target, destID); exists {
				skippedByRecord++
				fmt.Printf("已同步过，跳过：%s（%s 同步到「%s」）\n", article.Title, time.Unix(record.SentAt, 0).Format("01-02 15:04"), record.DestName)
				continue
			}
		}
		pending = append(pending, article)
	}
	if len(pending) == 0 {
		fmt.Printf("\n全部 %d 篇文稿都已同步过，未重新发送（加 --resend 可强制重发）。\n", skippedByRecord)
		return nil
	}

	// 知识库批量发送前统一重名预检（只查待发送的）
	if target == "kb" {
		names := make([]string, 0, len(pending))
		for _, article := range pending {
			names = append(names, imaOrderedFileName(article.Title, article.OrderNum, len(list.List)))
		}
		duplicated, err := client.CheckRepeatedNames(ctx, destID, names)
		if err != nil {
			return err
		}
		if len(duplicated) > 0 && !imaAllowDup {
			return fmt.Errorf("知识库中已存在同名文件：%s。可加 --allow-duplicate 保留副本重试", strings.Join(duplicated, "、"))
		}
	}

	completed, failed := 0, 0
	for i, article := range pending {
		current := i + 1
		fmt.Printf("正在发送（%d/%d）：%s … ", current, len(pending), article.Title)

		title, markdown, err := imaArticleMarkdown(article.Enid, 1)
		if err != nil {
			failed++
			fmt.Printf("获取文稿失败：%v\n", err)
			continue
		}

		record := &config.ImaSendRecord{
			Enid:     article.Enid,
			Title:    title,
			Target:   target,
			DestID:   destID,
			DestName: destName,
			SentAt:   time.Now().Unix(),
		}

		sendErr := ima.RetryOnRateLimit(func() error {
			if target == "kb" {
				fileName := imaOrderedFileName(title, article.OrderNum, len(list.List))
				mediaID, finalName, err := client.UploadMarkdown(ctx, destID, fileName, markdown, imaAllowDup)
				if err != nil {
					return err
				}
				record.RefID = mediaID
				record.FileName = finalName
				return nil
			}
			noteID, err := client.ImportDoc(ctx, imaNoteContent(title, markdown), destID)
			if err != nil {
				return err
			}
			record.RefID = noteID
			return nil
		}, func(wait time.Duration, attempt, maxAttempts int) {
			fmt.Printf("\n  触发 ima 频控，等待 %s 后自动重试（%d/%d）… ", wait, attempt, maxAttempts)
		})
		if sendErr != nil {
			failed++
			fmt.Printf("失败：%v\n", sendErr)
			continue
		}
		if err := config.Instance.SetImaSendRecord(record); err != nil {
			fmt.Printf("（记录写入失败：%v）", err)
		}
		completed++
		fmt.Println("完成")
		// 严格串行 + 每篇固定间隔，避免触发 ima 频控（110021）与得到侧风控
		time.Sleep(imaSendInterval)
	}

	if failed > 0 {
		fmt.Printf("\n发送完成：成功 %d 篇，已同步过跳过 %d 篇，失败 %d 篇。\n", completed, skippedByRecord, failed)
		return fmt.Errorf("有 %d 篇文稿发送失败", failed)
	}
	fmt.Printf("\n发送完成：成功 %d 篇，已同步过跳过 %d 篇。\n", completed, skippedByRecord)
	return nil
}

// imaSendNote 发送为 ima 笔记：标题写入正文首行（ima 笔记标题取自首个一级标题）
func imaNoteContent(title, markdown string) string {
	content := markdown
	if !strings.HasPrefix(strings.TrimSpace(content), "# ") {
		content = fmt.Sprintf("# %s\n\n%s", title, content)
	}
	return content
}

// imaOrderedFileName 批量发送时加序号前缀保持课程顺序
func imaOrderedFileName(title string, orderNum, totalCount int) string {
	name := utils.FileName(title, "md")
	if orderNum > 0 && totalCount > 1 {
		name = fmt.Sprintf("%03d.%s", orderNum, name)
	}
	return name
}
