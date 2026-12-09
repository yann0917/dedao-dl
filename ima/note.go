package ima

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

var errEmptyNoteContent = errors.New("笔记内容为空")

// Notebook 用户自建笔记本
type Notebook struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	NoteNumber int    `json:"noteNumber"`
}

type noteFolderInfo struct {
	FolderID   string    `json:"folder_id"`
	Name       string    `json:"name"`
	NoteNumber flexInt64 `json:"note_number"`
	FolderType flexInt64 `json:"folder_type"`
}

// ListNotebooks 列出用户自建笔记本（folder_type=0；实测时间/数量字段为字符串）
func (c *Client) ListNotebooks(ctx context.Context) ([]Notebook, error) {
	var list []Notebook
	cursor := "0"
	for page := 0; page < 20; page++ {
		var resp struct {
			NoteFolderInfos []noteFolderInfo `json:"note_folder_infos"`
			IsEnd           bool             `json:"is_end"`
			NextCursor      string           `json:"next_cursor"`
		}
		err := c.do(ctx, "openapi/note/v1/list_notebook", map[string]interface{}{
			"cursor": cursor,
			"limit":  20,
		}, &resp)
		if err != nil {
			return nil, err
		}
		for _, folder := range resp.NoteFolderInfos {
			// folder_type：0=用户自建，1=全部笔记，2=未分类；只展示可归档的自建笔记本
			if folder.FolderType != 0 {
				continue
			}
			list = append(list, Notebook{
				ID:         folder.FolderID,
				Name:       folder.Name,
				NoteNumber: int(folder.NoteNumber),
			})
		}
		if resp.IsEnd || resp.NextCursor == "" {
			break
		}
		cursor = resp.NextCursor
	}
	return list, nil
}

// AddNotebook 创建笔记本，返回 folder_id。
// 接口未收录进官方 skill 文档，实测端点 openapi/note/v1/add_notebook，请求字段为 folder_name。
func (c *Client) AddNotebook(ctx context.Context, name string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", fmt.Errorf("笔记本名称不能为空")
	}
	var resp struct {
		FolderID   string `json:"folder_id"`
		FolderName string `json:"folder_name"`
	}
	err := c.do(ctx, "openapi/note/v1/add_notebook", map[string]interface{}{
		"folder_name": name,
	}, &resp)
	if err != nil {
		// 名称已存在（210030）：按名称找回现有笔记本 ID
		if imaErr, ok := err.(*ImaError); ok && imaErr.Code == 210030 {
			if notebook, findErr := c.findNotebookByName(ctx, name); findErr == nil && notebook != nil {
				return notebook.ID, nil
			}
		}
		return "", err
	}
	return resp.FolderID, nil
}

// ResolveOrCreateNotebook 按名称或 ID 定位笔记本：
// 名称精确匹配已有笔记本 → 直接用；folder 前缀 ID → 透传；都没有则创建同名笔记本。
func (c *Client) ResolveOrCreateNotebook(ctx context.Context, nameOrID string) (*Notebook, error) {
	nameOrID = strings.TrimSpace(nameOrID)
	if nameOrID == "" {
		return nil, fmt.Errorf("笔记本名称不能为空")
	}

	if strings.HasPrefix(nameOrID, "folder") {
		return &Notebook{ID: nameOrID, Name: nameOrID}, nil
	}

	if notebook, err := c.findNotebookByName(ctx, nameOrID); err == nil && notebook != nil {
		return notebook, nil
	}

	folderID, err := c.AddNotebook(ctx, nameOrID)
	if err != nil {
		return nil, err
	}
	return &Notebook{ID: folderID, Name: nameOrID}, nil
}

func (c *Client) findNotebookByName(ctx context.Context, name string) (*Notebook, error) {
	notebooks, err := c.ListNotebooks(ctx)
	if err != nil {
		return nil, err
	}
	for _, notebook := range notebooks {
		if notebook.Name == name {
			return &notebook, nil
		}
	}
	return nil, nil
}

// ImportDoc 新建一篇 Markdown 笔记，folderID 非空时归档到对应笔记本。
// ima 笔记没有独立标题字段，标题取自正文首个一级标题，调用方需自行把标题写入正文首行。
// 注意：请求里的 folder_name 字段会被服务端静默忽略，必须用 folder_id。
func (c *Client) ImportDoc(ctx context.Context, markdown, folderID string) (noteID string, err error) {
	if strings.TrimSpace(markdown) == "" {
		return "", errEmptyNoteContent
	}
	body := map[string]interface{}{
		"content_format": 1,
		"content":        markdown,
	}
	if folderID != "" {
		body["folder_id"] = folderID
	}
	var resp struct {
		NoteID string `json:"note_id"`
	}
	err = c.do(ctx, "openapi/note/v1/import_doc", body, &resp)
	if err != nil {
		return "", err
	}
	return resp.NoteID, nil
}
