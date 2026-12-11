package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	jsoniter "github.com/json-iterator/go"

	"github.com/gin-gonic/gin"
	"github.com/yann0917/dedao-dl/cmd/app"
	"github.com/yann0917/dedao-dl/config"
	ima "github.com/yann0917/ima-go"
	"github.com/yann0917/dedao-dl/services"
	"github.com/yann0917/dedao-dl/utils"
)

// imaArticleAppID 文稿详情接口固定 appID
const imaArticleAppID = "1632426125495894021"

// imaSendInterval 批量发送逐篇固定间隔（严格串行，无并发）
const imaSendInterval = time.Second

type imaStatusData struct {
	Configured bool   `json:"configured"`
	Source     string `json:"source"`
	ClientID   string `json:"clientId"`
}

func registerImaRoutes(group *gin.RouterGroup) {
	imaGroup := group.Group("/ima")
	imaGroup.GET("/status", getImaStatus)
	imaGroup.POST("/settings", updateImaSettings)
	imaGroup.GET("/knowledge-bases", listImaKnowledgeBases)
	imaGroup.GET("/notebooks", listImaNotebooks)
	imaGroup.POST("/send", sendToIma)
}

func getImaStatus(c *gin.Context) {
	clientID, apiKey := config.Instance.ImaCredentials()
	source := ima.CredentialSource(clientID, apiKey)
	if source == "" {
		ok(c, imaStatusData{Configured: false})
		return
	}
	// 环境变量/配置文件来源时 config 里的 clientID 可能为空，掩码退化为 ****
	ok(c, imaStatusData{Configured: true, Source: source, ClientID: maskClientID(clientID)})
}

type imaSettingsRequest struct {
	ClientID string `json:"clientId"`
	APIKey   string `json:"apiKey"`
}

func updateImaSettings(c *gin.Context) {
	var req imaSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "ima 设置参数无效")
		return
	}

	clientID := strings.TrimSpace(req.ClientID)
	apiKey := strings.TrimSpace(req.APIKey)
	if (clientID == "") != (apiKey == "") {
		fail(c, http.StatusBadRequest, "Client ID 和 API Key 需要一起填写或一起清空")
		return
	}
	if clientID != "" && !ima.IsConfigured(clientID, apiKey) {
		fail(c, http.StatusBadRequest, "凭证格式无效")
		return
	}

	if err := config.Instance.SetImaCredentials(clientID, apiKey); err != nil {
		fail(c, http.StatusInternalServerError, "保存 ima 设置失败："+err.Error())
		return
	}
	ok(c, imaStatusData{
		Configured: ima.IsConfigured(clientID, apiKey),
		Source:     ima.CredentialSource(clientID, apiKey),
		ClientID:   maskClientID(clientID),
	})
}

func maskClientID(clientID string) string {
	if clientID == "" {
		return ""
	}
	if len(clientID) > 8 {
		return clientID[:4] + "****" + clientID[len(clientID)-4:]
	}
	return "****"
}

// resolveImaClient 按 config → env → 配置文件 顺序解析凭证并构造客户端
func resolveImaClient() (*ima.Client, error) {
	clientID, apiKey := config.Instance.ImaCredentials()
	cred, err := ima.ResolveCredentials(clientID, apiKey)
	if err != nil {
		return nil, err
	}
	return ima.NewClient(cred), nil
}

func listImaKnowledgeBases(c *gin.Context) {
	client, err := resolveImaClient()
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	list, err := client.ListAddableKnowledgeBases(c.Request.Context())
	if err != nil {
		fail(c, http.StatusBadGateway, err.Error())
		return
	}
	if list == nil {
		list = []ima.KnowledgeBase{}
	}
	ok(c, list)
}

func listImaNotebooks(c *gin.Context) {
	client, err := resolveImaClient()
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	list, err := client.ListNotebooks(c.Request.Context())
	if err != nil {
		fail(c, http.StatusBadGateway, err.Error())
		return
	}
	if list == nil {
		list = []ima.Notebook{}
	}
	ok(c, list)
}

type imaSendRequest struct {
	Target            string `json:"target"` // kb-知识库 / note-笔记
	KnowledgeBaseID   string `json:"knowledgeBaseId"`
	KnowledgeBaseName string `json:"knowledgeBaseName"` // 仅用于展示发送记录
	AllowDuplicate    bool   `json:"allowDuplicate"`
	Resend            bool   `json:"resend"`       // 忽略同步记录重新发送
	NotebookName      string `json:"notebookName"` // 笔记目标：归档笔记本名称或 ID（不存在时自动创建）

	AType      int    `json:"aType"`      // 单篇发送：1-课程文稿 2-听书文稿
	EnID       string `json:"enid"`       // 单篇发送：文章 enid
	CourseEnID string `json:"courseEnid"` // 整课批量发送：课程 enid
	Title      string `json:"title"`
}

type imaSendItem struct {
	Enid     string
	Title    string
	AType    int
	OrderNum int
}

func sendToIma(c *gin.Context) {
	var req imaSendRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "ima 发送参数无效")
		return
	}
	req.Target = strings.TrimSpace(req.Target)
	if req.Target != "kb" && req.Target != "note" {
		fail(c, http.StatusBadRequest, "发送目标无效，仅支持 知识库(kb) 或 笔记(note)")
		return
	}
	if req.Target == "kb" && strings.TrimSpace(req.KnowledgeBaseID) == "" {
		fail(c, http.StatusBadRequest, "请先选择要发送到的知识库（ima 暂不支持通过接口创建知识库，请先在 ima 客户端创建）")
		return
	}

	client, err := resolveImaClient()
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}

	// 解析发送目标（记录与展示统一使用）
	var destID, destName string
	if req.Target == "kb" {
		destID = strings.TrimSpace(req.KnowledgeBaseID)
		destName = strings.TrimSpace(req.KnowledgeBaseName)
		if destName == "" {
			destName = destID
		}
	} else {
		destName = "笔记"
		if notebookName := strings.TrimSpace(req.NotebookName); notebookName != "" {
			notebook, err := client.ResolveOrCreateNotebook(c.Request.Context(), notebookName)
			if err != nil {
				fail(c, http.StatusBadGateway, "解析笔记本失败："+err.Error())
				return
			}
			destID, destName = notebook.ID, notebook.Name
		}
	}

	// 单篇发送前查同步记录，避免重复写入 ima
	if !req.Resend && strings.TrimSpace(req.CourseEnID) == "" {
		if record, exists := config.Instance.GetImaSendRecord(req.EnID, req.Target, destID); exists {
			fail(c, http.StatusConflict, fmt.Sprintf("该文稿已于 %s 同步到「%s」，勾选「忽略同步记录」可重新发送",
				time.Unix(record.SentAt, 0).Format("2006-01-02 15:04"), record.DestName))
			return
		}
	}

	// 收集待发送条目
	var items []imaSendItem
	sendTitle := "ima 发送"
	if strings.TrimSpace(req.CourseEnID) != "" {
		items, err = collectCourseArticles(strings.TrimSpace(req.CourseEnID))
		if err != nil {
			fail(c, http.StatusBadGateway, err.Error())
			return
		}
		if len(items) == 0 {
			fail(c, http.StatusBadRequest, "该课程没有可发送的文稿")
			return
		}
		sendTitle = fmt.Sprintf("%s（%d 篇文稿）", resolveSendTitle(req.Title, req.CourseEnID), len(items))
	} else {
		req.EnID = strings.TrimSpace(req.EnID)
		if req.EnID == "" {
			fail(c, http.StatusBadRequest, "缺少文稿 enid 或课程 enid")
			return
		}
		if req.AType != 1 && req.AType != 2 {
			fail(c, http.StatusBadRequest, "aType 仅支持 1(课程) 或 2(听书)")
			return
		}
		items = []imaSendItem{{Enid: req.EnID, Title: strings.TrimSpace(req.Title), AType: req.AType}}
		sendTitle = req.Title
		if sendTitle == "" {
			sendTitle = "单篇文稿"
		}
	}

	// 知识库批量发送前统一做重名预检（只查未跳过的条目），失败快速终止
	if req.Target == "kb" && len(items) > 1 {
		pendingNames := make([]string, 0, len(items))
		for _, item := range items {
			if !req.Resend {
				if _, exists := config.Instance.GetImaSendRecord(item.Enid, req.Target, destID); exists {
					continue
				}
			}
			pendingNames = append(pendingNames, imaKBFileName(item.Title, item.OrderNum, len(items)))
		}
		if len(pendingNames) > 0 {
			if duplicated, err := checkImaRepeatedNames(client, req.KnowledgeBaseID, pendingNames); err != nil {
				fail(c, http.StatusBadGateway, err.Error())
				return
			} else if len(duplicated) > 0 && !req.AllowDuplicate {
				fail(c, http.StatusConflict, fmt.Sprintf("知识库中已存在同名文件：%s。可勾选「同名时保留副本」后重试", strings.Join(duplicated, "、")))
				return
			}
		}
	}

	session := downloadSessions.Create("ima", sendTitle, "")
	go runImaSend(session, client, &req, destID, destName, items)
	ok(c, buildDownloadStartResponse(session, 0))
}

func resolveSendTitle(rawTitle, courseEnID string) string {
	if title := strings.TrimSpace(rawTitle); title != "" {
		return title
	}
	if info, err := config.Instance.ActiveUserService().CourseInfo(courseEnID); err == nil && info != nil && info.ClassInfo.Name != "" {
		return info.ClassInfo.Name
	}
	return "课程文稿"
}

// collectCourseArticles 拉取整门课程的全部文章列表
func collectCourseArticles(courseEnID string) ([]imaSendItem, error) {
	service := config.Instance.ActiveUserService()
	courseInfo, err := service.CourseInfo(courseEnID)
	if err != nil {
		return nil, err
	}

	count := courseInfo.ClassInfo.CurrentArticleCount
	if count == 0 {
		count = courseInfo.ClassInfo.PhaseNum
	}
	list, err := app.ArticleListByEnId(courseEnID, count, "")
	if err != nil {
		return nil, err
	}

	items := make([]imaSendItem, 0, len(list.List))
	for _, article := range list.List {
		items = append(items, imaSendItem{
			Enid:     article.Enid,
			Title:    article.Title,
			AType:    1,
			OrderNum: article.OrderNum,
		})
	}
	return items, nil
}

// runImaSend 逐篇抓取文稿并写入 ima，进度通过下载会话 SSE 推送；
// 已同步过的文稿默认跳过（resend=true 时强制重发）
func runImaSend(session *downloadSession, client *ima.Client, req *imaSendRequest, destID, destName string, items []imaSendItem) {
	ctx := context.Background()
	total := len(items)
	completed, skipped, failed := 0, 0, 0
	var firstErr error
	failedNames := make([]string, 0)

	session.publish(downloadEvent{
		Type:  "progress",
		Total: total,
	})

	for i, item := range items {
		current := i + 1
		session.publish(downloadEvent{
			Type:        "log",
			Level:       "info",
			Message:     fmt.Sprintf("正在发送（%d/%d）：%s", current, total, item.Title),
			Current:     current,
			Total:       total,
			CurrentName: item.Title,
		})

		if !req.Resend {
			if record, exists := config.Instance.GetImaSendRecord(item.Enid, req.Target, destID); exists {
				skipped++
				session.publish(downloadEvent{
					Type:    "log",
					Level:   "info",
					Message: fmt.Sprintf("已同步过，跳过：%s（%s 同步到「%s」）", item.Title, time.Unix(record.SentAt, 0).Format("01-02 15:04"), record.DestName),
				})
				session.publish(downloadEvent{
					Type:        "progress",
					Progress:    (completed + skipped) * 100 / total,
					Current:     current,
					Total:       total,
					CurrentName: item.Title,
				})
				continue
			}
		}

		title, markdown, err := fetchImaArticleMarkdown(item)
		if err != nil {
			failed++
			failedNames = append(failedNames, item.Title)
			if firstErr == nil {
				firstErr = err
			}
			session.publish(downloadEvent{
				Type:    "log",
				Level:   "error",
				Message: fmt.Sprintf("获取文稿失败（%d/%d）：%s，%v", current, total, item.Title, err),
			})
			continue
		}

		// 发送（串行 + 篇间隔限速），触发 ima 频控时退避自动重试
		var refID, fileName string
		err = ima.RetryOnRateLimit(func() error {
			refID, fileName, err = sendMarkdownToIma(ctx, client, req, destID, item, title, markdown, total)
			return err
		}, func(wait time.Duration, attempt, maxAttempts int) {
			session.publish(downloadEvent{
				Type:    "log",
				Level:   "warning",
				Message: fmt.Sprintf("触发 ima 频控，等待 %s 后自动重试（%d/%d）：%s", wait, attempt, maxAttempts, item.Title),
			})
		})
		if err != nil {
			failed++
			failedNames = append(failedNames, item.Title)
			if firstErr == nil {
				firstErr = err
			}
			session.publish(downloadEvent{
				Type:    "log",
				Level:   "error",
				Message: fmt.Sprintf("发送失败（%d/%d）：%s，%v", current, total, item.Title, err),
			})
			continue
		}

		// 成功才写记录，失败的篇目下次运行会重试
		_ = config.Instance.SetImaSendRecord(&config.ImaSendRecord{
			Enid:     item.Enid,
			Title:    title,
			Target:   req.Target,
			DestID:   destID,
			DestName: destName,
			RefID:    refID,
			FileName: fileName,
			SentAt:   time.Now().Unix(),
		})

		completed++
		session.publish(downloadEvent{
			Type:        "progress",
			Progress:    (completed + skipped) * 100 / total,
			Current:     current,
			Total:       total,
			CurrentName: item.Title,
		})

		// 简单限速：批量严格串行 + 每篇固定间隔，避免触发 ima 频控（110021）与得到侧风控
		if current < total {
			time.Sleep(imaSendInterval)
		}
	}

	if failed > 0 {
		session.publish(downloadEvent{
			Type:    "log",
			Level:   "warning",
			Message: fmt.Sprintf("发送完成：成功 %d 篇，失败 %d 篇（%s），首个错误：%v", completed, failed, strings.Join(failedNames, "、"), firstErr),
		})
	}
	if completed == 0 && skipped == 0 {
		session.publish(downloadEvent{
			Type:    "error",
			Level:   "error",
			Message: fmt.Sprintf("全部发送失败：%v", firstErr),
		})
		return
	}

	summary := fmt.Sprintf("发送完成：成功 %d 篇", completed)
	if skipped > 0 {
		summary += fmt.Sprintf("，已同步过跳过 %d 篇", skipped)
	}
	if failed > 0 {
		summary += fmt.Sprintf("，失败 %d 篇", failed)
	}
	if req.Target == "kb" {
		summary += fmt.Sprintf("，知识库「%s」", destName)
	} else if destID != "" {
		summary += fmt.Sprintf("，笔记本「%s」", destName)
	} else {
		summary += "，已保存为 ima 笔记"
	}
	session.publish(downloadEvent{
		Type:        "progress",
		Progress:    100,
		Current:     total,
		Total:       total,
		CurrentName: summary,
	})
	session.publish(downloadEvent{
		Type:    "done",
		Level:   "info",
		Message: summary,
	})
}

// fetchImaArticleMarkdown 抓取单篇文稿并转为 Markdown，优先请求指定类型，失败回退另一种
func fetchImaArticleMarkdown(item imaSendItem) (title, markdown string, err error) {
	service := config.Instance.ActiveUserService()

	fallbackTitle := item.Title
	if fallbackTitle == "" {
		fallbackTitle = "文稿"
	}

	primary, secondary := 1, 2
	if item.AType == 2 {
		primary, secondary = 2, 1
	}
	info, infoErr := service.ArticleInfo(item.Enid, primary)
	if infoErr != nil {
		info2, err2 := service.ArticleInfo(item.Enid, secondary)
		if err2 != nil {
			return "", "", infoErr
		}
		info = info2
	}

	title = info.ArticleInfo.Title
	if title == "" {
		title = fallbackTitle
	}

	detail, err := service.ArticleDetail(info.DdArticleToken, imaArticleAppID)
	if err != nil {
		return "", "", err
	}
	var contents []services.Content
	if err := jsoniter.UnmarshalFromString(detail.Content, &contents); err != nil {
		return "", "", err
	}
	return title, contentsToMarkdown(contents), nil
}

// sendMarkdownToIma 按目标类型写入 ima，返回引用 ID（media_id/note_id）与最终文件名
func sendMarkdownToIma(ctx context.Context, client *ima.Client, req *imaSendRequest, destID string, item imaSendItem, title, markdown string, totalCount int) (string, string, error) {
	if req.Target == "note" {
		noteID, err := sendImaNote(client, destID, title, markdown)
		return noteID, "", err
	}
	fileName := imaKBFileName(title, item.OrderNum, totalCount)
	finalName, mediaID, err := client.UploadMarkdown(ctx, destID, fileName, markdown, req.AllowDuplicate)
	return mediaID, finalName, err
}

// sendImaNote 发送为 ima 笔记：标题写入正文首行（ima 笔记标题取自首个一级标题），
// destID 非空时归档到对应笔记本，返回 note_id
func sendImaNote(client *ima.Client, destID, title, markdown string) (string, error) {
	content := markdown
	if !strings.HasPrefix(strings.TrimSpace(content), "# ") {
		content = fmt.Sprintf("# %s\n\n%s", title, content)
	}
	return client.ImportDoc(context.Background(), content, destID)
}

// imaKBFileName 知识库文件名：批量发送时加序号前缀保持课程顺序
func imaKBFileName(title string, orderNum, totalCount int) string {
	name := utils.FileName(title, "md")
	if orderNum > 0 && totalCount > 1 {
		name = fmt.Sprintf("%03d.%s", orderNum, name)
	}
	return name
}

// checkImaRepeatedNames 批量重名预检，返回重名列表
func checkImaRepeatedNames(client *ima.Client, knowledgeBaseID string, names []string) ([]string, error) {
	duplicated, err := client.CheckRepeatedNames(context.Background(), knowledgeBaseID, names)
	if err != nil {
		return nil, err
	}
	return duplicated, nil
}
