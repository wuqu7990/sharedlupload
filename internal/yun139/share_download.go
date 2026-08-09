package yun139

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const shareDownloadPath = "/yun-share/richlifeApp/devapp/IOutLink/dlFromOutLinkV3"
const shareContentInfoPath = "/yun-share/richlifeApp/devapp/IOutLink/getContentInfoFromOutLink"

// ShareDownloadURL holds direct/CDN URLs for a share file.
type ShareDownloadURL struct {
	DownloadURL    string
	RedrURL        string
	CDNDownloadURL string
	PresentURL     string
}

// Best picks the preferred download URL.
func (u ShareDownloadURL) Best() string {
	for _, s := range []string{u.CDNDownloadURL, u.RedrURL, u.DownloadURL, u.PresentURL} {
		if t := strings.TrimSpace(s); t != "" {
			return t
		}
	}
	return ""
}

// GetShareDownloadURL resolves a temporary download URL for one share file (coID),
// matching OpenList drivers/139 shareGetLinkWithRef (dlFromOutLinkV3).
func (c *Client) GetShareDownloadURL(ctx context.Context, ref ShareRef, coID string) (ShareDownloadURL, error) {
	coID = strings.TrimSpace(coID)
	if strings.TrimSpace(ref.LinkID) == "" || coID == "" {
		return ShareDownloadURL{}, ErrShareInvalidURL
	}
	if c.Account() == "" {
		return ShareDownloadURL{}, ErrShareAuth
	}

	// Optional content-info pass (presentURL fallback).
	var present string
	{
		infoReq := map[string]any{
			"getContentInfoFromOutLinkReq": map[string]any{
				"contentId": coID,
				"linkID":    ref.LinkID,
				"passwd":    ref.PassCode,
				"account":   c.Account(),
			},
		}
		raw, err := c.sharePostRaw(ctx, shareContentInfoPath, infoReq)
		if err == nil {
			var wrap struct {
				Data struct {
					ContentInfo struct {
						PresentURL  string `json:"presentURL"`
						DownloadURL string `json:"cdnDownLoadUrl"`
					} `json:"contentInfo"`
				} `json:"data"`
			}
			_ = json.Unmarshal(raw, &wrap)
			present = firstNonEmptyShare(wrap.Data.ContentInfo.DownloadURL, wrap.Data.ContentInfo.PresentURL)
		}
	}

	dlReq := map[string]any{
		"dlFromOutLinkReqV3": map[string]any{
			"account": c.Account(),
			"linkID":  ref.LinkID,
			"passwd":  ref.PassCode,
			"coIDLst": map[string]any{"item": []string{coID}},
		},
	}
	// Only include passwd when set (same as list/save).
	if strings.TrimSpace(ref.PassCode) == "" {
		inner := dlReq["dlFromOutLinkReqV3"].(map[string]any)
		delete(inner, "passwd")
	}

	raw, err := c.sharePostRaw(ctx, shareDownloadPath, dlReq)
	if err != nil {
		if present != "" {
			return ShareDownloadURL{PresentURL: present}, nil
		}
		return ShareDownloadURL{}, err
	}

	var resp struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
		Message string `json:"message"`
		Data    struct {
			DownloadURL string `json:"downloadURL"`
			RedrURL     string `json:"redrUrl"`
			ExtInfo     struct {
				CDNDownloadURL string `json:"cdnDownloadUrl"`
			} `json:"extInfo"`
		} `json:"data"`
	}
	_ = json.Unmarshal(raw, &resp)
	out := ShareDownloadURL{
		DownloadURL:    strings.TrimSpace(resp.Data.DownloadURL),
		RedrURL:        strings.TrimSpace(resp.Data.RedrURL),
		CDNDownloadURL: strings.TrimSpace(resp.Data.ExtInfo.CDNDownloadURL),
		PresentURL:     present,
	}
	if out.Best() == "" {
		if err := classifyShareBusiness(resp.Code, resp.Message, resp.Success); err != nil {
			return ShareDownloadURL{}, err
		}
		return ShareDownloadURL{}, fmt.Errorf("%w: empty download url", ErrShareTemporary)
	}
	return out, nil
}

// DownloadShareFile streams one share entry to localPath via dlFromOutLinkV3.
func (c *Client) DownloadShareFile(ctx context.Context, ref ShareRef, entry ShareEntry, localPath string) (int64, error) {
	if entry.IsDir {
		return 0, fmt.Errorf("%w: cannot download directory", ErrShareInvalidURL)
	}
	u, err := c.GetShareDownloadURL(ctx, ref, entry.ID)
	if err != nil {
		return 0, err
	}
	url := u.Best()
	if url == "" {
		return 0, fmt.Errorf("%w: no download url", ErrShareTemporary)
	}

	if err := os.MkdirAll(filepath.Dir(localPath), 0o755); err != nil {
		return 0, err
	}
	tmp := localPath + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return 0, err
	}
	success := false
	defer func() {
		_ = f.Close()
		if !success {
			_ = os.Remove(tmp)
		}
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
	req.Header.Set("Referer", "https://yun.139.com/")

	resp, err := c.http.Do(req)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrShareTemporary, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return 0, fmt.Errorf("%w: download http %d", ErrShareTemporary, resp.StatusCode)
	}
	n, err := io.Copy(f, resp.Body)
	if err != nil {
		return 0, err
	}
	if err := f.Sync(); err != nil {
		return 0, err
	}
	if err := f.Close(); err != nil {
		return 0, err
	}
	if err := os.Rename(tmp, localPath); err != nil {
		return 0, err
	}
	success = true
	return n, nil
}
