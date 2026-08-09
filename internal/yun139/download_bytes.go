package yun139

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// DownloadFileBytes fetches a cloud file's content (for small files like subtitles).
// maxBytes <= 0 defaults to 8 MiB. Larger files return an error without buffering all data.
func (c *Client) DownloadFileBytes(ctx context.Context, fileID string, maxBytes int64) ([]byte, error) {
	if strings.TrimSpace(fileID) == "" {
		return nil, &DownloadIssue{Kind: "other", Message: "empty file id"}
	}
	if maxBytes <= 0 {
		maxBytes = 8 << 20
	}
	url, err := c.GetDownloadURL(ctx, fileID)
	if err != nil {
		msg := err.Error()
		if k := classifyErrText(msg); k != "" {
			return nil, &DownloadIssue{Kind: k, Message: msg}
		}
		return nil, &DownloadIssue{Kind: "network", Message: msg}
	}
	if strings.TrimSpace(url) == "" {
		return nil, &DownloadIssue{Kind: "censored", Message: "getDownloadUrl 返回空链接"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, &DownloadIssue{Kind: "other", Message: err.Error()}
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 139meida-sub")
	resp, err := (&http.Client{Timeout: 0}).Do(req)
	if err != nil {
		return nil, &DownloadIssue{Kind: "network", Message: err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode == 403 || resp.StatusCode == 401 || resp.StatusCode == 451 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return nil, &DownloadIssue{Kind: "censored", Message: strings.TrimSpace(string(body)), Status: resp.StatusCode}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return nil, &DownloadIssue{Kind: "http", Message: strings.TrimSpace(string(body)), Status: resp.StatusCode}
	}
	if resp.ContentLength > maxBytes {
		return nil, fmt.Errorf("file too large: %d > %d", resp.ContentLength, maxBytes)
	}
	limited := io.LimitReader(resp.Body, maxBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, &DownloadIssue{Kind: "network", Message: err.Error()}
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("file too large: > %d", maxBytes)
	}
	return data, nil
}
