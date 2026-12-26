package services

import (
	"fmt"
	"io"
	"strings"
)

// reqGetLoginAccessToken 扫码请求token
func (s *Service) reqGetLoginAccessToken() (string, error) {
	// request index get csrf-token
	index, err := s.client.R().Get("")
	if err != nil {
		fmt.Printf("%#v\n", err.Error())
		return "", err
	}
	setCookie := index.Header().Values("Set-Cookie")
	cookies := strings.Split(strings.Join(setCookie, "; "), "; ")
	csrfToken := ""
	for _, v := range cookies {
		item := strings.Split(v, "=")
		if len(item) > 1 && item[0] == "csrfToken" {
			csrfToken = item[1]
			break
		}
	}

	resp, err := s.client.R().
		SetHeader("Accept", "application/json, text/plain, */*").
		SetHeader("Xi-Csrf-Token", csrfToken).
		SetHeader("Xi-DT", "web").
		Post("/loginapi/getAccessToken")
	if err != nil {
		fmt.Printf("%#v\n", err.Error())
		return "", err
	}
	accessToken := resp.String()
	return accessToken, err
}

// reqGetQrcode 扫码登录二维码
// token: X-Oauth-Access-Token from /loginapi/getAccessToken
func (s *Service) reqGetQrcode(token string) (qr *QrCodeResp, err error) {
	_, err = s.client.R().
		SetHeader("X-Oauth-Access-Token", token).
		SetResult(&qr).
		Get("/oauth/api/embedded/qrcode")
	if err != nil {
		fmt.Printf("%#v\n", err.Error())
		return
	}
	return
}

// reqCheckLogin 轮询扫码登录结果
// token: X-Oauth-Access-Token from /loginapi/getAccessToken
// qrCode: qrCodeString from /oauth/api/embedded/qrcode
func (s *Service) reqCheckLogin(token, qrCode string) (check *CheckLoginResp, cookie string, err error) {
	resp, err := s.client.R().
		SetHeader("X-Oauth-Access-Token", token).
		SetBody(map[string]interface{}{
			"keepLogin": true,
			"pname":     "igetoauthpc",
			"qrCode":    qrCode,
			"scene":     "registerlogin",
		}).
		SetResult(&check).
		Post("/oauth/api/embedded/qrcode/check_login")
	if err != nil {
		fmt.Printf("%#v\n", err.Error())
		return
	}
	cookies := resp.Header().Values("Set-Cookie")
	cookie = strings.Join(cookies, "; ")
	return
}

// reqUser 请求token
func (s *Service) reqToken() (io.ReadCloser, error) {
	resp, err := s.client.R().
		Get("/ddph/v2/token/create")
	return handleHTTPResponse(resp, err)
}

// reqUser 请求用户信息
func (s *Service) reqUser() (io.ReadCloser, error) {
	resp, err := s.client.R().
		Get("/api/pc/user/info")

	return handleHTTPResponse(resp, err)
}

// reqRecent 请求用户最近学习情况
func (s *Service) reqRecent(param RecentRequest) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(param).
		Post("/api/pc/blade/v2/recent")
	return handleHTTPResponse(resp, err)
}

// reqCourseType 请求首页课程分类列表
func (s *Service) reqCourseType() (io.ReadCloser, error) {
	resp, err := s.client.R().Post("/api/hades/v1/index/detail")
	return handleHTTPResponse(resp, err)
}

// reqNavbar 请求已购导航栏配置
func (s *Service) reqNavbar() (io.ReadCloser, error) {
	resp, err := s.client.R().Get("/api/hades/v1/navbar/get")
	return handleHTTPResponse(resp, err)
}

// reqCourseListV2 请求课程列表
func (s *Service) reqCourseList(category, order string, page, limit int) (io.ReadCloser, error) {
	return s.reqCourseListWithFilter(category, order, CatAll, page, limit)
}

func (s *Service) reqCourseListWithFilter(category, order, filter string, page, limit int) (io.ReadCloser, error) {
	resp, err := s.client.R().SetBody(map[string]interface{}{
		"category":        category,
		"display_group":   true,
		"filter":          filter,
		"group_id":        0,
		"order":           order,
		"filter_complete": 0,
		"page":            page,
		"page_size":       limit,
		"sort_type":       "desc",
	}).Post("/api/hades/v2/product/list")
	return handleHTTPResponse(resp, err)
}

// reqCourseGroupList makes an HTTP request to fetch items within a specific group.
// It uses the /api/hades/v2/product/group/list endpoint with display_group=false to prevent nesting.
// 请求分组内的课程列表
func (s *Service) reqCourseGroupList(category, order string, groupID, page, limit int) (io.ReadCloser, error) {
	return s.reqCourseGroupListWithFilter(category, order, CatAll, groupID, page, limit)
}

func (s *Service) reqCourseGroupListWithFilter(category, order, filter string, groupID, page, limit int) (io.ReadCloser, error) {
	resp, err := s.client.R().SetBody(map[string]interface{}{
		"category":        category,
		"display_group":   false, // Prevent nested groups
		"filter":          filter,
		"group_id":        groupID,
		"order":           order,
		"filter_complete": 0,
		"page":            page,
		"page_size":       limit,
		"sort_type":       "desc",
	}).Post("/api/hades/v2/product/group/list")
	return handleHTTPResponse(resp, err)
}

// reqOutsideDetail 请求名家讲书课程详情
func (s *Service) reqOutsideDetail(enid string) (io.ReadCloser, error) {
	resp, err := s.client.R().SetBody(map[string]interface{}{
		"product_enid": enid,
		"product_type": 1013,
	}).Post("pc/sunflower/v1/depot/outside/detail")
	return handleHTTPResponse(resp, err)
}

// reqCourseInfo 请求课程介绍
func (s *Service) reqCourseInfo(ID string) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(map[string]interface{}{
			"detail_id": ID,
			"is_login":  1,
		}).
		Post("/pc/bauhinia/pc/class/info")
	return handleHTTPResponse(resp, err)
}

// reqArticleList 请求文章列表
// chapterID = "" 获取所有的文章列表，否则只获取该章节的文章列表
func (s *Service) reqArticleList(ID, chapterID string, maxID int) (io.ReadCloser, error) {
	return s.reqArticleListWithOptions(ID, chapterID, 30, maxID, false)
}

// reqArticleListWithOptions 请求文章列表，支持 count/maxID/reverse 选项。
func (s *Service) reqArticleListWithOptions(ID, chapterID string, count, maxID int, reverse bool) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(map[string]interface{}{
			"chapter_id":      chapterID,
			"count":           count,
			"detail_id":       ID,
			"include_edge":    false,
			"is_unlearn":      false,
			"max_id":          maxID,
			"max_order_num":   0,
			"reverse":         reverse,
			"since_id":        0,
			"since_order_num": 0,
			"unlearn_switch":  false,
		}).Post("/api/pc/bauhinia/pc/class/purchase/article_list")
	return handleHTTPResponse(resp, err)
}

// reqArticleCommentList 请求文章热门留言列表
// enId 文章 ID
// sort like-最热 create-最新
func (s *Service) reqArticleCommentList(enId, sort string, page, limit int) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(map[string]interface{}{
			"detail_enid":  enId,
			"note_type":    2,
			"only_replied": false,
			"page":         page,
			"page_count":   limit,
			"sort_by":      sort,
			"source_type":  65,
		}).Post("/pc/ledgers/notes/article_comment_list")
	return handleHTTPResponse(resp, err)
}

// reqEbookCommentList 请求电子评分及书评列表
func (s *Service) reqEbookCommentList(enid, sort string, page, limit int) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(map[string]interface{}{
			"enid":      enid,
			"page":      page,
			"page_size": limit,
			"sort":      sort,
			"ptype":     2,
		}).
		Post("/pc/ebook2/v1/comment/list")
	return handleHTTPResponse(resp, err)
}

// reqEbookShelfAdd 请求加入电子书书架
func (s *Service) reqEbookShelfAdd(ids []string) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(map[string]interface{}{
			"book_enids": ids,
		}).
		Post("/api/pc/ebook2/v1/bookshelf/add")

	return handleHTTPResponse(resp, err)
}

// reqEbookShelfRemove 请求移出电子书书架
func (s *Service) reqEbookShelfRemove(ids []string) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(map[string]interface{}{
			"pids":  ids,
			"ptype": 2,
		}).
		Post("/api/pc/hades/v1/product/remove")

	return handleHTTPResponse(resp, err)
}

// reqArticleInfo 请求文章 token
// id article id or odob audioAliasID
func (s *Service) reqArticleInfo(ID string, aType int) (io.ReadCloser, error) {
	param := make(map[string]string)
	switch aType {
	case 1:
		param["detail_id"] = ID
	case 2:
		param["audio_alias_id"] = ID
	}
	resp, err := s.client.R().
		SetBody(param).Post("/pc/bauhinia/pc/article/info")
	return handleHTTPResponse(resp, err)
}

// reqArticleDetail 请求文章详情
func (s *Service) reqArticleDetail(token, appID string) (io.ReadCloser, error) {
	// "sign"
	resp, err := s.client.R().
		SetQueryParams(map[string]string{
			"token":  token,
			"appid":  appID,
			"is_new": "1",
		}).
		Get("/pc/ddarticle/v1/article/get/v2")
	return handleHTTPResponse(resp, err)
}

// reqArticlePoint 请求文章重点
func (s *Service) reqArticlePoint(enid string, pType string) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetQueryParams(map[string]string{
			"article_id_hazy": enid,
			"product_type":    pType,
		}).Get("/pc/ddarticle/v1/article/get/v2")
	return handleHTTPResponse(resp, err)
}

// reqAudioByAlias 请求音频详情
func (s *Service) reqAudioByAlias(ids string) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(map[string]interface{}{
			"ids":            ids,
			"get_extra_data": 1,
		}).
		Post("/pc/bauhinia/v1/audio/mutiget_by_alias")
	return handleHTTPResponse(resp, err)
}

// reqEbookDetail 请求电子书详情
func (s *Service) reqEbookDetail(enid string) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetQueryParam("id", enid).
		Get("/pc/ebook2/v1/pc/detail")

	return handleHTTPResponse(resp, err)
}

// reqEbookReadToken 请求电子书阅读 token
func (s *Service) reqEbookReadToken(enid string) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(map[string]string{
			"id": enid,
		}).
		Post("/api/pc/ebook2/v1/pc/read/token")
	return handleHTTPResponse(resp, err)
}

// reqEbookInfo 请求电子书 info
func (s *Service) reqEbookInfo(token string) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetQueryParam("token", token).
		Get("/ebk_web/v1/get_book_info")
	return handleHTTPResponse(resp, err)
}

// 默认页面布局：超大虚拟画布，一次请求可携带整章内容，供下载后重排。
// 阅读器按浏览器实际宽高请求，不走这套默认值
const (
	defaultEbookPageWidth  = 60000
	defaultEbookPageHeight = 200000
)

// EbookPageLayout get_pages 排版布局：宽高决定画布与分页，
// 字号/行距/字体影响排版密度。零值字段回落到下载用默认布局
type EbookPageLayout struct {
	Width        int
	Height       int
	FontSize     int     // px，默认 16
	LineHeight   float64 // em，默认 2
	FontFamily   string  // 默认 pingfang
	Direction    int     // 翻页方向：官方单栏 1、双栏/三栏 0；默认 0
	Density      int     // 设备像素比，默认 1；官方取 window.devicePixelRatio
	MarginLeft   int     // 默认 20；官方单栏 90
	MarginRight  int     // 默认 20；官方单栏 90
	MarginTop    int     // 默认 0；官方单栏 0
	MarginBottom int     // 默认 20；官方单栏 100
}

func (l EbookPageLayout) withDefaults() EbookPageLayout {
	if l.Width <= 0 {
		l.Width = defaultEbookPageWidth
	}
	if l.Height <= 0 {
		l.Height = defaultEbookPageHeight
	}
	if l.FontSize <= 0 {
		l.FontSize = 16
	}
	if l.LineHeight <= 0 {
		l.LineHeight = 2
	}
	if l.FontFamily == "" {
		l.FontFamily = "pingfang"
	}
	if l.Direction < 0 {
		l.Direction = 0
	}
	if l.Density <= 0 {
		l.Density = 1
	}
	if l.MarginLeft <= 0 {
		l.MarginLeft = 20
	}
	if l.MarginRight <= 0 {
		l.MarginRight = 20
	}
	if l.MarginTop < 0 {
		l.MarginTop = 0
	}
	if l.MarginBottom <= 0 {
		l.MarginBottom = 20
	}
	return l
}

// reqEbookPages 获取页面详情（下载用默认大画布布局）
func (s *Service) reqEbookPages(chapterID, token string, index, count, offset int) (io.ReadCloser, error) {
	return s.reqEbookPagesSized(chapterID, token, index, count, offset, EbookPageLayout{})
}

// reqEbookPagesSized 获取页面详情。服务端按布局参数排版分页，
// 阅读器传浏览器可视区尺寸与阅读器设置即可得到对应版式的整屏页面
func (s *Service) reqEbookPagesSized(chapterID, token string, index, count, offset int, layout EbookPageLayout) (io.ReadCloser, error) {
	layout = layout.withDefaults()
	resp, err := s.client.R().
		SetBody(map[string]interface{}{
			"chapter_id":  chapterID,
			"count":       count,
			"index":       index,
			"offset":      offset,
			"orientation": 0,
			"config": map[string]interface{}{
				"density":         layout.Density,
				"direction":       layout.Direction,
				"font_name":       layout.FontFamily,
				"font_scale":      1,
				"font_size":       layout.FontSize,
				"height":          layout.Height,
				"line_height":     fmt.Sprintf("%gem", layout.LineHeight),
				"margin_bottom":   layout.MarginBottom,
				"margin_left":     layout.MarginLeft,
				"margin_right":    layout.MarginRight,
				"margin_top":      layout.MarginTop,
				"paragraph_space": "1em",
				"platform":        1,
				"width":           layout.Width,
			},
			"token": token,
		}).
		Post("/ebk_web_go/v2/get_pages")
	return handleHTTPResponse(resp, err)
}

// reqEbookInfo 请求电子书vip info
func (s *Service) reqEbookVIPInfo() (io.ReadCloser, error) {
	resp, err := s.client.R().
		Post("/api/pc/ebook2/v1/vip/info")
	return handleHTTPResponse(resp, err)
}

// reqOdobVIPInfo 请求每天听本书书 vip info
func (s *Service) reqOdobVIPInfo() (io.ReadCloser, error) {
	resp, err := s.client.R().
		Post("pc/odob/v2/vipuser/vip_card_info")

	return handleHTTPResponse(resp, err)
}

// reqOdobShelfAdd 请求听书加入书架
func (s *Service) reqOdobShelfAdd(ids []string) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(map[string]interface{}{
			"book_enids": ids,
		}).
		Post("pc/odob/v2/bookrack/pc/add")

	return handleHTTPResponse(resp, err)
}

// reqOdobAudioDetail 请求每天听本书音频详情
// topicIDStr: https://www.dedao.cn/audioBook/detail?id=xxx 中的 id
func (s *Service) reqOdobAudioDetail(topicIDStr string) (io.ReadCloser, error) {
	resp, err := s.client.R().
		// SetBody(map[string]interface{}{
		// 	"alias_id": topicIDStr,
		// }).
		// Post("pc/odob/pc/audio/detail/alias")
		SetQueryParam("topic_id_str", topicIDStr).
		Get("/pc/odob/pc/audio/detail")

	return handleHTTPResponse(resp, err)
}

// reqOdobAudioDetail 请求每天听本书音频详情
// aliasID: reqOdobAudioDetail 返回的 alias_id
func (s *Service) reqOdobAudioDetailAlias(aliasID string) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(map[string]interface{}{
			"alias_id": aliasID,
		}).
		Post("pc/odob/pc/audio/detail/alias")

	return handleHTTPResponse(resp, err)
}

// reqTopicPkgOdobDetails 请求名家讲书每天听本书书 音频 info 合集信息
func (s *Service) reqTopicPkgOdobDetails(enid string) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(map[string]interface{}{
			"enid": enid,
		}).
		Post("pc/sunflower/v1/depot/vip-user/topic-pkg/odob/details")

	return handleHTTPResponse(resp, err)
}

// reqTopicAll 请求推荐话题列表
func (s *Service) reqTopicAll(page, limit int, all bool) (io.ReadCloser, error) {
	r := s.client.R()
	if !all {
		r = r.SetBody(map[string]int{
			"page_id": page,
			"limit":   limit,
		})
	}
	resp, err := r.Post("/pc/ledgers/topic/all")
	return handleHTTPResponse(resp, err)
}

// reqTopicAll 请求话题详情
func (s *Service) reqTopicDetail(topicID string) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(map[string]interface{}{
			"incr_view_count": true,
			"topic_id_hazy":   topicID,
		}).Post("/pc/ledgers/topic/detail")
	return handleHTTPResponse(resp, err)
}

// reqTopicNotesList 请求话题笔记列表
func (s *Service) reqTopicNotesList(topicID string) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(map[string]interface{}{
			"count":         40,
			"is_elected":    true,
			"page_id":       0,
			"version":       2,
			"topic_id_hazy": topicID,
		}).Post("/pc/ledgers/topic/notes/list")
	return handleHTTPResponse(resp, err)
}

// reqSearchHot search hot
func (s *Service) reqSearchHot() (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(map[string]interface{}{
			"is_login": 0,
		}).
		Post("/api/search/pc/hot")
	return handleHTTPResponse(resp, err)
}

// reqSearchSuggest 搜索建议
func (s *Service) reqSearchSuggest(query string, searchType int) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(map[string]interface{}{
			"query":      query,
			"searchType": searchType,
		}).
		Post("/api/search/pc/suggest")
	return handleHTTPResponse(resp, err)
}

// reqSunflowerLabelList index label list
// nType 2-好看又好查的电子书, 4-精选课程
func (s *Service) reqSunflowerLabelList(nType int) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(map[string]interface{}{
			"label_count": -1,
			"nav_type":    nType,
		}).
		Post("/pc/sunflower/v1/label/list")
	return handleHTTPResponse(resp, err)
}

// reqSunflowerLabelContent index label contents
// enID /pc/sunflower/v1/label/list 接口 enid
// nType 2-好看又好查的电子书, 4-精选课程
func (s *Service) reqSunflowerLabelContent(enID string, nType, page, pageSize int) (io.ReadCloser, error) {
	var resType string
	if nType == 2 {
		resType = "2"
	} else if nType == 4 {
		resType = "66"
	}
	resp, err := s.client.R().
		SetBody(map[string]interface{}{
			"enid":        enID,
			"nav_type":    nType,
			"page":        page,
			"page_size":   pageSize,
			"result_type": resType,
		}).
		Post("/pc/sunflower/v1/label/content")
	return handleHTTPResponse(resp, err)
}

// reqSunflowerResourceList 免费专区
func (s *Service) reqSunflowerResourceList() (io.ReadCloser, error) {
	resp, err := s.client.R().
		Get("/pc/sunflower/v1/resource/list")
	return handleHTTPResponse(resp, err)
}

// reqAlgoFilter index filter
// 1. 获取全部，参数：cName default "心理学"， pageSize = 18, pType="66"
func (s *Service) reqAlgoFilter(param AlgoFilterParam) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(param).
		Post("/pc/label/v2/algo/pc/filter/list")
	return handleHTTPResponse(resp, err)
}

// reqAlgoProduct index label contents
func (s *Service) reqAlgoProduct(param AlgoFilterParam) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(param).
		Post("/pc/label/v2/algo/pc/product/list")
	return handleHTTPResponse(resp, err)
}

// reqChannelInfo 请求学习圈频道信息
// channelID: 频道ID
func (s *Service) reqChannelInfo(channelID int) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(map[string]interface{}{
			"channel_id": channelID,
		}).
		Post("/sphere/v1/app/channel/info")
	return handleHTTPResponse(resp, err)
}

// reqChannelHomepage 请求学习圈频道首页分类
func (s *Service) reqChannelHomepage(channelID int) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(map[string]interface{}{
			"channel_id": channelID,
		}).
		Post("/pc/sphere/v1/app/topic/homepage/v2")
	return handleHTTPResponse(resp, err)
}

// reqChannelVipInfo 请求学习圈VIP/权限信息
// 使用 query 参数 channel_id 并以 POST 方式请求
func (s *Service) reqChannelVipInfo(channelID int) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetQueryParam("channel_id", fmt.Sprintf("%d", channelID)).
		Post("/sphere/v1/app/vip/info")
	return handleHTTPResponse(resp, err)
}

// reqChannelTopicDetail 请求学习圈频道主题详情
// topicID: 主题（二级分类）ID
func (s *Service) reqChannelTopicDetail(topicID int) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(map[string]interface{}{
			"filter":       "all",
			"product_id":   topicID,
			"product_type": 4006,
		}).
		Post("/pc/sphere/v1/app/topic/detail")
	return handleHTTPResponse(resp, err)
}

// reqEbookNoteList 请求电子书笔记列表
// bookEnid: 电子书的加密ID
func (s *Service) reqEbookNoteList(bookEnid string) (io.ReadCloser, error) {
	resp, err := s.client.R().
		SetBody(map[string]interface{}{
			"book_enid": bookEnid,
		}).
		Post("/api/pc/ledgers/ebook/list")
	return handleHTTPResponse(resp, err)
}
