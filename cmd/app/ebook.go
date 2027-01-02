package app

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yann0917/dedao-dl/services"
	"github.com/yann0917/dedao-dl/utils"
)

// EbookDetail 电子书详情
func EbookDetail(id int) (detail *services.EbookDetail, err error) {
	courseDetail, err := CourseDetail(CateEbook, id)
	if err != nil {
		return
	}
	enID := courseDetail.Enid
	detail, err = getService().EbookDetail(enID)

	return
}

func EbookDetailByEnID(enID string) (detail *services.EbookDetail, err error) {
	detail, err = getService().EbookDetail(enID)

	return
}

func EbookInfo(enID string) (info *services.EbookInfo, err error) {
	token, err1 := getService().EbookReadToken(enID)
	if err1 != nil {
		err = err1
		return
	}

	info, err = getService().EbookInfo(token.Token)
	return
}

// downloadPageLayout 按屏幕尺寸下载的版式，参数集取自官方网页端「单栏」模式
// （JS 常量表 Pe[SINGLE_PAGE] + 真实抓包 1000×900）：width=窗口宽原值、direction 1、
// margin 90/90/0/100、count 2。整屏页单次负载小、请求形态与官方单栏阅读完全一致。
// 字号用 16（与旧版下载产物及阅读器默认一致）：字号直接落到 SVG 文本样式并原样
// 进入 HTML，发 20 会让正文比旧版大 25%。每章按 is_end 翻多批，下游管线按多页列表处理
var downloadPageLayout = services.EbookPageLayout{
	Width:        1000,
	Height:       900,
	FontSize:     16,
	LineHeight:   2,
	FontFamily:   "pingfang",
	Direction:    1,
	Density:      2,
	MarginLeft:   90,
	MarginRight:  90,
	MarginTop:    0,
	MarginBottom: 100,
}

// downloadPageCount 单栏模式官方每次请求取 2 页；与官方一致以保持请求形态
const downloadPageCount = 2

func EbookPage(enID string) (info *services.EbookInfo, svgContent utils.SvgContents, err error) {
	token, err1 := getService().EbookReadToken(enID)
	if err1 != nil {
		err = err1
		return
	}

	info, err = getService().EbookInfo(token.Token)
	if err != nil {
		return
	}

	bookStart := time.Now()
	fmt.Printf("[ebook] 开始下载：%d 个章节，版式 %dx%d @%dpx（density=%d margin=%d/%d/%d/%d）\n",
		len(info.BookInfo.Orders), downloadPageLayout.Width, downloadPageLayout.Height,
		downloadPageLayout.FontSize, downloadPageLayout.Density,
		downloadPageLayout.MarginLeft, downloadPageLayout.MarginRight,
		downloadPageLayout.MarginTop, downloadPageLayout.MarginBottom)

	// 使用 channel 来收集结果和错误
	type result struct {
		content *utils.SvgContent
		err     error
	}

	resultChan := make(chan result, len(info.BookInfo.Orders))
	var mu sync.Mutex
	var svgContents utils.SvgContents

	// 池大小限制为 1，同一时刻只有一个章节在请求
	wgp := utils.NewWaitGroupPool(1)
	for i, order := range info.BookInfo.Orders {
		wgp.Add()
		go func(i int, order services.EbookOrders) {
			defer wgp.Done()

			index, count, offset := 0, downloadPageCount, 0
			stats := &downloadStats{}
			svgList, err1 := generateEbookPages(enID, order.ChapterID, token.Token, index, count, offset, stats)

			if err1 != nil {
				resultChan <- result{nil, fmt.Errorf("章节 %s 处理失败: %v", order.ChapterID, err1)}
				return
			}

			content := &utils.SvgContent{
				Contents:   svgList,
				ChapterID:  order.ChapterID,
				OrderIndex: i,
			}

			resultChan <- result{content, nil}
		}(i, order)
	}

	// 等待所有 goroutine 完成
	go func() {
		wgp.Wait()
		close(resultChan)
	}()

	// 收集结果
	var firstError error
	totalPages := 0
	for res := range resultChan {
		if res.err != nil {
			if firstError == nil {
				firstError = res.err
			}
			fmt.Printf("错误: %v\n", res.err)
			continue
		}

		if res.content != nil {
			mu.Lock()
			svgContents = append(svgContents, res.content)
			totalPages += len(res.content.Contents)
			mu.Unlock()
		}
	}

	// 如果有错误且没有成功的内容，返回错误
	if firstError != nil && len(svgContents) == 0 {
		err = firstError
		return
	}

	// 如果有部分成功，继续处理，但打印警告
	if firstError != nil {
		fmt.Printf("警告: 部分章节处理失败，但继续处理成功的章节\n")
	}

	fmt.Printf("[ebook] 全部章节请求完成：%d/%d 章、共 %d 页、耗时 %v\n",
		len(svgContents), len(info.BookInfo.Orders), totalPages, time.Since(bookStart).Round(time.Second))

	svgContent = svgContents
	return
}

// downloadStats 记录单章的 get_pages 请求情况，用于章节级日志与现场排查
type downloadStats struct {
	requests int
}

func generateEbookPages(enid, chapterID, token string, index, count, offset int, stats *downloadStats) (svgList []string, err error) {
	if index == 0 {
		if cachedPages, found := services.LoadFromCache(enid, chapterID, downloadPageLayout); found {
			fmt.Printf("使用缓存内容：%s（%d 页）\n", chapterID, len(cachedPages))
			return cachedPages, nil
		}
	}

	if index == 0 {
		fmt.Printf("下载章节 %s\n", chapterID)
	}
	start := time.Now()
	pageList, err := getService().EbookPagesSized(chapterID, token, index, count, offset, downloadPageLayout)
	if err != nil {
		return nil, fmt.Errorf("获取章节页面失败: %v", err)
	}
	stats.requests++
	cost := time.Since(start).Round(time.Millisecond)

	// 添加 nil 检查
	if pageList == nil {
		return nil, fmt.Errorf("章节 %s 返回的页面数据为空", chapterID)
	}

	if pageList.Pages == nil {
		return nil, fmt.Errorf("章节 %s 的页面列表为空", chapterID)
	}

	if len(pageList.Pages) == 0 {
		fmt.Printf("[get_pages] 章节 %s index=%d 返回 0 页（is_end=%v，耗时 %v）\n", chapterID, index, pageList.IsEnd, cost)
		fmt.Printf("警告: 章节 %s 没有页面内容\n", chapterID)
		return []string{}, nil
	}

	for _, item := range pageList.Pages {
		desContents := DecryptAES(item.Svg)
		// 调试用：保存解密后的原始 XHTML（chapterID 即文件名），方便定位解析/渲染问题
		// 按 enid 建子目录，区分不同书籍的 debug 内容
		// saveDebug(enid, chapterID, desContents)
		svgList = append(svgList, desContents)
	}

	// 页区间日志：get_pages 响应自带每页文本字节区间（begin/end_offset）。
	// 相邻页区间若重叠，即实锤服务端渲染切片把边界行画进两页（issue #375 的重复行）；
	// 无重叠则重复另有原因，可据此排查请求姿势
	ranges := make([]string, 0, len(pageList.Pages))
	prevEnd := int64(-1)
	overlapAt := ""
	for i, item := range pageList.Pages {
		ranges = append(ranges, fmt.Sprintf("[%d,%d)", item.BeginOffset, item.EndOffset))
		if prevEnd >= 0 && item.BeginOffset < prevEnd {
			overlapAt = fmt.Sprintf("注意：本批第 %d 页与前一页文本区间重叠（begin %d < 上页 end %d）",
				i+1, item.BeginOffset, prevEnd)
		}
		prevEnd = item.EndOffset
	}

	fmt.Printf("[get_pages] 章节 %s index=%d → %d 页 is_end=%v 区间 %s（耗时 %v）\n",
		chapterID, index, len(pageList.Pages), pageList.IsEnd, strings.Join(ranges, " "), cost)
	if overlapAt != "" {
		fmt.Println(overlapAt)
	}
	if len(pageList.Pages) < count && !pageList.IsEnd {
		fmt.Printf("[get_pages] 章节 %s 本批返回页数少于请求数（%d<%d），可能是服务端单次上限，将继续按 is_end 翻页\n",
			chapterID, len(pageList.Pages), count)
	}

	if !pageList.IsEnd {
		index += count
		count = downloadPageCount
		list, err1 := generateEbookPages(enid, chapterID, token, index, count, offset, stats)
		if err1 != nil {
			return nil, fmt.Errorf("获取更多页面失败: %v", err1)
		}

		svgList = append(svgList, list...)
	}

	if index == 0 {
		fmt.Printf("章节 %s 下载完成（共 %d 页，%d 次请求）\n", chapterID, len(svgList), stats.requests)

		// Save to cache
		if err := services.SaveToCache(enid, chapterID, downloadPageLayout, svgList); err != nil {
			fmt.Printf("警告: 无法缓存章节 %s: %v\n", chapterID, err)
		} else {
			fmt.Printf("已缓存章节 %s\n", chapterID)
		}
	}

	return
}

// saveDebug 调试用：将解密后的原始内容 保存到 output/debug/<enid> 目录
func saveDebug(enid, chapterID string, content string) {
	dir, err := utils.Mkdir(utils.OutputDir, "debug", enid)
	if err != nil {
		return
	}
	filePath := filepath.Join(dir, chapterID)
	if err := os.WriteFile(filePath, []byte(content), 0644); err != nil {
		fmt.Printf("警告: 保存调试内容 失败 %s: %v\n", filePath, err)
	}
}

// PKCS7Unpad 实现PKCS7去填充
func PKCS7Unpad(data []byte) []byte {
	length := len(data)
	if length == 0 {
		return data
	}
	unpadding := int(data[length-1])
	if unpadding == 0 || unpadding > length {
		return data
	}
	return data[:(length - unpadding)]
}

// DecryptAES 实现AES - CBC解密
func DecryptAES(contents string) string {
	ciphertext, err := base64.StdEncoding.DecodeString(contents)
	if err != nil {
		fmt.Println("Base64解码错误:", err)
		return ""
	}

	key := []byte("3e4r06tjkpjcevlbslr3d96gdb5ahbmo")
	iv := []byte("6fd89a1b3a7f48fb")

	block, err := aes.NewCipher(key)
	if err != nil {
		return ""
	}

	blockSize := block.BlockSize()
	// CryptBlocks 要求密文长度必须是 block 大小的整数倍，否则会 panic
	if len(ciphertext) == 0 || len(ciphertext)%blockSize != 0 {
		return ""
	}
	mode := cipher.NewCBCDecrypter(block, iv[:blockSize])
	plaintext := make([]byte, len(ciphertext))
	mode.CryptBlocks(plaintext, ciphertext)

	plaintext = PKCS7Unpad(plaintext)
	return string(plaintext)
}
