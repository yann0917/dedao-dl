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

// fixtureScreenTextNL 构造可控制行尾 newline 标记的文本元素：
// newline=true 是段落结束标记（块内续行的最后一个字符不带该标记）
func fixtureScreenTextNL(x, w int, id, y, text string, newline bool) string {
	idAttr := ""
	if id != "" {
		idAttr = ` id="` + id + `"`
	}
	nlAttr := ""
	if newline {
		nlAttr = ` newline="true"`
	}
	return `<text x="` + strconv.Itoa(x) + `"` + idAttr + ` y="` + y + `" width="` + strconv.Itoa(w) +
		`.000000" top="` + y + `" height="30.000000" style="font-size:20px;fill:rgb(0, 0, 0);font-family:'PingFang SC';" offset="0" len="4"` + nlAttr + `>` + text + `</text>`
}

// firstParagraph 提取首个 <p>...</p> 之间的内容
func firstParagraph(t *testing.T, result string) string {
	t.Helper()
	open := strings.Index(result, "<p")
	close := strings.Index(result, "</p>")
	if open < 0 || close < 0 || close < open {
		t.Fatalf("输出中没有完整段落\n%s", result)
	}
	return result[open:close]
}

// TestWrappedLinesMergedIntoParagraph 屏幕版式把段落折成多个视觉行：
// 行尾不带 newline 的行应并入下一段，恢复文字自动重排（EPUB/HTML 生效）
func TestWrappedLinesMergedIntoParagraph(t *testing.T) {
	sc := &SvgContent{ChapterID: "ch1", Contents: []string{
		fixtureScreenPage(726,
			fixtureScreenTextNL(30, 660, "", "100", "第一行没有结束", false),
			fixtureScreenTextNL(30, 500, "", "140", "第二行收尾。", true),
			fixtureScreenTextNL(30, 660, "", "180", "第二段独立成段。", true),
		),
	}}

	for _, eType := range []string{eBookTypeEpub, eBookTypeHtml} {
		result, _, err := OneByOneHtml(eType, 1, sc, nil, nil)
		if err != nil {
			t.Fatalf("%s OneByOneHtml err=%v", eType, err)
		}
		if got := strings.Count(result, "<p>"); got != 2 { // 只数正文段落，排除 html 的 page-break 分页段
			t.Fatalf("%s：应合并为 2 个段落，实际 %d 个\n%s", eType, got, result)
		}
		para := firstParagraph(t, result)
		if !strings.Contains(para, "第一行没有结束") || !strings.Contains(para, "第二行收尾。") {
			t.Fatalf("%s：折行的两行应合并进同一段落\n%s", eType, para)
		}
		if strings.Contains(para, "第二段独立成段。") {
			t.Fatalf("%s：段落结束标记后的内容不应被并入上段\n%s", eType, para)
		}
	}
}

// TestWrappedLinesMergedAcrossPages 段落跨页折行时同样合并（宿主为段落起始页）
func TestWrappedLinesMergedAcrossPages(t *testing.T) {
	sc := &SvgContent{ChapterID: "ch1", Contents: []string{
		fixtureScreenPage(726, fixtureScreenTextNL(30, 660, "", "860", "页尾被截断的句子", false)),
		fixtureScreenPage(726, fixtureScreenTextNL(30, 500, "", "100", "翻页后接续。", true)),
		fixtureScreenPage(726, fixtureScreenTextNL(30, 500, "", "140", "新段落。", true)),
	}}

	result, _, err := OneByOneHtml(eBookTypeEpub, 1, sc, nil, nil)
	if err != nil {
		t.Fatalf("OneByOneHtml err=%v", err)
	}
	if got := strings.Count(result, "<p>"); got != 2 {
		t.Fatalf("跨页折行应合并，期望 2 个段落，实际 %d 个\n%s", got, result)
	}
	para := firstParagraph(t, result)
	if !strings.Contains(para, "页尾被截断的句子") || !strings.Contains(para, "翻页后接续。") {
		t.Fatalf("跨页续行应并入同一段落\n%s", para)
	}
}

// TestPdfKeepsPerPageLayout PDF 是逐页版式，折行必须保留，不做段落合并
func TestPdfKeepsPerPageLayout(t *testing.T) {
	sc := &SvgContent{ChapterID: "ch1", Contents: []string{
		fixtureScreenPage(726,
			fixtureScreenTextNL(30, 660, "", "100", "第一行没有结束", false),
			fixtureScreenTextNL(30, 500, "", "140", "第二行收尾。", true),
		),
	}}

	result, _, err := OneByOneHtml(eBookTypePdf, 1, sc, nil, nil)
	if err != nil {
		t.Fatalf("OneByOneHtml err=%v", err)
	}
	if got := strings.Count(result, "<p>"); got != 2 {
		t.Fatalf("PDF 应保持逐行版式（2 个段落），实际 %d 个\n%s", got, result)
	}
}

// TestRowEndsBlock 块结束判定：行尾是脚注角标/上下标时向前找普通文本；
// 纯图片行视为块结束
func TestRowEndsBlock(t *testing.T) {
	fnEle := HtmlEle{Name: "text", IsFn: true, Newline: false}
	normalEnd := HtmlEle{Name: "text", Newline: true}
	if !rowEndsBlock([]HtmlEle{normalEnd, fnEle}) {
		t.Fatal("行尾是脚注角标时应取其前普通文本元素的 newline=true 判为块结束")
	}
	normalCont := HtmlEle{Name: "text", Newline: false}
	if rowEndsBlock([]HtmlEle{normalCont, fnEle}) {
		t.Fatal("行尾是脚注角标、前面普通文本无 newline 时应判为续行")
	}
	img := HtmlEle{Name: "image"}
	if !rowEndsBlock([]HtmlEle{img}) {
		t.Fatal("纯图片行应判为块结束")
	}
}

// fixtureScreenTextOff 构造带 offset/len 与 newline 开关的文本元素（模拟逐字符 SVG 的真实属性）
func fixtureScreenTextOff(x, w, offset, length int, y, text string, newline bool) string {
	nlAttr := ""
	if newline {
		nlAttr = ` newline="true"`
	}
	return `<text x="` + strconv.Itoa(x) + `" y="` + y + `" width="` + strconv.Itoa(w) +
		`.000000" top="` + y + `" height="30.000000" style="font-size:20px;fill:rgb(0, 0, 0);font-family:'PingFang SC';" offset="` +
		strconv.Itoa(offset) + `" len="` + strconv.Itoa(length) + `"` + nlAttr + `>` + text + `</text>`
}

// TestWrapGapFallbackByOffset 行尾缺失 newline 标记时（如行尾是脚注角标，
// 生成器会漏打块结束标记），用 offset 间隙兜底：续行间隙实测恒为 5、段落间隙 ≥24
func TestWrapGapFallbackByOffset(t *testing.T) {
	// 标记缺失 + 间隙 5（续行特征）：合并
	cont := &SvgContent{ChapterID: "ch1", Contents: []string{
		fixtureScreenPage(726,
			fixtureScreenTextOff(30, 660, 0, 4, "100", "上一行没有标记", false),
			fixtureScreenTextOff(30, 500, 9, 4, "140", "续行接上。", false),
		),
	}}
	result, _, err := OneByOneHtml(eBookTypeEpub, 1, cont, nil, nil)
	if err != nil {
		t.Fatalf("OneByOneHtml err=%v", err)
	}
	if got := strings.Count(result, "<p>"); got != 1 {
		t.Fatalf("间隙 %d 属续行特征应合并为 1 段，实际 %d 段\n%s", 9-4, got, result)
	}

	// 标记缺失 + 间隙远超续行特征：不合并（块结束标记被生成器漏打）
	sep := &SvgContent{ChapterID: "ch1", Contents: []string{
		fixtureScreenPage(726,
			fixtureScreenTextOff(30, 660, 0, 4, "100", "标题带角标收尾", false),
			fixtureScreenTextOff(30, 500, 400, 4, "140", "正文另一段。", false),
		),
	}}
	result2, _, err := OneByOneHtml(eBookTypeEpub, 1, sep, nil, nil)
	if err != nil {
		t.Fatalf("OneByOneHtml err=%v", err)
	}
	if got := strings.Count(result2, "<p>"); got != 2 {
		t.Fatalf("间隙 %d 属段落特征不应合并，期望 2 段，实际 %d 段\n%s", 400-4, got, result2)
	}
}

// TestDedupePageOverlap 服务端分页会把上一页末行重复渲染到下一页首行（issue #375），
// 边界处文本完全相同的行只保留一份；拼接断句后不产生重复句子
func TestDedupePageOverlap(t *testing.T) {
	sc := &SvgContent{ChapterID: "ch1", Contents: []string{
		fixtureScreenPage(726,
			fixtureScreenTextNL(30, 660, "", "100", "正文段落内容。", true),
			fixtureScreenTextNL(30, 660, "", "140", "被截断的句子", false),
		),
		fixtureScreenPage(726,
			fixtureScreenTextNL(30, 660, "", "100", "被截断的句子", false),
			fixtureScreenTextNL(30, 500, "", "140", "翻页后接续。", true),
		),
	}}

	for _, eType := range []string{eBookTypeEpub, eBookTypeHtml, eBookTypePdf} {
		result, _, err := OneByOneHtml(eType, 1, sc, nil, nil)
		if err != nil {
			t.Fatalf("%s OneByOneHtml err=%v", eType, err)
		}
		if got := strings.Count(result, "被截断的句子"); got != 1 {
			t.Fatalf("%s：页边界重复行应去重，出现 %d 次\n%s", eType, got, result)
		}
		if eType == eBookTypePdf {
			continue
		}
		if got := strings.Count(result, "<p>"); got != 2 {
			t.Fatalf("%s：去重后应剩 2 个段落，实际 %d 个\n%s", eType, got, result)
		}
		// 段落一：页边界前的完整段；段落二：跨页续行（重复行已去重）
		para1 := firstParagraph(t, result)
		if !strings.Contains(para1, "正文段落内容。") || strings.Contains(para1, "被截断的句子") {
			t.Fatalf("%s：页边界前的完整段不应混入续行\n%s", eType, para1)
		}
		rest := result[strings.Index(result, "</p>")+4:]
		para2 := firstParagraph(t, rest)
		if !strings.Contains(para2, "被截断的句子") || !strings.Contains(para2, "翻页后接续。") {
			t.Fatalf("%s：去重后的跨页段落应完整衔接\n%s", eType, para2)
		}
	}
}

// TestDedupePageOverlapKeepsDistinct 页边界两侧文本不同时不去重
func TestDedupePageOverlapKeepsDistinct(t *testing.T) {
	sc := &SvgContent{ChapterID: "ch1", Contents: []string{
		fixtureScreenPage(726, fixtureScreenTextNL(30, 660, "", "100", "上一页末行。", true)),
		fixtureScreenPage(726, fixtureScreenTextNL(30, 660, "", "100", "下一页首行。", true)),
	}}
	result, _, err := OneByOneHtml(eBookTypeEpub, 1, sc, nil, nil)
	if err != nil {
		t.Fatalf("OneByOneHtml err=%v", err)
	}
	if got := strings.Count(result, "<p>"); got != 2 {
		t.Fatalf("不同文本不应去重，期望 2 个段落，实际 %d 个\n%s", got, result)
	}
}
