// Package yun139 implements a client for the China Mobile Cloud (移动云盘 /
// 139 yun) personal storage API. It focuses on the "personal_new" (hcy)
// protocol used by the modern web/app clients, and in particular the
// rapid-upload (秒传) and chunked-upload flows that power the disguise-suffix
// upload trick.
package yun139

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultPersonalHost is used when route-policy discovery is unavailable. It
// already includes the /hcy path prefix expected by the personal API.
const DefaultPersonalHost = "https://personal-kd-njs.yun.139.com/hcy"

const routePolicyURL = "https://user-njs.yun.139.com/user/route/qryRoutePolicy"
const diskQuotaURL = "https://user-njs.yun.139.com/user/disk/quota/detail"

// Client talks to the 139 personal cloud on behalf of a single account.
type Client struct {
	mu sync.RWMutex

	authorization string // base64("pc:account:token")
	account       string // msisdn / phone number
	userDomainID  string // required for quota; only known after password login
	personalHost  string

	expiresAt time.Time

	deviceID string // stable virtual device id for the app-mode header profile

	http       *http.Client
	uploadHTTP *http.Client
	log        *slog.Logger
	pr         *pathResolver

	// refreshMu serializes token refreshes so concurrent 401s (or the background
	// refresher racing an upload) coalesce into a single refresh call.
	refreshMu sync.Mutex

	// onAuth is invoked whenever the authorization string changes (e.g. after
	// a token refresh) so the caller can persist it.
	onAuth func(authorization string)

	// onAuthFail is invoked when the token is effectively dead: refresh returned
	// an error, or an authenticated request still 401s after a refresh attempt.
	// Used by the caller to raise a user-visible alert.
	onAuthFail func(reason string)
}

// Option customises a Client.
type Option func(*Client)

// WithLogger sets the structured logger.
func WithLogger(l *slog.Logger) Option { return func(c *Client) { c.log = l } }

// WithUserDomainID sets the user domain id (enables quota queries).
func WithUserDomainID(id string) Option { return func(c *Client) { c.userDomainID = id } }

// WithOnAuthChange registers a callback fired when the token is refreshed.
func WithOnAuthChange(f func(string)) Option { return func(c *Client) { c.onAuth = f } }

// WithOnAuthFail registers a callback fired when the token is effectively dead:
// refresh returned an error, or an authenticated request still 401s after a
// refresh attempt. Used to raise operator alerts (Bark/webhook/etc.).
func WithOnAuthFail(f func(reason string)) Option { return func(c *Client) { c.onAuthFail = f } }

// fireAuthFail invokes the auth-failure hook, if registered.
func (c *Client) fireAuthFail(reason string) {
	c.mu.RLock()
	f := c.onAuthFail
	c.mu.RUnlock()
	if f != nil {
		go f(reason)
	}
}

// NewClient builds a client from a base64 authorization string
// (the value of the "authorization" cookie / Basic credential, without the
// leading "Basic ").
func NewClient(authorization string, opts ...Option) (*Client, error) {
	authorization = strings.TrimSpace(authorization)
	authorization = strings.TrimPrefix(authorization, "Basic ")
	c := &Client{
		authorization: authorization,
		personalHost:  DefaultPersonalHost,
		http:          &http.Client{Timeout: 60 * time.Second},
		// No overall Timeout so large chunk bodies can stream, but transport-level
		// timeouts prevent a hung connection from blocking an upload worker forever
		// (a stuck PUT would otherwise never release its slot, stalling the whole
		// upload pipeline until restart).
		uploadHTTP: &http.Client{
			Timeout: 0,
			Transport: &http.Transport{
				DialContext:           (&net.Dialer{Timeout: 30 * time.Second}).DialContext,
				TLSHandshakeTimeout:   30 * time.Second,
				ResponseHeaderTimeout: 5 * time.Minute,
				IdleConnTimeout:       90 * time.Second,
				ExpectContinueTimeout: 10 * time.Second,
			},
		},
		log: slog.Default(),
	}
	for _, o := range opts {
		o(c)
	}
	if c.deviceID == "" {
		c.deviceID = randomHexUpper(32)
	}
	if err := c.parseAuthorization(); err != nil {
		return nil, err
	}
	return c, nil
}

// WithDeviceID pins the virtual device id used in the app-mode header profile
// (otherwise a random one is generated per client).
func WithDeviceID(id string) Option { return func(c *Client) { c.deviceID = id } }

// DeviceID returns the virtual device id in use.
func (c *Client) DeviceID() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.deviceID
}

// Account returns the account (phone number) encoded in the token.
func (c *Client) Account() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.account
}

// Authorization returns the current base64 authorization string.
func (c *Client) Authorization() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.authorization
}

// ExpiresAt returns the token expiry time.
func (c *Client) ExpiresAt() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.expiresAt
}

// PersonalHost returns the resolved personal-cloud host.
func (c *Client) PersonalHost() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.personalHost
}

func (c *Client) parseAuthorization() error {
	decoded, err := base64.StdEncoding.DecodeString(c.authorization)
	if err != nil {
		return fmt.Errorf("authorization is not valid base64: %w", err)
	}
	parts := strings.SplitN(string(decoded), ":", 3)
	if len(parts) < 3 {
		return fmt.Errorf("authorization format invalid (expected pc:account:token)")
	}
	c.account = parts[1]
	seg := strings.Split(parts[2], "|")
	if len(seg) >= 4 {
		if ms, err := strconv.ParseInt(seg[3], 10, 64); err == nil {
			c.expiresAt = time.UnixMilli(ms)
		}
	}
	return nil
}

// Init parses the token and discovers the personal-cloud host. Discovery
// failures are non-fatal: the default host is used instead.
func (c *Client) Init(ctx context.Context) error {
	if err := c.discoverPersonalHost(ctx); err != nil {
		c.log.Warn("路由策略发现失败，使用默认主机",
			"host", c.personalHost, "err", err)
	}
	return nil
}

func (c *Client) discoverPersonalHost(ctx context.Context) error {
	body := map[string]any{
		"userInfo": map[string]any{
			"userType":    1,
			"accountType": 1,
			"accountName": c.Account(),
		},
		"modAddrType": 1,
	}
	var resp queryRoutePolicyResp
	if err := c.doJSON(ctx, http.MethodPost, routePolicyURL, headerModePC, body, &resp); err != nil {
		return err
	}
	for _, item := range resp.Data.RoutePolicyList {
		if item.ModName == "personal" && item.HTTPSURL != "" {
			host := strings.TrimRight(item.HTTPSURL, "/")
			// The personal file paths are rooted at /hcy; some deployments
			// return the bare host, others include the prefix.
			if !strings.HasSuffix(host, "/hcy") {
				host += "/hcy"
			}
			c.mu.Lock()
			c.personalHost = host
			c.mu.Unlock()
			c.log.Info("已解析个人云主机", "host", host)
			return nil
		}
	}
	return fmt.Errorf("no personal mod in route policy")
}

// headerMode selects which header profile to attach to a request.
type headerMode int

const (
	headerModePersonal headerMode = iota // personal cloud (hcy) endpoints, PC profile
	headerModePC                         // yun.139.com orchestration / user endpoints
	headerModeApp                        // personal cloud, Android app profile (upload trick)
)

func (c *Client) buildHeaders(mode headerMode, body []byte) http.Header {
	ts := time.Now().Format("2006-01-02 15:04:05")
	randStr := randomString(16)
	sign := calcSign(string(body), ts, randStr)
	auth := "Basic " + c.Authorization()
	h := http.Header{}
	h.Set("Accept", "application/json, text/plain, */*")
	h.Set("Content-Type", "application/json;charset=UTF-8")
	h.Set("Authorization", auth)
	h.Set("Mcloud-Sign", fmt.Sprintf("%s,%s,%s", ts, randStr, sign))
	switch mode {
	case headerModeApp:
		// Android app protocol stack (matches the browser helper's "app mode",
		// which is what routes disguised uploads to the photo tier).
		h.Set("Accept-Language", "zh-CN")
		h.Set("x-yun-api-version", "v1")
		h.Set("x-yun-app-channel", "10000023")
		h.Set("x-huawei-channelSrc", "10000023")
		h.Set("x-yun-url-type", "1")
		h.Set("x-yun-op-type", "1")
		h.Set("x-yun-sub-op-type", "100")
		h.Set("x-yun-client-info",
			fmt.Sprintf("1|127.0.0.1|1|13.9.0|Xiaomi|22041216C|%s|02-00-00-00-00-00|android 14|1080X2360|zh||||032|0|", c.DeviceID()))
		h.Set("User-Agent", "okhttp/4.12.0")
	case headerModePersonal:
		h.Set("Caller", "web")
		h.Set("Cms-Device", "default")
		h.Set("Mcloud-Channel", "1000101")
		h.Set("Mcloud-Client", "10701")
		h.Set("Mcloud-Route", "001")
		h.Set("Mcloud-Version", "7.14.0")
		h.Set("x-DeviceInfo", "||9|7.14.0|chrome|120.0.0.0|||windows 10||zh-CN|||")
		h.Set("x-huawei-channelSrc", "10000034")
		h.Set("x-inner-ntwk", "2")
		h.Set("x-m4c-caller", "PC")
		h.Set("x-m4c-src", "10002")
		h.Set("x-SvcType", "1")
		h.Set("X-Yun-Api-Version", "v1")
		h.Set("X-Yun-App-Channel", "10000034")
		h.Set("X-Yun-Channel-Source", "10000034")
		h.Set("X-Yun-Client-Info", "||9|7.14.0|chrome|120.0.0.0|||windows 10||zh-CN|||dW5kZWZpbmVk||")
		h.Set("X-Yun-Module-Type", "100")
		h.Set("X-Yun-Svc-Type", "1")
	case headerModePC:
		h.Set("CMS-DEVICE", "default")
		h.Set("mcloud-channel", "1000101")
		h.Set("mcloud-client", "10701")
		h.Set("mcloud-version", "7.14.0")
		h.Set("Origin", "https://yun.139.com")
		h.Set("Referer", "https://yun.139.com/w/")
		h.Set("x-DeviceInfo", "||9|7.14.0|chrome|120.0.0.0|||windows 10||zh-CN|||")
		h.Set("x-huawei-channelSrc", "10000034")
		h.Set("x-inner-ntwk", "2")
		h.Set("x-m4c-caller", "PC")
		h.Set("x-m4c-src", "10002")
		h.Set("x-SvcType", "1")
		h.Set("Inner-Hcy-Router-Https", "1")
	}
	return h
}

// doJSON marshals body, signs it, POSTs to url, and decodes the response into
// out (which must embed baseResp for success detection).
func (c *Client) doJSON(ctx context.Context, method, url string, mode headerMode, body any, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header = c.buildHeaders(mode, raw)

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	c.log.Debug("139 请求", "url", url, "status", resp.StatusCode,
		"reqLen", len(raw), "respLen", len(respBody))

	// Determine success from the common envelope first.
	var base baseResp
	_ = json.Unmarshal(respBody, &base)
	if !base.Success {
		msg := base.Message
		if msg == "" {
			msg = strings.TrimSpace(string(respBody))
		}
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return &APIError{Code: base.Code, Message: msg, HTTPStatus: resp.StatusCode}
	}
	if out != nil {
		if err := json.Unmarshal(respBody, out); err != nil {
			return fmt.Errorf("decode response: %w (body: %s)", err, truncate(string(respBody), 200))
		}
	}
	return nil
}

func (c *Client) personalURL(path string) string {
	return c.PersonalHost() + path
}

// request wraps doJSON with bounded retries. A 401 triggers a one-shot token
// refresh and immediate retry (always safe: the rejected request was never
// processed). Server-side failures (5xx / 429) are retried with backoff. Bare
// network/transport errors are NOT retried here because the commit state is
// unknown and /file/create is not idempotent — a blind retry could double-create.
func (c *Client) request(ctx context.Context, method, url string, mode headerMode, body, out any) error {
	const maxAttempts = 3
	backoff := 400 * time.Millisecond
	refreshed := false
	for attempt := 1; ; attempt++ {
		err := c.doJSON(ctx, method, url, mode, body, out)
		if err == nil {
			return nil
		}
		if isUnauthorized(err) && !refreshed {
			refreshed = true
			if rerr := c.RefreshToken(ctx); rerr != nil {
				c.fireAuthFail("刷新令牌失败: " + rerr.Error())
				return fmt.Errorf("令牌过期且刷新失败: %w", rerr)
			}
			c.log.Info("请求遇 401，已刷新令牌并重试", "url", url)
			continue
		}
		if isUnauthorized(err) && refreshed {
			// Refresh call succeeded but the new token still 401s — the account
			// authorization is truly dead.
			c.fireAuthFail("刷新后仍返回 401: " + err.Error())
			return err
		}
		if !isServerTransient(err) || attempt >= maxAttempts {
			return err
		}
		c.log.Debug("服务端瞬时错误，退避重试", "url", url, "attempt", attempt, "err", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		backoff *= 3
	}
}

func isUnauthorized(err error) bool {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.HTTPStatus == http.StatusUnauthorized
	}
	return false
}

// isServerTransient reports whether an error is a server-side failure worth
// retrying (rate limit or 5xx). Bare network errors are excluded on purpose.
func isServerTransient(err error) bool {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.HTTPStatus == http.StatusTooManyRequests || ae.HTTPStatus >= 500
	}
	return false
}

func (c *Client) personalPost(ctx context.Context, path string, body any, out any) error {
	return c.request(ctx, http.MethodPost, c.personalURL(path), headerModePersonal, body, out)
}

// personalPostApp posts using the Android app header profile. The upload and
// rename endpoints require this profile for the disguise-suffix trick to route
// uploads to the (quota-exempt) photo tier.
func (c *Client) personalPostApp(ctx context.Context, path string, body any, out any) error {
	return c.request(ctx, http.MethodPost, c.personalURL(path), headerModeApp, body, out)
}

// APIError is returned when the 139 API reports a business error.
type APIError struct {
	Code       string
	Message    string
	HTTPStatus int
}

func (e *APIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("139 api error: %s (code %s)", e.Message, e.Code)
	}
	return fmt.Sprintf("139 api error: %s", e.Message)
}

// IsQuotaExceeded reports whether the error looks like the daily 512GB limit.
func IsQuotaExceeded(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "超出当日上传限额") ||
		strings.Contains(msg, "上传限额") ||
		strings.Contains(msg, "quota")
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
