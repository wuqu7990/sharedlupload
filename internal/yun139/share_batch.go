package yun139

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"time"
)

const shareBatchOprPath = "/yun-share/richlifeApp/devapp/IBatchOprTask/createOuterLinkBatchOprTask"

// BatchSaveResult is the response of createOuterLinkBatchOprTask.
type BatchSaveResult struct {
	TaskID string
	Raw    []byte
}

// SharePath builds the outer-link path used by createOuterLinkBatchOprTask.
// Format: parentID/entryID when parent is not root; otherwise just entryID.
func SharePath(e ShareEntry) string {
	id := strings.TrimSpace(e.ID)
	if id == "" {
		return ""
	}
	p := strings.TrimSpace(e.ParentID)
	if p == "" || p == "root" || p == "/" {
		return id
	}
	return p + "/" + id
}

// CreateOuterLinkBatchSave creates a server-side transfer task (cloudpan-auto-save style).
// coPaths / caPaths are share-side paths (parentID/id). targetCatalogID is personal cloud folder id ("/" for root).
func (c *Client) CreateOuterLinkBatchSave(ctx context.Context, ref ShareRef, coPaths, caPaths []string, targetCatalogID string) (BatchSaveResult, error) {
	if strings.TrimSpace(ref.LinkID) == "" {
		return BatchSaveResult{}, ErrShareInvalidURL
	}
	if c.Account() == "" {
		return BatchSaveResult{}, ErrShareAuth
	}
	targetCatalogID = strings.TrimSpace(targetCatalogID)
	if targetCatalogID == "" {
		targetCatalogID = RootFolderID
	}
	if coPaths == nil {
		coPaths = []string{}
	}
	if caPaths == nil {
		caPaths = []string{}
	}
	if len(coPaths) == 0 && len(caPaths) == 0 {
		return BatchSaveResult{}, ErrShareInvalidURL
	}
	needPassword := strings.TrimSpace(ref.PassCode) != ""
	body := map[string]any{
		"createOuterLinkBatchOprTaskReq": map[string]any{
			"msisdn":       c.Account(),
			"ownerAccount": "",
			"taskType":     1,
			"linkID":       ref.LinkID,
			"needPassword": needPassword,
			"taskInfo": map[string]any{
				"linkID":          ref.LinkID,
				"needPassword":    needPassword,
				"contentInfoList": coPaths,
				"catalogInfoList": caPaths,
				"newCatalogID":    targetCatalogID,
			},
		},
	}
	if needPassword {
		// some builds also accept passwd at top taskInfo; keep boolean only (matches cloudpan-auto-save)
		_ = ref.PassCode
	}
	raw, err := c.shareKdPlainPost(ctx, shareBatchOprPath, body)
	if err != nil {
		return BatchSaveResult{Raw: raw}, err
	}
	var envelope struct {
		Success    bool   `json:"success"`
		Code       string `json:"code"`
		ResultCode string `json:"resultCode"`
		Desc       string `json:"desc"`
		Message    string `json:"message"`
		Data       struct {
			TaskID string `json:"taskID"`
		} `json:"data"`
	}
	_ = json.Unmarshal(raw, &envelope)
	code := firstNonEmptyShare(envelope.Code, envelope.ResultCode)
	if code != "" && code != "0" && code != "0000" {
		msg := firstNonEmptyShare(envelope.Desc, envelope.Message)
		if msg == "" {
			msg = "batch save failed"
		}
		return BatchSaveResult{Raw: raw}, fmt.Errorf("%w: code=%s %s", ErrShareTemporary, code, msg)
	}
	taskID := strings.TrimSpace(envelope.Data.TaskID)
	if taskID == "" {
		// try nested shapes
		var loose map[string]any
		if json.Unmarshal(raw, &loose) == nil {
			taskID = findTaskID(loose)
		}
	}
	return BatchSaveResult{TaskID: taskID, Raw: raw}, nil
}

// SaveShareTreeAPI transfers a whole share into targetParentID using root-level
// folders (catalogInfoList) + root-level files (contentInfoList). Nested trees
// are preserved by the server when directories are saved.
func (c *Client) SaveShareTreeAPI(ctx context.Context, ref ShareRef, entries []ShareEntry, targetParentID string) (BatchSaveResult, error) {
	var coPaths, caPaths []string
	for _, e := range entries {
		p := SharePath(e)
		if p == "" {
			continue
		}
		isRoot := e.ParentID == "" || e.ParentID == "root" || e.ParentID == "/"
		if !isRoot {
			continue // only top-level; dirs carry children
		}
		if e.IsDir {
			caPaths = append(caPaths, p)
		} else {
			coPaths = append(coPaths, p)
		}
	}
	// fallback: if no root dirs/files (odd layout), send all files as coPaths
	if len(coPaths) == 0 && len(caPaths) == 0 {
		for _, e := range entries {
			if e.IsDir {
				continue
			}
			if p := SharePath(e); p != "" {
				coPaths = append(coPaths, p)
			}
		}
	}
	return c.CreateOuterLinkBatchSave(ctx, ref, coPaths, caPaths, targetParentID)
}

// shareKdPlainPost posts plain JSON to share-kd-njs (no AES), matching cloudpan-auto-save.
func (c *Client) shareKdPlainPost(ctx context.Context, apiPath string, body any) ([]byte, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	endpoint := shareAPIBase + apiPath
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	auth := c.Authorization()
	if auth != "" && !strings.HasPrefix(auth, "Basic ") {
		auth = "Basic " + auth
	}
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
	req.Header.Set("Origin", "https://yun.139.com")
	req.Header.Set("Referer", "https://yun.139.com/")
	req.Header.Set("caller", "web")
	req.Header.Set("x-m4c-caller", "PC")
	req.Header.Set("mcloud-client", "10701")
	req.Header.Set("mcloud-version", "7.17.2")
	req.Header.Set("mcloud-channel", "1000101")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrShareTemporary, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: read body", ErrShareTemporary)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return raw, ErrShareAuth
	}
	if resp.StatusCode >= 500 {
		return raw, fmt.Errorf("%w: http %d", ErrShareTemporary, resp.StatusCode)
	}
	if resp.StatusCode == http.StatusNotFound {
		return raw, fmt.Errorf("%w: path not found", ErrShareTemporary)
	}
	if resp.StatusCode >= 400 {
		return raw, fmt.Errorf("%w: http %d", ErrShareTemporary, resp.StatusCode)
	}
	return raw, nil
}

func findTaskID(v any) string {
	switch t := v.(type) {
	case map[string]any:
		for _, k := range []string{"taskID", "taskId", "TaskID"} {
			if s, ok := t[k].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
		for _, child := range t {
			if id := findTaskID(child); id != "" {
				return id
			}
		}
	case []any:
		for _, child := range t {
			if id := findTaskID(child); id != "" {
				return id
			}
		}
	}
	return ""
}

// PostProcessOptions controls cleanup after transfer.
type PostProcessOptions struct {
	DeleteImages    bool
	DeleteArchives  bool
	ISOToMKV        bool
	ExtraDeleteExts []string // extra extensions to delete (with leading dot)
}

// DefaultPostProcess returns the user-requested defaults.
func DefaultPostProcess() PostProcessOptions {
	return PostProcessOptions{
		DeleteImages:   true,
		DeleteArchives: true,
		ISOToMKV:       true,
	}
}

// PostProcessStats summarizes cleanup actions.
type PostProcessStats struct {
	Deleted int
	Renamed int
	Walked  int
}

var defaultImageExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true,
	".bmp": true, ".heic": true, ".heif": true, ".tif": true, ".tiff": true,
	".svg": true, ".ico": true, ".jfif": true,
}

var defaultArchiveExts = map[string]bool{
	".zip": true, ".rar": true, ".7z": true, ".tar": true, ".gz": true,
	".tgz": true, ".bz2": true, ".xz": true, ".lzma": true, ".cab": true,
	".iso.gz": false, // not used as single ext
}

// PostProcessCloudTree walks targetFolderID recursively:
// delete images / archives; rename *.iso → *.mkv.
func (c *Client) PostProcessCloudTree(ctx context.Context, targetFolderID string, opt PostProcessOptions) (PostProcessStats, error) {
	var st PostProcessStats
	if targetFolderID == "" {
		targetFolderID = RootFolderID
	}
	extraDel := map[string]bool{}
	for _, e := range opt.ExtraDeleteExts {
		e = strings.ToLower(strings.TrimSpace(e))
		if e == "" {
			continue
		}
		if !strings.HasPrefix(e, ".") {
			e = "." + e
		}
		extraDel[e] = true
	}
	var walk func(folderID string) error
	walk = func(folderID string) error {
		items, err := c.List(ctx, folderID)
		if err != nil {
			return err
		}
		var toDelete []string
		for _, it := range items {
			st.Walked++
			if it.IsFolder() {
				if err := walk(it.FileID); err != nil {
					return err
				}
				continue
			}
			ext := strings.ToLower(path.Ext(it.Name))
			base := it.Name
			switch {
			case opt.DeleteImages && defaultImageExts[ext]:
				toDelete = append(toDelete, it.FileID)
			case opt.DeleteArchives && defaultArchiveExts[ext]:
				toDelete = append(toDelete, it.FileID)
			case extraDel[ext]:
				toDelete = append(toDelete, it.FileID)
			case opt.ISOToMKV && ext == ".iso":
				newName := strings.TrimSuffix(base, path.Ext(base)) + ".mkv"
				// also handle ".ISO"
				if strings.HasSuffix(strings.ToLower(base), ".iso") {
					newName = base[:len(base)-4] + ".mkv"
				}
				if err := c.Rename(ctx, it.FileID, newName); err != nil {
					return fmt.Errorf("rename %q → %q: %w", base, newName, err)
				}
				st.Renamed++
			}
		}
		if len(toDelete) > 0 {
			if err := c.Delete(ctx, toDelete...); err != nil {
				return fmt.Errorf("delete %d files: %w", len(toDelete), err)
			}
			st.Deleted += len(toDelete)
		}
		return nil
	}
	return st, walk(targetFolderID)
}

// WaitShareVisible polls the target folder until at least minItems appear or timeout.
func (c *Client) WaitShareVisible(ctx context.Context, folderID string, minItems int, timeout time.Duration) (int, error) {
	if timeout <= 0 {
		timeout = 45 * time.Second
	}
	deadline := time.Now().Add(timeout)
	var last int
	for {
		items, err := c.List(ctx, folderID)
		if err != nil {
			return last, err
		}
		last = len(items)
		if last >= minItems {
			return last, nil
		}
		if time.Now().After(deadline) {
			return last, nil
		}
		select {
		case <-ctx.Done():
			return last, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// CountTreeFiles recursively counts files (not folders) under folderID.
func (c *Client) CountTreeFiles(ctx context.Context, folderID string) (int, error) {
	items, err := c.List(ctx, folderID)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, it := range items {
		if it.IsFolder() {
			sub, err := c.CountTreeFiles(ctx, it.FileID)
			if err != nil {
				return n, err
			}
			n += sub
		} else {
			n++
		}
	}
	return n, nil
}

// WaitTreeStable waits until recursive file count is >= minFiles and unchanged for stableFor, or timeout.
func (c *Client) WaitTreeStable(ctx context.Context, folderID string, minFiles int, stableFor, timeout time.Duration) (int, error) {
	if timeout <= 0 {
		timeout = 3 * time.Minute
	}
	if stableFor <= 0 {
		stableFor = 8 * time.Second
	}
	deadline := time.Now().Add(timeout)
	lastCount := -1
	stableSince := time.Time{}
	for {
		n, err := c.CountTreeFiles(ctx, folderID)
		if err != nil {
			return lastCount, err
		}
		if n != lastCount {
			lastCount = n
			stableSince = time.Now()
		}
		if n >= minFiles && !stableSince.IsZero() && time.Since(stableSince) >= stableFor {
			return n, nil
		}
		if time.Now().After(deadline) {
			return lastCount, nil
		}
		select {
		case <-ctx.Done():
			return lastCount, ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

// IsImageName / IsArchiveName helpers for wash-mode filtering.
func IsImageName(name string) bool {
	return defaultImageExts[strings.ToLower(path.Ext(name))]
}

func IsArchiveName(name string) bool {
	return defaultArchiveExts[strings.ToLower(path.Ext(name))]
}

// DisplayNameAfterRules applies iso→mkv naming for uploads.
func DisplayNameAfterRules(name string, isoToMKV bool) string {
	if !isoToMKV {
		return name
	}
	ext := strings.ToLower(path.Ext(name))
	if ext == ".iso" {
		return name[:len(name)-len(path.Ext(name))] + ".mkv"
	}
	return name
}
