package ima

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// MediaTypeMarkDown ima 知识库媒体类型：Markdown 文件
const MediaTypeMarkDown = 7

// KnowledgeBase 知识库条目（用于展示与选择）
type KnowledgeBase struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type addableKnowledgeBaseInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ListAddableKnowledgeBases 列出当前凭证有权添加内容的知识库（自动翻页）
func (c *Client) ListAddableKnowledgeBases(ctx context.Context) ([]KnowledgeBase, error) {
	var list []KnowledgeBase
	cursor := ""
	for page := 0; page < 20; page++ {
		var resp struct {
			AddableKnowledgeBaseList []addableKnowledgeBaseInfo `json:"addable_knowledge_base_list"`
			NextCursor               string                     `json:"next_cursor"`
			IsEnd                    bool                       `json:"is_end"`
		}
		err := c.do(ctx, "openapi/wiki/v1/get_addable_knowledge_base_list", map[string]interface{}{
			"cursor": cursor,
			"limit":  50,
		}, &resp)
		if err != nil {
			return nil, err
		}
		for _, item := range resp.AddableKnowledgeBaseList {
			list = append(list, KnowledgeBase{ID: item.ID, Name: item.Name})
		}
		if resp.IsEnd || resp.NextCursor == "" {
			break
		}
		cursor = resp.NextCursor
	}
	return list, nil
}

type searchedKnowledgeBaseInfo struct {
	// 实测接口返回 kb_id/kb_name（文档标注为 id/name，做双字段兼容）
	ID     string `json:"id"`
	KBID   string `json:"kb_id"`
	Name   string `json:"name"`
	KBName string `json:"kb_name"`
}

func (s searchedKnowledgeBaseInfo) resolveID() string {
	if s.KBID != "" {
		return s.KBID
	}
	return s.ID
}

func (s searchedKnowledgeBaseInfo) resolveName() string {
	if s.KBName != "" {
		return s.KBName
	}
	return s.Name
}

// SearchKnowledgeBases 按名称搜索知识库；query 为空返回全部
func (c *Client) SearchKnowledgeBases(ctx context.Context, query string) ([]KnowledgeBase, error) {
	var list []KnowledgeBase
	cursor := ""
	for page := 0; page < 20; page++ {
		var resp struct {
			InfoList   []searchedKnowledgeBaseInfo `json:"info_list"`
			IsEnd      bool                        `json:"is_end"`
			NextCursor string                      `json:"next_cursor"`
		}
		err := c.do(ctx, "openapi/wiki/v1/search_knowledge_base", map[string]interface{}{
			"query":  query,
			"cursor": cursor,
			"limit":  20,
		}, &resp)
		if err != nil {
			return nil, err
		}
		for _, item := range resp.InfoList {
			list = append(list, KnowledgeBase{ID: item.resolveID(), Name: item.resolveName()})
		}
		if resp.IsEnd || resp.NextCursor == "" {
			break
		}
		cursor = resp.NextCursor
	}
	return list, nil
}

// ResolveKnowledgeBase 按名称或 ID 定位知识库：先按名称精确匹配搜索；
// 搜索无命中时仅接受 ima_kb_ 前缀的真实 ID 透传，否则报错提示。
func (c *Client) ResolveKnowledgeBase(ctx context.Context, nameOrID string) (*KnowledgeBase, error) {
	list, err := c.SearchKnowledgeBases(ctx, nameOrID)
	if err != nil {
		return nil, err
	}
	for _, item := range list {
		if item.Name == nameOrID {
			return &item, nil
		}
	}
	if len(list) == 1 {
		return &list[0], nil
	}
	if strings.HasPrefix(nameOrID, "ima_kb_") {
		// 真实知识库 ID 直接透传（无效 ID 由 add_knowledge 报错兜底）
		return &KnowledgeBase{ID: nameOrID, Name: nameOrID}, nil
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("未找到名为「%s」的知识库，请先在 ima 客户端创建，再用 dedao-dl ima ls 确认", nameOrID)
	}
	names := make([]string, 0, len(list))
	for _, item := range list {
		names = append(names, fmt.Sprintf("%s(%s)", item.Name, item.ID))
	}
	return nil, fmt.Errorf("匹配到多个知识库，请用 ID 指定：%s", strings.Join(names, "、"))
}

type checkRepeatedNamesResult struct {
	Name       string `json:"name"`
	IsRepeated bool   `json:"is_repeated"`
}

// CheckRepeatedNames 批量检查文件名在知识库中是否重名，返回重名文件名列表
func (c *Client) CheckRepeatedNames(ctx context.Context, knowledgeBaseID string, names []string) ([]string, error) {
	if len(names) == 0 {
		return nil, nil
	}
	params := make([]map[string]interface{}, 0, len(names))
	for _, name := range names {
		params = append(params, map[string]interface{}{
			"name":       name,
			"media_type": MediaTypeMarkDown,
		})
	}
	var resp struct {
		Results []checkRepeatedNamesResult `json:"results"`
	}
	err := c.do(ctx, "openapi/wiki/v1/check_repeated_names", map[string]interface{}{
		"params":            params,
		"knowledge_base_id": knowledgeBaseID,
	}, &resp)
	if err != nil {
		return nil, err
	}
	duplicated := make([]string, 0)
	for _, result := range resp.Results {
		if result.IsRepeated {
			duplicated = append(duplicated, result.Name)
		}
	}
	return duplicated, nil
}

// UploadMarkdown 把 Markdown 文稿上传到知识库：
// 重名检查 →（可选时间戳后缀）→ create_media → COS 上传 → add_knowledge。
// 返回最终入库名称与 media_id。
func (c *Client) UploadMarkdown(ctx context.Context, knowledgeBaseID, fileName, markdown string, allowDuplicate bool) (string, string, error) {
	if strings.TrimSpace(fileName) == "" {
		return "", "", fmt.Errorf("文件名不能为空")
	}
	if !strings.HasSuffix(fileName, ".md") {
		fileName += ".md"
	}
	content := []byte(markdown)

	// 重名检查（media_type=7 markdown）
	duplicated, err := c.CheckRepeatedNames(ctx, knowledgeBaseID, []string{fileName})
	if err != nil {
		return "", "", err
	}
	if len(duplicated) > 0 {
		if !allowDuplicate {
			return "", "", fmt.Errorf("知识库中已存在同名文件「%s」，可勾选「同名时保留副本」后重试", fileName)
		}
		fileName = strings.TrimSuffix(fileName, ".md") + "_" + time.Now().Format("20060102150405") + ".md"
	}

	// create_media 获取上传凭证
	var createResp struct {
		MediaID       string        `json:"media_id"`
		CosCredential cosCredential `json:"cos_credential"`
	}
	contentType := "text/markdown"
	err = c.do(ctx, "openapi/wiki/v1/create_media", map[string]interface{}{
		"file_name":         fileName,
		"file_size":         len(content),
		"content_type":      contentType,
		"knowledge_base_id": knowledgeBaseID,
		"file_ext":          "md",
	}, &createResp)
	if err != nil {
		return "", "", err
	}

	// COS 上传，成功才允许 add_knowledge
	if err := c.cosPutObject(&createResp.CosCredential, content, contentType); err != nil {
		return "", "", err
	}

	var addResp struct {
		MediaID string `json:"media_id"`
	}
	err = c.do(ctx, "openapi/wiki/v1/add_knowledge", map[string]interface{}{
		"media_type":        MediaTypeMarkDown,
		"media_id":          createResp.MediaID,
		"title":             fileName,
		"knowledge_base_id": knowledgeBaseID,
		"file_info": map[string]interface{}{
			"cos_key":   createResp.CosCredential.CosKey,
			"file_size": len(content),
			"file_name": fileName,
		},
	}, &addResp)
	if err != nil {
		return "", "", err
	}
	return fileName, addResp.MediaID, nil
}
