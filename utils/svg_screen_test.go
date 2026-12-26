package utils

import (
	"strconv"
	"strings"
	"testing"
)

// fixtureScreenPage 构造指定版面宽度的最小可解析 SVG 页（模拟按屏幕尺寸下载的页面）
func fixtureScreenPage(width int, lines ...string) string {
	return `<?xml version="1.0" encoding="UTF-8" standalone="no"?>
<svg xmlns="http://www.w3.org/2000/svg" xmlns:svg="http://www.w3.org/2000/svg" version="1.0" width="` + strconv.Itoa(width) + `" height="900">
` + strings.Join(lines, "\n") + `
</svg>`
}

// fixtureScreenText 构造指定 x/width 的文本元素
func fixtureScreenText(x, w int, id, y, text string) string {
	idAttr := ""
	if id != "" {
		idAttr = ` id="` + id + `"`
	}
	return `<text x="` + strconv.Itoa(x) + `"` + idAttr + ` y="` + y + `" width="` + strconv.Itoa(w) +
		`.000000" top="` + y + `" height="30.000000" style="font-size:20px;fill:rgb(0, 0, 0);font-family:'PingFang SC';" offset="0" len="4" newline="true">` + text + `</text>`
}

// TestSvgPageWidthDetected 验证版面宽度识别：优先根节点 width，缺失时按元素几何推算
func TestSvgPageWidthDetected(t *testing.T) {
	sc := &SvgContent{ChapterID: "ch1", Contents: []string{
		fixtureScreenPage(726, fixtureScreenText(30, 600, "", "100", "正文")),
	}}
	pages, err := parseChapterPages(sc)
	if err != nil || len(pages) != 1 {
		t.Fatalf("parse err=%v pages=%d", err, len(pages))
	}
	if pages[0].width != 726 {
		t.Fatalf("根节点 width 未识别：got %v want 726", pages[0].width)
	}

	// 无根 width：回退元素几何最大 x+width
	noRoot := `<?xml version="1.0" encoding="UTF-8" standalone="no"?>
<svg xmlns="http://www.w3.org/2000/svg" version="1.0">
` + fixtureScreenText(30, 666, "", "100", "正文") + `
</svg>`
	pages2, err := parseChapterPages(&SvgContent{ChapterID: "ch2", Contents: []string{noRoot}})
	if err != nil || len(pages2) != 1 {
		t.Fatalf("parse err=%v pages=%d", err, len(pages2))
	}
	if pages2[0].width != 696 {
		t.Fatalf("元素几何推算宽度：got %v want 696", pages2[0].width)
	}
}

// TestScreenPageAlignment 居中判断按页面实际宽度计算：
// 726px 版面上，居中标题（元素中心=页面中心）应得 text-align:center，
// 左对齐正文（起点贴左页边）不应被误判居中
func TestScreenPageAlignment(t *testing.T) {
	title := fixtureScreenText(263, 200, "sigil_toc_id_0", "100", "居中标题")
	body := fixtureScreenText(30, 600, "", "200", "正文段落内容。")
	sc := &SvgContent{ChapterID: "ch1", Contents: []string{fixtureScreenPage(726, title, body)}}

	result, _, err := OneByOneHtml(eBookTypeHtml, 1, sc, nil, nil)
	if err != nil {
		t.Fatalf("OneByOneHtml err=%v", err)
	}
	if !strings.Contains(result, "text-align:center") {
		t.Fatalf("居中标题未识别：输出缺少 text-align:center\n%s", result)
	}
	if got := strings.Count(result, "text-align:center"); got != 1 {
		t.Fatalf("居中样式出现 %d 次，期望仅标题 1 次\n%s", got, result)
	}
}

// TestChapterAnchorIdOnlyOnFirstPage 屏幕版式一章多页，章节锚点 id 只允许出现在首页，
// 后续页重复 id 会破坏 TOC 跳转
func TestChapterAnchorIdOnlyOnFirstPage(t *testing.T) {
	sc := &SvgContent{ChapterID: "chapt1", Contents: []string{
		fixtureScreenPage(726, fixtureScreenText(30, 600, "", "100", "第一页")),
		fixtureScreenPage(726, fixtureScreenText(30, 600, "", "100", "第二页")),
	}}
	result, _, err := OneByOneHtml(eBookTypeHtml, 1, sc, nil, nil)
	if err != nil {
		t.Fatalf("OneByOneHtml err=%v", err)
	}
	if got := strings.Count(result, `<div id="chapt1"`); got != 1 {
		t.Fatalf("章节锚点 id 出现 %d 次，期望仅首页 1 次\n%s", got, result)
	}
}
