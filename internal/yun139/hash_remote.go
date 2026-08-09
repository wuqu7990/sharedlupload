package yun139

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DownloadIssue classifies remote download/hash problems.
type DownloadIssue struct {
	Kind    string // censored / http / empty / network / other
	Message string
	Status  int
}

func (e *DownloadIssue) Error() string {
	if e == nil {
		return ""
	}
	if e.Kind == "censored" {
		return "疑似和谐/违规不可下载: " + e.Message
	}
	if e.Status > 0 {
		return fmt.Sprintf("%s (http %d): %s", e.Kind, e.Status, e.Message)
	}
	return e.Kind + ": " + e.Message
}

func classifyErrText(s string) string {
	low := strings.ToLower(s)
	keys := []string{"违规", "和谐", "审核", "敏感", "illegal", "forbidden", "violat", "blocked", "audit", "下架", "不可用", "无法下载", "禁止"}
	for _, k := range keys {
		if strings.Contains(low, strings.ToLower(k)) || strings.Contains(s, k) {
			return "censored"
		}
	}
	return ""
}

// HashRemoteFile downloads a cloud file stream and returns its SHA-256 hex + size.
// Bytes are hashed on the fly and not written to disk.
func (c *Client) HashRemoteFile(ctx context.Context, fileID string) (string, int64, error) {
	if strings.TrimSpace(fileID) == "" {
		return "", 0, &DownloadIssue{Kind: "other", Message: "empty file id"}
	}
	url, err := c.GetDownloadURL(ctx, fileID)
	if err != nil {
		msg := err.Error()
		if k := classifyErrText(msg); k != "" {
			return "", 0, &DownloadIssue{Kind: k, Message: msg}
		}
		// common 139 API failures when file is restricted
		if strings.Contains(msg, "040") || strings.Contains(msg, "403") || strings.Contains(msg, "401") {
			return "", 0, &DownloadIssue{Kind: "censored", Message: msg}
		}
		return "", 0, &DownloadIssue{Kind: "network", Message: msg}
	}
	if strings.TrimSpace(url) == "" {
		return "", 0, &DownloadIssue{Kind: "censored", Message: "getDownloadUrl 返回空链接（文件可能被限制）"}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", 0, &DownloadIssue{Kind: "other", Message: err.Error()}
	}
	// Some CDN links are picky about UA.
	req.Header.Set("User-Agent", "Mozilla/5.0 139meida-hash")
	httpClient := &http.Client{Timeout: 0}
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", 0, &DownloadIssue{Kind: "network", Message: err.Error()}
	}
	defer resp.Body.Close()
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if resp.StatusCode == 403 || resp.StatusCode == 401 || resp.StatusCode == 451 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = resp.Status
		}
		return "", 0, &DownloadIssue{Kind: "censored", Message: msg, Status: resp.StatusCode}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = resp.Status
		}
		kind := "http"
		if classifyErrText(msg) == "censored" {
			kind = "censored"
		}
		return "", 0, &DownloadIssue{Kind: kind, Message: msg, Status: resp.StatusCode}
	}

	// If CDN returns HTML error page, treat as restricted/unavailable.
	if strings.Contains(ct, "text/html") || strings.Contains(ct, "application/json") {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		msg := strings.TrimSpace(string(body))
		kind := "other"
		if classifyErrText(msg) == "censored" || strings.Contains(ct, "text/html") {
			kind = "censored"
		}
		if msg == "" {
			msg = "下载内容非文件流: " + ct
		}
		return "", 0, &DownloadIssue{Kind: kind, Message: truncate(msg, 240), Status: resp.StatusCode}
	}

	h := sha256.New()
	n, err := io.Copy(h, resp.Body)
	if err != nil {
		if classifyErrText(err.Error()) == "censored" {
			return "", 0, &DownloadIssue{Kind: "censored", Message: err.Error()}
		}
		return "", 0, &DownloadIssue{Kind: "network", Message: err.Error()}
	}
	if n <= 0 {
		return "", 0, &DownloadIssue{Kind: "empty", Message: "empty download body"}
	}
	// Extremely tiny "video" payloads are often placeholders / restricted stubs.
	if n < 1024 {
		return "", 0, &DownloadIssue{Kind: "censored", Message: fmt.Sprintf("下载仅 %d 字节，疑似和谐占位文件", n)}
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// HashRemoteFileWithTimeout is a convenience wrapper with deadline.
func (c *Client) HashRemoteFileWithTimeout(fileID string, timeout time.Duration) (string, int64, error) {
	if timeout <= 0 {
		timeout = 2 * time.Hour
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return c.HashRemoteFile(ctx, fileID)
}
