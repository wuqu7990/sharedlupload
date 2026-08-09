package yun139

import (
	"context"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const refreshTokenURL = "https://aas.caiyun.feixin.10086.cn:443/tellin/authTokenRefresh.do"

type refreshTokenResp struct {
	XMLName    xml.Name `xml:"root"`
	Return     string   `xml:"return"`
	Token      string   `xml:"token"`
	Expiretime int32    `xml:"expiretime"`
	Desc       string   `xml:"desc"`
}

// RefreshTokenIfNeeded refreshes the authorization when it will expire within
// the given lead time. Tokens with more than 15 days remaining are left alone
// (matching the official client). On success the new authorization is stored
// and onAuth is invoked so the caller can persist it.
func (c *Client) RefreshTokenIfNeeded(ctx context.Context, lead time.Duration) (bool, error) {
	c.mu.RLock()
	exp := c.expiresAt
	auth := c.authorization
	c.mu.RUnlock()

	if exp.IsZero() {
		return false, nil
	}
	remain := time.Until(exp)
	if remain > 15*24*time.Hour {
		return false, nil
	}
	if remain > lead {
		return false, nil
	}
	if remain < 0 {
		return false, fmt.Errorf("authorization has expired at %s", exp.Format(time.RFC3339))
	}
	return true, c.refreshToken(ctx, auth)
}

// RefreshToken force-refreshes the current authorization.
func (c *Client) RefreshToken(ctx context.Context) error {
	return c.refreshToken(ctx, c.Authorization())
}

func (c *Client) refreshToken(ctx context.Context, authorization string) error {
	// Coalesce concurrent refreshes: if another goroutine already refreshed past
	// the token we started from, this call is a no-op.
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if c.Authorization() != authorization {
		return nil
	}

	decoded, err := base64.StdEncoding.DecodeString(authorization)
	if err != nil {
		return fmt.Errorf("authorization decode failed: %w", err)
	}
	parts := strings.SplitN(string(decoded), ":", 3)
	if len(parts) < 3 {
		return fmt.Errorf("authorization format invalid")
	}
	prefix, account, tokenPart := parts[0], parts[1], parts[2]
	segs := strings.Split(tokenPart, "|")
	if len(segs) < 4 {
		return fmt.Errorf("authorization token segment invalid")
	}

	body := "<root><token>" + tokenPart + "</token><account>" + account + "</account><clienttype>656</clienttype></root>"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, refreshTokenURL, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/xml")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("refresh request: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	var parsed refreshTokenResp
	if err := xml.Unmarshal(raw, &parsed); err != nil {
		return fmt.Errorf("parse refresh response: %w (body: %s)", err, truncate(string(raw), 200))
	}
	if parsed.Return != "0" || parsed.Token == "" {
		return fmt.Errorf("refresh failed: return=%s desc=%s", parsed.Return, parsed.Desc)
	}

	newAuth := base64.StdEncoding.EncodeToString([]byte(prefix + ":" + account + ":" + parsed.Token))
	c.mu.Lock()
	c.authorization = newAuth
	parseErr := c.parseAuthorization()
	onAuth := c.onAuth
	c.mu.Unlock()
	if parseErr != nil {
		return parseErr
	}
	c.log.Info("139 授权已刷新", "expires_at", c.ExpiresAt().Format(time.RFC3339))
	if onAuth != nil {
		onAuth(newAuth)
	}
	return nil
}

// StartTokenRefresher periodically refreshes the token until ctx is cancelled.
// lead is how far ahead of expiry a refresh should be attempted (e.g. 48h).
func (c *Client) StartTokenRefresher(ctx context.Context, lead, interval time.Duration) {
	if lead <= 0 {
		lead = 48 * time.Hour
	}
	if interval <= 0 {
		interval = 6 * time.Hour
	}
	go func() {
		var consecutiveFails int
		tryOnce := func() {
			_, err := c.RefreshTokenIfNeeded(ctx, lead)
			if err != nil {
				consecutiveFails++
				c.log.Warn("令牌刷新检查失败", "err", err, "consecutive", consecutiveFails)
				// Alert after a few failures in a row so a single transient blip
				// doesn't page anyone, but a truly dead token does.
				if consecutiveFails == 3 {
					c.fireAuthFail("后台令牌刷新连续失败 3 次: " + err.Error())
				}
				return
			}
			consecutiveFails = 0
		}
		// Immediate check on start.
		tryOnce()
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				tryOnce()
			}
		}
	}()
}
