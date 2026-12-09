package ima

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// flexInt64 兼容接口返回数字/字符串两种形式的时间戳字段（文档标注 int64，实测为字符串）
type flexInt64 int64

func (f *flexInt64) UnmarshalJSON(data []byte) error {
	s := strings.Trim(string(data), `"`)
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return err
	}
	*f = flexInt64(v)
	return nil
}

// cosCredential create_media 返回的 COS 临时上传凭证
type cosCredential struct {
	Token      string    `json:"token"`
	SecretID   string    `json:"secret_id"`
	SecretKey  string    `json:"secret_key"`
	StartTime  flexInt64 `json:"start_time"`
	ExpireTime flexInt64 `json:"expired_time"`
	BucketName string    `json:"bucket_name"`
	Region     string    `json:"region"`
	CosKey     string    `json:"cos_key"`
}

// cosPutObject 按腾讯云 COS PUT Object 签名规则上传原始文件内容。
// 签名细节参考 ima-skill cos-upload.cjs（https://cloud.tencent.com/document/product/436/7778）。
func (c *Client) cosPutObject(cred *cosCredential, content []byte, contentType string) error {
	host := fmt.Sprintf("%s.cos.%s.myqcloud.com", cred.BucketName, cred.Region)
	pathname := "/" + cred.CosKey

	authorization := buildCosAuthorization(cred, host, pathname, len(content))

	endpoint := "https://" + host + pathname
	if c.cosBaseURL != "" {
		// 测试替身：保留 pathname，host 以查询参数透传便于断言
		endpoint = c.cosBaseURL + pathname
	}

	req, err := http.NewRequest(http.MethodPut, endpoint, bytes.NewReader(content))
	if err != nil {
		return err
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Content-Length", fmt.Sprintf("%d", len(content)))
	req.Header.Set("Authorization", authorization)
	req.Header.Set("x-cos-security-token", cred.Token)

	client := c.http
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("上传文件到 COS 失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("上传文件到 COS 失败（HTTP %d）：%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

// buildCosAuthorization 构造 COS PUT Object 的 Authorization 参数。
// 参与签名的 header 与请求 header 保持一致（host、content-length，小写 key 字典序）。
func buildCosAuthorization(cred *cosCredential, host, pathname string, contentLength int) string {
	signHeaders := map[string]string{
		"host":           host,
		"content-length": fmt.Sprintf("%d", contentLength),
	}

	keys := make([]string, 0, len(signHeaders))
	for k := range signHeaders {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	keyTime := fmt.Sprintf("%d;%d", cred.StartTime, cred.ExpireTime)
	signKey := hmacSha1Hex(cred.SecretKey, keyTime)

	headerPairs := make([]string, 0, len(keys))
	for _, k := range keys {
		headerPairs = append(headerPairs, k+"="+url.QueryEscape(signHeaders[k]))
	}
	httpString := "put\n" + pathname + "\n\n" + strings.Join(headerPairs, "&") + "\n"
	stringToSign := fmt.Sprintf("sha1\n%s\n%s\n", keyTime, sha1Hex(httpString))
	signature := hmacSha1Hex(signKey, stringToSign)

	return fmt.Sprintf(
		"q-sign-algorithm=sha1&q-ak=%s&q-sign-time=%s&q-key-time=%s&q-header-list=%s&q-url-param-list=&q-signature=%s",
		cred.SecretID, keyTime, keyTime, strings.Join(keys, ";"), signature,
	)
}

func hmacSha1Hex(key, data string) string {
	mac := hmac.New(sha1.New, []byte(key))
	mac.Write([]byte(data))
	return hex.EncodeToString(mac.Sum(nil))
}

func sha1Hex(data string) string {
	sum := sha1.Sum([]byte(data))
	return hex.EncodeToString(sum[:])
}
