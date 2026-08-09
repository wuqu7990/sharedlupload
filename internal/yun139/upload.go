package yun139

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	mb = int64(1) << 20
	gb = int64(1) << 30
)

// UploadResult describes the outcome of an upload.
type UploadResult struct {
	FileID        string
	CloudName     string // the name the file ended up with on the cloud
	Size          int64
	ContentHash   string // SHA-256 of file content (hex), when known
	RapidUploaded bool   // true if the server already had the content (秒传)
	Renamed       bool   // true if we renamed back to the restore name
}

// UploadOptions controls a single upload.
type UploadOptions struct {
	// ParentFileID is the destination folder id. Use EnsureFolderPath to get one.
	ParentFileID string
	// DisplayName overrides the on-cloud base name (defaults to the local file name).
	DisplayName string
	// DisguiseSuffix, when set (e.g. ".png"), is appended to video files before
	// upload so they are treated as images. Empty disables the trick.
	DisguiseSuffix string
	// RestoreName, when true, renames the file back (stripping DisguiseSuffix)
	// after a successful upload.
	RestoreName bool
	// Progress, if set, receives cumulative uploaded byte counts for real
	// (non-rapid) uploads.
	Progress func(uploaded, total int64)
}

// videoExts are the extensions eligible for the disguise-suffix trick.
var videoExts = map[string]bool{
	".mp4": true, ".mkv": true, ".avi": true, ".rmvb": true, ".rm": true,
	".mov": true, ".wmv": true, ".flv": true, ".ts": true, ".m2ts": true,
	".webm": true, ".mpg": true, ".mpeg": true, ".m4v": true, ".iso": true,
}

// IsVideoName reports whether name has a known video extension.
func IsVideoName(name string) bool {
	dot := strings.LastIndex(name, ".")
	if dot < 0 {
		return false
	}
	return videoExts[strings.ToLower(name[dot:])]
}

// disguisedName returns the upload name for a file, applying the suffix trick
// to video files, plus the name it should be restored to afterwards.
func disguisedName(display, suffix string) (uploadName, restoreName string) {
	restoreName = display
	uploadName = display
	if suffix == "" {
		return uploadName, restoreName
	}
	if IsVideoName(display) {
		uploadName = display + suffix
	}
	return uploadName, restoreName
}

// mimeForName maps a (possibly disguised) file name to the content type sent to
// the create API. Using an image mime for the disguise suffix routes the upload
// to the photo tier, which is what enables the "ignore drive quota" behaviour.
func mimeForName(name string) string {
	dot := strings.LastIndex(name, ".")
	if dot < 0 {
		return "application/octet-stream"
	}
	switch strings.ToLower(name[dot:]) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".heic":
		return "image/heic"
	default:
		return "application/octet-stream"
	}
}

func (c *Client) partSize(size int64) int64 {
	// The cloud caps the number of parts; grow the part size for huge files.
	if size/gb > 30 {
		return 512 * mb
	}
	return 100 * mb
}

// HashFile computes the SHA-256 (hex) of a local file and returns (hash, size).
func HashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// buildPartInfos splits size into chunk descriptors.
func (c *Client) buildPartInfos(size int64) []partInfo {
	ps := c.partSize(size)
	n := int64(1)
	if size > ps {
		n = (size + ps - 1) / ps
	}
	parts := make([]partInfo, 0, n)
	for i := int64(0); i < n; i++ {
		start := i * ps
		bs := size - start
		if bs > ps {
			bs = ps
		}
		parts = append(parts, partInfo{
			PartNumber:      i + 1,
			PartSize:        bs,
			ParallelHashCtx: parallelHashCtx{PartOffset: start},
		})
	}
	return parts
}

// RapidUpload attempts a pure metadata (秒传) upload from a known SHA256 hash+size.
func (c *Client) RapidUpload(ctx context.Context, sha256hex string, size int64, name, parentFileID string) (*UploadResult, error) {
	return c.RapidUploadWithAlgo(ctx, sha256hex, "SHA256", size, name, parentFileID)
}

// RapidUploadWithAlgo attempts 秒传 with an explicit contentHashAlgorithm
// (SHA256 or MD5). List metadata from /file/list is typically MD5 on this account.
// Returns RapidUploaded=false if the server still wants real bytes.
func (c *Client) RapidUploadWithAlgo(ctx context.Context, hash, algorithm string, size int64, name, parentFileID string) (*UploadResult, error) {
	if parentFileID == "" {
		parentFileID = RootFolderID
	}
	hash = strings.ToLower(strings.TrimSpace(hash))
	algorithm = strings.ToUpper(strings.TrimSpace(algorithm))
	if algorithm == "" {
		switch len(hash) {
		case 32:
			algorithm = "MD5"
		default:
			algorithm = "SHA256"
		}
	}
	// API historically expects "SHA256" / "md5" styles; normalize common aliases.
	switch algorithm {
	case "SHA-256", "SHA_256":
		algorithm = "SHA256"
	case "MD-5", "MD_5":
		algorithm = "MD5"
	}
	// Large files (e.g. 40GB+ ISO) must use the same multi-part layout as real
	// uploads; a single partInfos entry with the full size is rejected as
	// 参数不合法 (00010002 / 04000002) by the create API.
	parts := c.buildPartInfos(size)
	body := map[string]any{
		"contentHash":          hash,
		"contentHashAlgorithm": algorithm,
		"contentType":          mimeForName(name),
		"fileRenameMode":       "auto_rename",
		"name":                 name,
		"parallelUpload":       false,
		"parentFileId":         parentFileID,
		"partInfos":            parts,
		"size":                 size,
		"type":                 "file",
		"userRegion": map[string]any{
			"cityCode":     "854",
			"provinceCode": "851",
		},
	}
	var resp createResp
	if err := c.personalPostApp(ctx, "/file/create", body, &resp); err != nil {
		return nil, err
	}
	res := &UploadResult{
		FileID:      resp.Data.FileID,
		CloudName:   resp.Data.FileName,
		Size:        size,
		ContentHash: hash,
	}
	if resp.Data.Exist || resp.Data.RapidUpload || len(resp.Data.PartInfos) == 0 {
		res.RapidUploaded = true
	} else if res.FileID != "" {
		// Incomplete create reservation: drop it so pure 秒传 does not leave junk.
		_ = c.Delete(ctx, res.FileID)
		res.FileID = ""
	}
	return res, nil
}

// Upload uploads a local file, first trying rapid-upload and falling back to a
// chunked upload of the real bytes. The disguise suffix and rename-back are
// applied per opts.
func (c *Client) Upload(ctx context.Context, localPath string, opts UploadOptions) (*UploadResult, error) {
	display := opts.DisplayName
	if display == "" {
		display = baseName(localPath)
	}
	uploadName, restoreName := disguisedName(display, opts.DisguiseSuffix)

	hash, size, err := HashFile(localPath)
	if err != nil {
		return nil, fmt.Errorf("hash %s: %w", localPath, err)
	}

	parent := opts.ParentFileID
	if parent == "" {
		parent = RootFolderID
	}

	partInfos := c.buildPartInfos(size)
	firstBatch := partInfos
	if len(firstBatch) > 100 {
		firstBatch = firstBatch[:100]
	}

	body := map[string]any{
		"contentHash":          hash,
		"contentHashAlgorithm": "SHA256",
		"contentType":          mimeForName(uploadName),
		"parallelUpload":       false,
		"partInfos":            firstBatch,
		"size":                 size,
		"parentFileId":         parent,
		"name":                 uploadName,
		"type":                 "file",
		"fileRenameMode":       "auto_rename",
		"userRegion": map[string]any{
			"cityCode":     "854",
			"provinceCode": "851",
		},
	}
	var resp createResp
	if err := c.personalPostApp(ctx, "/file/create", body, &resp); err != nil {
		return nil, err
	}

	result := &UploadResult{
		FileID:      resp.Data.FileID,
		CloudName:   firstNonEmpty(resp.Data.FileName, uploadName),
		Size:        size,
		ContentHash: strings.ToLower(hash),
	}

	switch {
	case resp.Data.Exist || resp.Data.RapidUpload || len(resp.Data.PartInfos) == 0:
		// Rapid upload: the cloud already had this content.
		result.RapidUploaded = true
	default:
		if err := c.uploadParts(ctx, localPath, size, partInfos, resp, opts.Progress); err != nil {
			return nil, err
		}
		completeBody := map[string]any{
			"contentHash":          hash,
			"contentHashAlgorithm": "SHA256",
			"fileId":               resp.Data.FileID,
			"uploadId":             resp.Data.UploadID,
		}
		if err := c.personalPostApp(ctx, "/file/complete", completeBody, nil); err != nil {
			return nil, fmt.Errorf("complete upload: %w", err)
		}
	}

	// Restore the original name (strip the disguise suffix) if requested.
	if opts.RestoreName && result.FileID != "" && uploadName != restoreName {
		if err := c.Rename(ctx, result.FileID, restoreName); err != nil {
			// The bytes are safely uploaded; surface rename failure but keep result.
			return result, fmt.Errorf("uploaded but rename to %q failed: %w", restoreName, err)
		}
		result.CloudName = restoreName
		result.Renamed = true
	}
	return result, nil
}

func (c *Client) uploadParts(ctx context.Context, localPath string, size int64, allParts []partInfo, resp createResp, progress func(uploaded, total int64)) error {
	f, err := os.Open(localPath)
	if err != nil {
		return err
	}
	defer f.Close()

	var uploaded int64
	// putPart uploads one chunk with bounded retries. Re-PUTting the same byte
	// range to the same presigned URL is idempotent, so network blips and
	// server-side 5xx/429 are safe to retry — critical for large multi-part
	// uploads that would otherwise fail on a single transient error.
	putPart := func(u personalPartInfo, offset, ps int64) error {
		const maxAttempts = 4
		backoff := 500 * time.Millisecond
		for attempt := 1; ; attempt++ {
			section := io.NewSectionReader(f, offset, ps)
			req, err := http.NewRequestWithContext(ctx, http.MethodPut, u.UploadURL, section)
			if err != nil {
				return err
			}
			req.Header.Set("Content-Type", "application/octet-stream")
			req.ContentLength = ps
			req.Header.Set("Origin", "https://yun.139.com")
			req.Header.Set("Referer", "https://yun.139.com/")
			r, doErr := c.uploadHTTP.Do(req)
			if doErr == nil {
				body, _ := io.ReadAll(r.Body)
				r.Body.Close()
				if r.StatusCode == http.StatusOK {
					return nil
				}
				// Non-retryable status (4xx other than 429): permanent failure.
				if r.StatusCode < 500 && r.StatusCode != http.StatusTooManyRequests {
					return fmt.Errorf("put part %d: status %d: %s", u.PartNumber, r.StatusCode, truncate(string(body), 200))
				}
				doErr = fmt.Errorf("put part %d: status %d: %s", u.PartNumber, r.StatusCode, truncate(string(body), 200))
			}
			if attempt >= maxAttempts {
				return fmt.Errorf("put part %d failed after %d attempts: %w", u.PartNumber, attempt, doErr)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(backoff):
			}
			backoff *= 2
		}
	}
	putBatch := func(urls []personalPartInfo) error {
		for _, u := range urls {
			idx := u.PartNumber - 1
			if idx < 0 || idx >= len(allParts) {
				return fmt.Errorf("invalid part number %d", u.PartNumber)
			}
			ps := allParts[idx].PartSize
			if err := putPart(u, allParts[idx].ParallelHashCtx.PartOffset, ps); err != nil {
				return err
			}
			uploaded += ps
			if progress != nil {
				progress(uploaded, size)
			}
		}
		return nil
	}

	// First 100 parts come with the create response.
	if err := putBatch(resp.Data.PartInfos); err != nil {
		return err
	}
	// Fetch presigned URLs for the remaining parts in batches of 100.
	for i := 100; i < len(allParts); i += 100 {
		end := i + 100
		if end > len(allParts) {
			end = len(allParts)
		}
		batch := allParts[i:end]
		reqBody := map[string]any{
			"fileId":    resp.Data.FileID,
			"uploadId":  resp.Data.UploadID,
			"partInfos": batch,
		}
		var more uploadURLResp
		if err := c.personalPostApp(ctx, "/file/getUploadUrl", reqBody, &more); err != nil {
			return fmt.Errorf("get upload url batch: %w", err)
		}
		if err := putBatch(more.Data.PartInfos); err != nil {
			return err
		}
	}
	return nil
}

func baseName(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
