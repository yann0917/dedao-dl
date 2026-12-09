// Package ima 腾讯 ima OpenAPI 客户端。
//
// 仅封装 ima.qq.com 开放接口（知识库/笔记），凭证由调用方解析后传入。
// 接口文档：https://ima.qq.com/agent-interface
package ima

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var baseURL = "https://ima.qq.com"

// Credentials ima 开放接口凭证
type Credentials struct {
	ClientID string
	APIKey   string
	// Source 凭证来源：config / env / file
	Source string
}

// ImaError ima 接口业务错误（HTTP 请求成功但 code≠0）
type ImaError struct {
	Code int
	Msg  string
}

func (e *ImaError) Error() string {
	return fmt.Sprintf("ima 接口错误（code=%d）：%s", e.Code, e.Msg)
}

// Client ima OpenAPI 客户端
type Client struct {
	clientID string
	apiKey   string
	http     *http.Client
	// cosBaseURL COS 上传地址覆盖（仅测试使用，空值走 COS 默认域名）
	cosBaseURL string
}

// NewClient 创建客户端
func NewClient(cred *Credentials) *Client {
	return &Client{
		clientID: cred.ClientID,
		apiKey:   cred.APIKey,
		http:     &http.Client{Timeout: 60 * time.Second},
	}
}

// ResolveCredentials 按 配置值 → 环境变量 → ~/.config/ima 配置文件 的顺序解析凭证。
// preferClientID/preferAPIKey 一般来自 config.json（webui 设置项），为空时自动降级。
func ResolveCredentials(preferClientID, preferAPIKey string) (*Credentials, error) {
	if preferClientID != "" && preferAPIKey != "" {
		return &Credentials{ClientID: preferClientID, APIKey: preferAPIKey, Source: "config"}, nil
	}

	envClientID := os.Getenv("IMA_OPENAPI_CLIENTID")
	envAPIKey := os.Getenv("IMA_OPENAPI_APIKEY")
	if envClientID != "" && envAPIKey != "" {
		return &Credentials{ClientID: envClientID, APIKey: envAPIKey, Source: "env"}, nil
	}

	fileClientID := readTrimFile(filepath.Join(homeDir(), ".config", "ima", "client_id"))
	fileAPIKey := readTrimFile(filepath.Join(homeDir(), ".config", "ima", "api_key"))
	if fileClientID != "" && fileAPIKey != "" {
		return &Credentials{ClientID: fileClientID, APIKey: fileAPIKey, Source: "file"}, nil
	}

	return nil, errors.New("未配置 ima 凭证，请在 设置 中填写 Client ID 和 API Key（获取地址：https://ima.qq.com/agent-interface），或设置环境变量 IMA_OPENAPI_CLIENTID / IMA_OPENAPI_APIKEY")
}

// IsConfigured 检查凭证是否可用（不返回具体凭证）
func IsConfigured(preferClientID, preferAPIKey string) bool {
	_, err := ResolveCredentials(preferClientID, preferAPIKey)
	return err == nil
}

// CredentialSource 返回凭证来源，未配置返回空字符串
func CredentialSource(preferClientID, preferAPIKey string) string {
	cred, err := ResolveCredentials(preferClientID, preferAPIKey)
	if err != nil {
		return ""
	}
	return cred.Source
}

func (c *Client) do(ctx context.Context, apiPath string, body interface{}, result interface{}) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("序列化请求失败: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/"+apiPath, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("ima-openapi-clientid", c.clientID)
	req.Header.Set("ima-openapi-apikey", c.apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("请求 ima 接口失败: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("读取 ima 响应失败: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("ima 接口 HTTP %d：%s", resp.StatusCode, strings.TrimSpace(string(data)))
	}

	var envelope struct {
		Code int             `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("解析 ima 响应失败: %w（原始响应：%s）", err, strings.TrimSpace(string(data)))
	}
	if envelope.Code != 0 {
		return &ImaError{Code: envelope.Code, Msg: envelope.Msg}
	}
	if result != nil && len(envelope.Data) > 0 {
		if err := json.Unmarshal(envelope.Data, result); err != nil {
			return fmt.Errorf("解析 ima 数据失败: %w", err)
		}
	}
	return nil
}

func readTrimFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func homeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}
