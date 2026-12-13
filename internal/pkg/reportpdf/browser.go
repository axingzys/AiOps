package reportpdf

import (
	"context"
	"errors"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

var pdfBrowserSlots = make(chan struct{}, 2)

type PDFPageOptions struct {
	Brand       string
	Title       string
	HeaderRight string
	ReportNo    string
}

// HTMLToPDF converts a self-contained HTML document into a landscape A4 PDF.
// Exposed as a variable so unit tests can inject a stub without Chromium.
var HTMLToPDF = func(ctx context.Context, htmlContent string, opts PDFPageOptions) ([]byte, error) {
	return renderHTMLWithChromium(ctx, htmlContent, opts)
}

func FindChromiumBinary() string {
	if env := strings.TrimSpace(os.Getenv("OPSHUB_PDF_CHROME_PATH")); env != "" {
		if _, err := os.Stat(env); err == nil {
			return env
		}
	}
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "chrome"} {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	return ""
}

func renderHTMLWithChromium(ctx context.Context, htmlContent string, opts PDFPageOptions) ([]byte, error) {
	browserPath := FindChromiumBinary()
	if browserPath == "" {
		return nil, errors.New("未找到 Chromium 浏览器，无法生成 PDF 报告")
	}
	select {
	case pdfBrowserSlots <- struct{}{}:
		defer func() { <-pdfBrowserSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	renderCtx, cancelTimeout := context.WithTimeout(ctx, 60*time.Second)
	defer cancelTimeout()

	tempDir, err := os.MkdirTemp("", "opshub-pdf-")
	if err != nil {
		return nil, fmt.Errorf("创建 PDF 临时目录失败: %w", err)
	}
	defer os.RemoveAll(tempDir)
	if err := os.Chmod(tempDir, 0o755); err != nil {
		return nil, fmt.Errorf("设置 PDF 临时目录权限失败: %w", err)
	}
	if err := prepareBrowserPath(tempDir); err != nil {
		return nil, fmt.Errorf("初始化 PDF 浏览器运行目录失败: %w", err)
	}

	htmlPath := filepath.Join(tempDir, "report.html")
	if err := os.WriteFile(htmlPath, []byte(htmlContent), 0o644); err != nil {
		return nil, fmt.Errorf("写入 PDF 临时 HTML 失败: %w", err)
	}
	if err := prepareBrowserPath(htmlPath); err != nil {
		return nil, fmt.Errorf("设置 PDF 临时 HTML 权限失败: %w", err)
	}

	allocOpts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	allocOpts = append(allocOpts,
		chromedp.ExecPath(browserPath),
		chromedp.NoSandbox,
		chromedp.Flag("disable-dev-shm-usage", true),
		chromedp.Flag("disable-gpu", true),
		chromedp.Flag("disable-crash-reporter", true),
		chromedp.Flag("headless", "new"),
		chromedp.UserDataDir(tempDir),
		chromedp.ModifyCmdFunc(func(cmd *exec.Cmd) { configureBrowserCommand(cmd, tempDir) }),
	)
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(renderCtx, allocOpts...)
	defer cancelAlloc()

	tabCtx, cancelTab := chromedp.NewContext(allocCtx)
	defer cancelTab()

	headerHTML, footerHTML := buildRunningChromeTemplates(opts)
	var pdfBytes []byte
	tasks := chromedp.Tasks{
		chromedp.Navigate("file://" + htmlPath),
		chromedp.WaitReady("body", chromedp.ByQuery),
		chromedp.ActionFunc(func(c context.Context) error {
			buf, _, err := page.PrintToPDF().
				WithLandscape(true).
				WithPaperWidth(11.69).
				WithPaperHeight(8.27).
				WithMarginTop(0.55).
				WithMarginBottom(0.55).
				WithMarginLeft(0.45).
				WithMarginRight(0.45).
				WithPrintBackground(true).
				WithDisplayHeaderFooter(true).
				WithHeaderTemplate(headerHTML).
				WithFooterTemplate(footerHTML).
				Do(c)
			if err != nil {
				return err
			}
			pdfBytes = buf
			return nil
		}),
	}
	if err := chromedp.Run(tabCtx, tasks); err != nil {
		return nil, fmt.Errorf("生成 PDF 失败: %w", err)
	}
	return pdfBytes, nil
}

func buildRunningChromeTemplates(opts PDFPageOptions) (header, footer string) {
	brand := strings.TrimSpace(opts.Brand)
	leftHeader := strings.TrimSpace(opts.Title)
	if brand != "" {
		leftHeader = brand + " · " + leftHeader
	}
	header = fmt.Sprintf(
		`<div style="width:100%%;padding:0 18px 4px;border-bottom:1px solid #CBD5E1;display:flex;justify-content:space-between;align-items:center;font-family:'Noto Sans CJK SC','Microsoft YaHei',sans-serif;font-size:8px;color:#64748B;"><span>%s</span><span>%s</span></div>`,
		html.EscapeString(leftHeader),
		html.EscapeString(opts.HeaderRight),
	)
	footer = fmt.Sprintf(
		`<div style="width:100%%;padding:4px 18px 0;border-top:1px solid #E2E8F0;display:flex;justify-content:space-between;align-items:center;font-family:'Noto Sans CJK SC','Microsoft YaHei',sans-serif;font-size:8px;color:#64748B;"><span>报告编号  %s</span><span>第 <span class="pageNumber"></span> 页 / 共 <span class="totalPages"></span> 页</span></div>`,
		html.EscapeString(opts.ReportNo),
	)
	return header, footer
}
