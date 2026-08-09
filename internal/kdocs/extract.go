package kdocs

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
)

// ExtractOptions controls browser extract behaviour.
type ExtractOptions struct {
	// ChromeExec optional path to chrome/chromium.
	ChromeExec string
	// WaitAfterLoad extra settle time after first load for XHR/ksheet.
	WaitAfterLoad time.Duration
	// Timeout overall extract budget.
	Timeout time.Duration
	// MaxBodies caps how many network response bodies we fetch.
	MaxBodies int
	// MaxBodyBytes skips bodies larger than this.
	MaxBodyBytes int64
	Logger       *slog.Logger
}

func (o *ExtractOptions) withDefaults() ExtractOptions {
	out := *o
	if out.WaitAfterLoad <= 0 {
		out.WaitAfterLoad = 8 * time.Second
	}
	if out.Timeout <= 0 {
		out.Timeout = 90 * time.Second
	}
	if out.MaxBodies <= 0 {
		out.MaxBodies = 80
	}
	if out.MaxBodyBytes <= 0 {
		out.MaxBodyBytes = 8 << 20 // 8 MiB
	}
	if out.Logger == nil {
		out.Logger = slog.Default()
	}
	if out.ChromeExec == "" {
		out.ChromeExec = strings.TrimSpace(os.Getenv("CHROME_BIN"))
	}
	return out
}

// ExtractShareLinks opens a kdocs/wps document URL in headless Chrome and
// harvests 移动云盘 share links from network payloads + page text.
//
// Requires a local Chromium/Chrome (or CHROME_BIN). Designed for share-link
// collection (not full card metadata like 139meida docimport).
func ExtractShareLinks(ctx context.Context, docURL string, opt ExtractOptions) ([]string, error) {
	docURL = strings.TrimSpace(docURL)
	if docURL == "" {
		return nil, errors.New("empty document url")
	}
	if !isAllowedDocURL(docURL) {
		return nil, fmt.Errorf("unsupported document host (want kdocs.cn / wps.cn): %s", docURL)
	}
	o := opt.withDefaults()

	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()

	allocOpts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("headless", true),
		chromedp.Flag("disable-gpu", true),
		chromedp.Flag("no-first-run", true),
		chromedp.Flag("no-default-browser-check", true),
		chromedp.Flag("disable-background-networking", true),
		chromedp.Flag("disable-sync", true),
		chromedp.Flag("disable-extensions", true),
		chromedp.UserAgent("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"),
	)
	if chromeNoSandbox() {
		allocOpts = append(allocOpts, chromedp.NoSandbox)
	}
	if o.ChromeExec != "" {
		allocOpts = append(allocOpts, chromedp.ExecPath(o.ChromeExec))
	}

	allocCtx, cancelAlloc := chromedp.NewExecAllocator(ctx, allocOpts...)
	defer cancelAlloc()
	tabCtx, cancelTab := chromedp.NewContext(allocCtx)
	defer cancelTab()

	var (
		mu       sync.Mutex
		links    []string
		bodyN    int
		reqMeta  = map[network.RequestID]network.ResourceType{}
		interesting = map[network.RequestID]bool{}
	)
	addLinks := func(found []string) {
		if len(found) == 0 {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		links = MergeUnique(links, found...)
	}

	chromedp.ListenTarget(tabCtx, func(ev interface{}) {
		switch e := ev.(type) {
		case *network.EventRequestWillBeSent:
			if e.Request == nil {
				return
			}
			reqMeta[e.RequestID] = e.Type
			u := strings.ToLower(e.Request.URL)
			// Capture document/XHR/fetch that may carry otl/ksheet payloads.
			if strings.Contains(u, "kdocs") || strings.Contains(u, "wps") ||
				strings.Contains(u, "weboffice") || strings.Contains(u, "otl") ||
				strings.Contains(u, "ksheet") || strings.Contains(u, "drive") ||
				strings.Contains(u, "yun.139") || strings.Contains(u, "caiyun.139") {
				interesting[e.RequestID] = true
			}
			// Always note direct 139 URLs in request line.
			if found := ScanText(e.Request.URL); len(found) > 0 {
				addLinks(found)
			}
		case *network.EventResponseReceived:
			if e.Response == nil {
				return
			}
			if found := ScanText(e.Response.URL); len(found) > 0 {
				addLinks(found)
			}
			// Mark JSON/binary-ish responses for body pull.
			ct := strings.ToLower(e.Response.MimeType)
			if strings.Contains(ct, "json") || strings.Contains(ct, "text") ||
				strings.Contains(ct, "octet") || strings.Contains(ct, "protobuf") ||
				strings.Contains(ct, "xml") || ct == "" {
				interesting[e.RequestID] = true
			}
		case *network.EventLoadingFinished:
			id := e.RequestID
			if !interesting[id] {
				return
			}
			mu.Lock()
			if bodyN >= o.MaxBodies {
				mu.Unlock()
				return
			}
			bodyN++
			mu.Unlock()

			// Fetch body asynchronously in the tab context.
			go func(reqID network.RequestID) {
				bctx, bcancel := context.WithTimeout(tabCtx, 15*time.Second)
				defer bcancel()
				body, err := network.GetResponseBody(reqID).Do(bctx)
				if err != nil || len(body) == 0 {
					return
				}
				if int64(len(body)) > o.MaxBodyBytes {
					// Still scan a prefix — ksheet URLs often appear early.
					if int64(len(body)) > o.MaxBodyBytes {
						body = body[:o.MaxBodyBytes]
					}
				}
				addLinks(ScanBytes(body))
			}(id)
		}
	})

	o.Logger.Info("kdocs extract navigate", "url", docURL)
	if err := chromedp.Run(tabCtx,
		network.Enable(),
		chromedp.Navigate(docURL),
		chromedp.WaitReady("body", chromedp.ByQuery),
	); err != nil {
		return nil, fmt.Errorf("navigate: %w", err)
	}

	// Best-effort dismiss common login/mask overlays.
	_ = chromedp.Run(tabCtx, chromedp.Evaluate(`(() => {
  const texts = ['暂不登录','以后再说','关闭','我知道了','取消'];
  for (const t of texts) {
    const nodes = Array.from(document.querySelectorAll('button,a,div,span'));
    for (const n of nodes) {
      const s = (n.innerText || n.textContent || '').trim();
      if (s === t || s.includes(t)) { try { n.click(); } catch(e) {} }
    }
  }
  return true;
})()`, nil))

	// Settle for XHR / ksheet binary loads.
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(o.WaitAfterLoad):
	}

	// Page HTML + innerText scan.
	var html, text string
	_ = chromedp.Run(tabCtx,
		chromedp.OuterHTML("html", &html, chromedp.ByQuery),
		chromedp.Evaluate(`document.body ? (document.body.innerText || '') : ''`, &text),
	)
	addLinks(ScanText(html))
	addLinks(ScanText(text))

	// Also try documentElement binary via base64 for UTF-16 leftovers in scripts.
	var b64 string
	_ = chromedp.Run(tabCtx, chromedp.Evaluate(`(() => {
  try {
    const s = document.documentElement ? document.documentElement.outerHTML : '';
    return btoa(unescape(encodeURIComponent(s.slice(0, 2000000))));
  } catch (e) { return ''; }
})()`, &b64))
	if b64 != "" {
		if raw, err := base64.StdEncoding.DecodeString(b64); err == nil {
			addLinks(ScanBytes(raw))
		}
	}

	// Give in-flight GetResponseBody goroutines a moment.
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
	}

	mu.Lock()
	out := append([]string(nil), links...)
	mu.Unlock()
	if len(out) == 0 {
		// One more soft wait + rescan text (slow docs).
		_ = chromedp.Run(tabCtx, chromedp.Sleep(3*time.Second))
		_ = chromedp.Run(tabCtx, chromedp.Evaluate(`document.body ? (document.body.innerText || '') : ''`, &text))
		addLinks(ScanText(text))
		mu.Lock()
		out = append([]string(nil), links...)
		mu.Unlock()
	}

	o.Logger.Info("kdocs extract done", "links", len(out), "bodies", bodyN)
	if len(out) == 0 {
		return nil, errors.New("no 139 share links found in document (try longer -kdocs-wait or check URL is public)")
	}
	return out, nil
}

func isAllowedDocURL(raw string) bool {
	low := strings.ToLower(raw)
	return strings.Contains(low, "kdocs.cn") ||
		strings.Contains(low, "wps.cn") ||
		strings.Contains(low, "docs.qq.com") // reserved; scan still runs if opened
}

func chromeNoSandbox() bool {
	switch strings.TrimSpace(strings.ToLower(os.Getenv("CHROME_NO_SANDBOX"))) {
	case "0", "false", "no", "off":
		return false
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	return true
}
