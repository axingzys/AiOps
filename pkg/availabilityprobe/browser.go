package availabilityprobe

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
)

var browserSlots = make(chan struct{}, 2)

func browserProbe(ctx context.Context, c Config) Result {
	select {
	case browserSlots <- struct{}{}:
		defer func() { <-browserSlots }()
	default:
		return Result{Status: "unknown", Message: "浏览器探测繁忙，等待下一轮"}
	}
	path := ""
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "chrome"} {
		if p, e := exec.LookPath(name); e == nil {
			path = p
			break
		}
	}
	if path == "" {
		return Result{Status: "unknown", Message: "执行节点未安装 Chrome 或 Chromium"}
	}
	profile, e := os.MkdirTemp("", "opshub-browser-")
	if e != nil {
		return Result{Status: "unknown", Message: "浏览器临时环境不可创建"}
	}
	defer os.RemoveAll(profile)
	if prepareBrowserProfile(profile) != nil {
		return Result{Status: "unknown", Message: "浏览器运行账号不可初始化"}
	}
	opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	opts = append(opts, chromedp.ExecPath(path), chromedp.NoSandbox, chromedp.Flag("disable-dev-shm-usage", true), chromedp.Flag("disable-gpu", true))
	opts = append(opts, chromedp.UserDataDir(profile), chromedp.Flag("disable-crash-reporter", true), chromedp.ModifyCmdFunc(func(cmd *exec.Cmd) { configureBrowserCommand(cmd, profile) }))
	if !c.VerifyTLS {
		opts = append(opts, chromedp.Flag("ignore-certificate-errors", true))
	}
	alloc, cancel := chromedp.NewExecAllocator(ctx, opts...)
	defer cancel()
	tab, closeTab := chromedp.NewContext(alloc)
	defer closeTab()
	var mu sync.Mutex
	mainFrame := ""
	documentCode := 0
	chromedp.ListenTarget(tab, func(event any) {
		if e, ok := event.(*network.EventResponseReceived); ok && e.Type == network.ResourceTypeDocument {
			mu.Lock()
			if mainFrame == "" {
				mainFrame = string(e.FrameID)
			}
			if string(e.FrameID) == mainFrame {
				documentCode = int(e.Response.Status)
			}
			mu.Unlock()
		}
	})
	headers := network.Headers{}
	for k, v := range c.Request.Headers {
		headers[k] = v
	}
	tasks := chromedp.Tasks{network.Enable(), network.SetExtraHTTPHeaders(headers), chromedp.Navigate(c.Target), chromedp.WaitReady("body", chromedp.ByQuery)}
	if c.Options.BrowserSelector != "" {
		tasks = append(tasks, chromedp.WaitVisible(c.Options.BrowserSelector, chromedp.ByQuery))
	}
	var body string
	tasks = append(tasks, chromedp.Evaluate(`document.body ? document.body.innerText.slice(0,2097152) : ""`, &body))
	if chromedp.Run(tab, tasks) != nil {
		return Result{Status: "abnormal", Message: "浏览器页面加载或元素检查失败"}
	}
	mu.Lock()
	code := documentCode
	mu.Unlock()
	r := Result{Status: "normal", Message: "浏览器页面检查正常", Code: code, Observed: "页面加载完成"}
	if code == 0 || !CodeAllowed(code, c.AcceptedCodes) {
		r.Status = "abnormal"
		r.Message = "浏览器页面状态码不符合条件"
	}
	if c.Options.Keyword != "" && strings.Contains(body, c.Options.Keyword) == c.Options.InvertKeyword {
		r.Status = "abnormal"
		r.Message = "浏览器页面内容不符合条件"
	}
	return r
}
