package kdocs

import (
	"context"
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

const (
	defaultMaxBodies     = 300
	defaultMaxBodyBytes  = 16 << 20
	defaultWaitAfterLoad = 12 * time.Second
	defaultTimeout       = 5 * time.Minute
)

type ExtractOptions struct {
	ChromeExec    string
	WaitAfterLoad time.Duration
	Timeout       time.Duration
	MaxBodies     int
	MaxBodyBytes  int64
	Logger        *slog.Logger
}

func (o *ExtractOptions) withDefaults() ExtractOptions {
	out := *o
	if out.WaitAfterLoad <= 0 {
		out.WaitAfterLoad = defaultWaitAfterLoad
	}
	if out.Timeout <= 0 {
		out.Timeout = defaultTimeout
	}
	if out.MaxBodies <= 0 {
		out.MaxBodies = defaultMaxBodies
	}
	if out.MaxBodyBytes <= 0 {
		out.MaxBodyBytes = defaultMaxBodyBytes
	}
	if out.Logger == nil {
		out.Logger = slog.Default()
	}
	if out.ChromeExec == "" {
		out.ChromeExec = strings.TrimSpace(os.Getenv("CHROME_BIN"))
	}
	return out
}

func ExtractShareLinks(ctx context.Context, docURL string, opt ExtractOptions) ([]string, error) {
	docURL = strings.TrimSpace(docURL)
	if docURL == "" {
		return nil, errors.New("empty document url")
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
		chromedp.UserAgent("Mozilla/5.0 (iPhone; CPU iPhone OS 16_6 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148"),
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
		mu          sync.Mutex
		links       []string
		bodyN       int
		otlBodies   int
		reqURL      = map[network.RequestID]string{}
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
			mu.Lock()
			reqURL[e.RequestID] = e.Request.URL
			// Cap map size roughly
			if len(reqURL) > 512 {
				for k := range reqURL {
					delete(reqURL, k)
					if len(reqURL) <= 400 {
						break
					}
				}
			}
			mu.Unlock()
			u := strings.ToLower(e.Request.URL)
			if strings.Contains(u, "kdocs") || strings.Contains(u, "wps") ||
				strings.Contains(u, "weboffice") || strings.Contains(u, "otl") ||
				strings.Contains(u, "ksheet") || strings.Contains(u, "drive") ||
				strings.Contains(u, "yun.139") || strings.Contains(u, "caiyun.139") ||
				IsKDocsOTLOpenURL(e.Request.URL) {
				interesting[e.RequestID] = true
			}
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
			ct := strings.ToLower(e.Response.MimeType)
			if strings.Contains(ct, "json") || strings.Contains(ct, "text") ||
				strings.Contains(ct, "octet") || strings.Contains(ct, "protobuf") ||
				strings.Contains(ct, "xml") || ct == "" ||
				IsKDocsOTLOpenURL(e.Response.URL) {
				interesting[e.RequestID] = true
			}
			mu.Lock()
			reqURL[e.RequestID] = e.Response.URL
			mu.Unlock()
		case *network.EventLoadingFinished:
			id := e.RequestID
			mu.Lock()
			urlStr := reqURL[id]
			isOTL := IsKDocsOTLOpenURL(urlStr) || interesting[id] && strings.Contains(strings.ToLower(urlStr), "otl")
			// Always harvest OTL even past MaxBodies; otherwise cap.
			if !isOTL {
				if bodyN >= o.MaxBodies {
					mu.Unlock()
					return
				}
				if !interesting[id] && bodyN > o.MaxBodies*3/4 {
					mu.Unlock()
					return
				}
			}
			bodyN++
			if isOTL {
				otlBodies++
			}
			mu.Unlock()

			go func(reqID network.RequestID, otl bool, src string) {
				bctx, bcancel := context.WithTimeout(tabCtx, 30*time.Second)
				defer bcancel()
				body, err := network.GetResponseBody(reqID).Do(bctx)
				if err != nil || len(body) == 0 {
					return
				}
				limit := o.MaxBodyBytes
				if otl && limit < 32<<20 {
					limit = 32 << 20
				}
				if int64(len(body)) > limit {
					body = body[:limit]
				}
				found := ScanBytes(body)
				if otl {
					o.Logger.Info("otl body harvested", "url", src, "bytes", len(body), "links", len(found))
				}
				addLinks(found)
			}(id, isOTL, urlStr)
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

	// Wait for OTL model (outline docs) — share URLs live in APP._otl_data_, not DOM.
	var otlReady bool
	for i := 0; i < 40; i++ {
		_ = chromedp.Run(tabCtx, chromedp.Evaluate(`(() => {
  try { return !!(globalThis.APP && globalThis.APP._otl_data_ && globalThis.APP._ready); }
  catch (e) { return false; }
})()`, &otlReady))
		if otlReady {
			o.Logger.Info("kdocs OTL model ready", "sec", i)
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}

	// Primary harvest for OTL: stringify in-page model (network body often "invalid context").
	var otlJSON string
	_ = chromedp.Run(tabCtx, chromedp.Evaluate(`(() => {
  try {
    const d = globalThis.APP && globalThis.APP._otl_data_;
    if (!d) return '';
    return JSON.stringify(d);
  } catch (e) { return ''; }
})()`, &otlJSON))
	if otlJSON != "" {
		found := ScanText(otlJSON)
		addLinks(found)
		o.Logger.Info("kdocs OTL model scan", "json_bytes", len(otlJSON), "links", len(found))
	}

	// ksheet/workbook harvest (e.g. 晴阴天) — cell strings + hyperlinks.
	type wbResult struct {
		URLs       []string `json:"urls"`
		RowCount   int      `json:"rowCount"`
		ColCount   int      `json:"colCount"`
		HitCount   int      `json:"hitCount"`
		NeedsRetry bool     `json:"needsRetry"`
		SheetCount int      `json:"sheetCount"`
	}
	for attempt := 0; attempt < 8; attempt++ {
		var wb wbResult
		if err := chromedp.Run(tabCtx, chromedp.Evaluate(workbookHarvestScript, &wb)); err != nil {
			o.Logger.Info("kdocs workbook evaluate err", "err", err.Error(), "attempt", attempt)
			break
		}
		if wb.NeedsRetry {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(600 * time.Millisecond):
			}
			continue
		}
		if len(wb.URLs) > 0 {
			addLinks(wb.URLs)
		}
		o.Logger.Info("kdocs workbook scan",
			"sheets", wb.SheetCount, "rows", wb.RowCount, "cols", wb.ColCount,
			"hits", wb.HitCount, "urls", len(wb.URLs), "attempt", attempt)
		break
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(o.WaitAfterLoad):
	}

	// Deep harvest: open 目录, click category rows, scroll body — many share
	// links only appear after section navigation (e.g. 滴滴塔 multi-TOC docs).
	var clicked int
	_ = chromedp.Run(tabCtx, chromedp.Evaluate(`(() => {
  const clickText = (want) => {
    const nodes = Array.from(document.querySelectorAll('button,a,div,span,li,p'));
    for (const n of nodes) {
      const s = (n.innerText || n.textContent || '').trim();
      if (s === want || s.includes(want)) {
        try { n.click(); return true; } catch (e) {}
      }
    }
    return false;
  };
  clickText('目录');
  // click first N catalog-looking rows
  let n = 0;
  const rows = Array.from(document.querySelectorAll('div,li,span,a,p'));
  for (const el of rows) {
    const t = (el.innerText || '').trim();
    if (!t || t.length > 40) continue;
    if (/^(在更|旧|综艺|纪录片|少儿|音乐|动漫|电影|电视剧|国产|外国|202[0-9]|其他|软件|原盘)/.test(t) || t.endsWith(':') || t.endsWith('：')) {
      try { el.click(); n++; } catch (e) {}
      if (n >= 40) break;
    }
  }
  for (let i = 0; i < 12; i++) {
    window.scrollBy(0, Math.floor(window.innerHeight * 0.85));
  }
  window.scrollTo(0, 0);
  return n;
})()`, &clicked))
	o.Logger.Info("kdocs deep harvest clicks", "catalog_clicks", clicked)

	// Re-read OTL model after navigation (usually same object, cheap).
	_ = chromedp.Run(tabCtx, chromedp.Evaluate(`(() => {
  try {
    const d = globalThis.APP && globalThis.APP._otl_data_;
    if (!d) return '';
    return JSON.stringify(d);
  } catch (e) { return ''; }
})()`, &otlJSON))
	if otlJSON != "" {
		addLinks(ScanText(otlJSON))
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(2 * time.Second):
	}

	var html, text string
	_ = chromedp.Run(tabCtx,
		chromedp.OuterHTML("html", &html, chromedp.ByQuery),
		chromedp.Evaluate(`document.body ? (document.body.innerText || '') : ''`, &text),
	)
	addLinks(ScanText(html))
	addLinks(ScanText(text))

	var hrefs []string
	_ = chromedp.Run(tabCtx, chromedp.Evaluate(`(() => {
  const out = [];
  for (const a of document.querySelectorAll('a[href]')) {
    const h = a.href || a.getAttribute('href') || '';
    if (h) out.push(h);
  }
  const body = document.body ? (document.body.innerText || '') : '';
  const re = /https?:\/\/(?:yun|caiyun)\.139\.com[^\s"'<>]{0,400}/gi;
  let m;
  while ((m = re.exec(body)) !== null) out.push(m[0]);
  return out;
})()`, &hrefs))
	addLinks(hrefs)

	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
	}

	mu.Lock()
	out := append([]string(nil), links...)
	otlCount := otlBodies
	bodyCount := bodyN
	mu.Unlock()

	o.Logger.Info("kdocs extract done", "links", len(out), "bodies", bodyCount, "otl_bodies", otlCount)
	if len(out) == 0 {
		return nil, errors.New("no 139 share links found in document (try longer wait or -kdocs-timeout)")
	}
	return out, nil
}

func isAllowedDocURL(raw string) bool {
	low := strings.ToLower(raw)
	return strings.Contains(low, "kdocs.cn") ||
		strings.Contains(low, "wps.cn") ||
		strings.Contains(low, "docs.qq.com")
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
