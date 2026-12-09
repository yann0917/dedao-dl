package ima

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBuildCosAuthorizationGolden(t *testing.T) {
	// golden 向量由 ima-skill 官方 cos-upload.cjs 的 buildAuthorization 生成
	cred := &cosCredential{
		SecretID:   "AKIDtest123",
		SecretKey:  "sgkeytest456",
		StartTime:  1700000000,
		ExpireTime: 1700003600,
	}
	got := buildCosAuthorization(cred, "bucket-1250000000.cos.ap-guangzhou.myqcloud.com", "/dedao/ima/test/abc.md", 11)
	want := "q-sign-algorithm=sha1&q-ak=AKIDtest123&q-sign-time=1700000000;1700003600&q-key-time=1700000000;1700003600&q-header-list=content-length;host&q-url-param-list=&q-signature=2d54a69742c4046f03c3bcb25113fc1a0796a52e"
	if got != want {
		t.Fatalf("签名与官方实现不一致\n got: %s\nwant: %s", got, want)
	}
}

func TestResolveCredentialsPriority(t *testing.T) {
	t.Setenv("IMA_OPENAPI_CLIENTID", "env-client")
	t.Setenv("IMA_OPENAPI_APIKEY", "env-key")
	// config 优先于 env
	cred, err := ResolveCredentials("cfg-client", "cfg-key")
	if err != nil || cred.Source != "config" || cred.ClientID != "cfg-client" {
		t.Fatalf("config 凭证应最优先, got %+v err=%v", cred, err)
	}
	// env 兜底
	cred, err = ResolveCredentials("", "")
	if err != nil || cred.Source != "env" || cred.APIKey != "env-key" {
		t.Fatalf("env 兜底失败, got %+v err=%v", cred, err)
	}
}

func TestResolveCredentialsMissing(t *testing.T) {
	t.Setenv("IMA_OPENAPI_CLIENTID", "")
	t.Setenv("IMA_OPENAPI_APIKEY", "")
	if IsConfigured("", "") {
		t.Fatal("无任何凭证时不应判定为已配置")
	}
}

type routeHandler func(body map[string]interface{}) (int, interface{})

// newTestServer 起一个 ima 接口替身：POST 按路径路由并记录请求体，PUT 视为 COS 上传（记录后返回 200）
func newTestServer(t *testing.T, routes map[string]routeHandler) (*httptest.Server, map[string][]map[string]interface{}, *[]string) {
	t.Helper()
	requests := map[string][]map[string]interface{}{}
	uploads := &[]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			body, _ := io.ReadAll(r.Body)
			*uploads = append(*uploads, r.Header.Get("Content-Type")+":"+string(body))
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.Header.Get("ima-openapi-clientid") == "" || r.Header.Get("ima-openapi-apikey") == "" {
			t.Errorf("缺少认证头: %s", r.URL.Path)
		}
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		requests[r.URL.Path] = append(requests[r.URL.Path], body)

		handler, ok := routes[r.URL.Path]
		if !ok {
			t.Errorf("未注册的路径: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		code, data := handler(body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"code": code, "msg": "ok", "data": data})
	}))
	t.Cleanup(server.Close)
	return server, requests, uploads
}

// withTestBaseURL 把 ima API 地址指向测试替身，测试结束后还原
func withTestBaseURL(t *testing.T, server *httptest.Server) {
	t.Helper()
	orig := baseURL
	t.Cleanup(func() { baseURL = orig })
	baseURL = server.URL
}

func TestUploadMarkdownFlow(t *testing.T) {
	server, requests, uploads := newTestServer(t, map[string]routeHandler{
		"/openapi/wiki/v1/check_repeated_names": func(body map[string]interface{}) (int, interface{}) {
			return 0, map[string]interface{}{
				"results": []map[string]interface{}{{"name": "测试文稿.md", "is_repeated": false}},
			}
		},
		"/openapi/wiki/v1/create_media": func(body map[string]interface{}) (int, interface{}) {
			return 0, map[string]interface{}{
				"media_id": "media-1",
				"cos_credential": map[string]interface{}{
					"token": "tok", "secret_id": "sid", "secret_key": "skey",
					"start_time": 1700000000, "expired_time": 1700003600,
					"bucket_name": "bucket-1", "region": "ap-guangzhou",
					"cos_key": "dedao/ima/test.md",
				},
			}
		},
		"/openapi/wiki/v1/add_knowledge": func(body map[string]interface{}) (int, interface{}) {
			return 0, map[string]interface{}{"media_id": "media-1"}
		},
	})
	withTestBaseURL(t, server)

	client := &Client{clientID: "c", apiKey: "k", http: server.Client(), cosBaseURL: server.URL}
	name, mediaID, err := client.UploadMarkdown(context.Background(), "kb-1", "测试文稿", "# 标题\n正文", false)
	if err != nil {
		t.Fatalf("UploadMarkdown 失败: %v", err)
	}
	if name != "测试文稿.md" || mediaID != "media-1" {
		t.Fatalf("应返回最终文件名与 media_id, got %s %s", name, mediaID)
	}
	if len(requests["/openapi/wiki/v1/check_repeated_names"]) != 1 {
		t.Fatal("应先做重名检查")
	}
	create := requests["/openapi/wiki/v1/create_media"][0]
	if create["file_size"] != float64(len("# 标题\n正文")) || create["file_ext"] != "md" {
		t.Fatalf("create_media 参数不正确: %v", create)
	}
	if len(*uploads) != 1 || (*uploads)[0] != "text/markdown:# 标题\n正文" {
		t.Fatalf("COS 上传内容不正确: %v", *uploads)
	}
	add := requests["/openapi/wiki/v1/add_knowledge"][0]
	if add["media_type"] != float64(MediaTypeMarkDown) || add["title"] != "测试文稿.md" {
		t.Fatalf("add_knowledge 参数不正确: %v", add)
	}
}

func TestUploadMarkdownDuplicateName(t *testing.T) {
	server, _, _ := newTestServer(t, map[string]routeHandler{
		"/openapi/wiki/v1/check_repeated_names": func(body map[string]interface{}) (int, interface{}) {
			return 0, map[string]interface{}{
				"results": []map[string]interface{}{{"name": "测试文稿.md", "is_repeated": true}},
			}
		},
	})
	withTestBaseURL(t, server)

	client := &Client{clientID: "c", apiKey: "k", http: server.Client(), cosBaseURL: server.URL}
	if _, _, err := client.UploadMarkdown(context.Background(), "kb-1", "测试文稿", "正文", false); err == nil {
		t.Fatal("重名且不允许副本时应报错")
	}
}

func TestNoteImportDoc(t *testing.T) {
	server, requests, _ := newTestServer(t, map[string]routeHandler{
		"/openapi/note/v1/import_doc": func(body map[string]interface{}) (int, interface{}) {
			// folder_id 必须原样透传（folder_name 会被服务端忽略）
			if body["folder_id"] != "folder_abc" {
				t.Fatalf("folder_id 应透传, got %v", body["folder_id"])
			}
			return 0, map[string]interface{}{"note_id": "note-1"}
		},
	})
	withTestBaseURL(t, server)

	client := &Client{clientID: "c", apiKey: "k", http: server.Client()}
	id, err := client.ImportDoc(context.Background(), "# 标题\n正文", "folder_abc")
	if err != nil || id != "note-1" {
		t.Fatalf("ImportDoc 失败: id=%s err=%v", id, err)
	}
	body := requests["/openapi/note/v1/import_doc"][0]
	if body["content_format"] != float64(1) {
		t.Fatalf("content_format 应为 1: %v", body)
	}
}

func TestListNotebooks(t *testing.T) {
	server, _, _ := newTestServer(t, map[string]routeHandler{
		"/openapi/note/v1/list_notebook": func(body map[string]interface{}) (int, interface{}) {
			// 实测返回：时间/数量为字符串，folder_type 为数字
			return 0, map[string]interface{}{
				"note_folder_infos": []map[string]interface{}{
					{"folder_id": "folder_1", "name": "得到课程文稿", "note_number": "8", "folder_type": 0, "create_time": "1796790409236"},
					{"folder_id": "folder_root", "name": "全部笔记", "note_number": "99", "folder_type": 1},
				},
				"is_end": true,
			}
		},
	})
	withTestBaseURL(t, server)

	client := &Client{clientID: "c", apiKey: "k", http: server.Client()}
	list, err := client.ListNotebooks(context.Background())
	if err != nil {
		t.Fatalf("ListNotebooks 失败: %v", err)
	}
	if len(list) != 1 || list[0].ID != "folder_1" || list[0].Name != "得到课程文稿" || list[0].NoteNumber != 8 {
		t.Fatalf("应只保留用户自建笔记本且解析正确, got %+v", list)
	}
}

func TestResolveOrCreateNotebook(t *testing.T) {
	addCalls := 0
	server, requests, _ := newTestServer(t, map[string]routeHandler{
		"/openapi/note/v1/list_notebook": func(body map[string]interface{}) (int, interface{}) {
			return 0, map[string]interface{}{
				"note_folder_infos": []map[string]interface{}{
					{"folder_id": "folder_1", "name": "得到课程文稿", "note_number": "8", "folder_type": 0},
				},
				"is_end": true,
			}
		},
		"/openapi/note/v1/add_notebook": func(body map[string]interface{}) (int, interface{}) {
			addCalls++
			if body["folder_name"] == "" {
				t.Fatal("add_notebook 必须使用 folder_name 字段")
			}
			return 0, map[string]interface{}{"folder_id": "folder_new", "folder_name": body["folder_name"]}
		},
	})
	withTestBaseURL(t, server)

	client := &Client{clientID: "c", apiKey: "k", http: server.Client()}
	ctx := context.Background()

	// 已有同名 → 直接复用，不创建
	nb, err := client.ResolveOrCreateNotebook(ctx, "得到课程文稿")
	if err != nil || nb.ID != "folder_1" || addCalls != 0 {
		t.Fatalf("同名笔记本应复用, got %+v addCalls=%d err=%v", nb, addCalls, err)
	}
	// folder 前缀 ID → 透传
	nb, err = client.ResolveOrCreateNotebook(ctx, "folder_xyz")
	if err != nil || nb.ID != "folder_xyz" || addCalls != 0 {
		t.Fatalf("folder ID 应透传, got %+v err=%v", nb, err)
	}
	// 新名称 → 创建
	nb, err = client.ResolveOrCreateNotebook(ctx, "新笔记本")
	if err != nil || nb.ID != "folder_new" || nb.Name != "新笔记本" || addCalls != 1 {
		t.Fatalf("新名称应创建笔记本, got %+v addCalls=%d err=%v", nb, addCalls, err)
	}
	if len(requests["/openapi/note/v1/add_notebook"]) != 1 {
		t.Fatal("add_notebook 应只调用一次")
	}
}

func TestBusinessErrorMapping(t *testing.T) {
	server, _, _ := newTestServer(t, map[string]routeHandler{
		"/openapi/note/v1/import_doc": func(body map[string]interface{}) (int, interface{}) {
			return 210009, map[string]interface{}{}
		},
	})
	withTestBaseURL(t, server)

	client := &Client{clientID: "c", apiKey: "k", http: server.Client()}
	_, err := client.ImportDoc(context.Background(), "内容", "")
	imaErr, ok := err.(*ImaError)
	if !ok || imaErr.Code != 210009 {
		t.Fatalf("业务错误应映射为 ImaError, got %v", err)
	}
}
