package yun139

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
)

// RootFolderID is the id of the personal-cloud root directory.
const RootFolderID = "/"

// List returns the direct children of parentFileID, following pagination.
func (c *Client) List(ctx context.Context, parentFileID string) ([]FileItem, error) {
	if parentFileID == "" {
		parentFileID = RootFolderID
	}
	var items []FileItem
	cursor := ""
	for {
		body := map[string]any{
			"imageThumbnailStyleList": []string{"Small"},
			"orderBy":                 "updated_at",
			"orderDirection":          "DESC",
			"pageInfo": map[string]any{
				"pageCursor": cursor,
				"pageSize":   100,
			},
			"parentFileId": parentFileID,
		}
		var resp personalListResp
		if err := c.personalPost(ctx, "/file/list", body, &resp); err != nil {
			return nil, err
		}
		items = append(items, resp.Data.Items...)
		cursor = resp.Data.NextPageCursor
		if cursor == "" {
			break
		}
	}
	return items, nil
}

// CreateFolder creates a folder under parentFileID and returns its id.
func (c *Client) CreateFolder(ctx context.Context, parentFileID, name string) (string, error) {
	if parentFileID == "" {
		parentFileID = RootFolderID
	}
	body := map[string]any{
		"parentFileId":   parentFileID,
		"name":           name,
		"description":    "",
		"type":           "folder",
		"fileRenameMode": "force_rename",
	}
	var resp createFolderResp
	if err := c.personalPost(ctx, "/file/create", body, &resp); err != nil {
		return "", err
	}
	if resp.Data.FileID == "" {
		return "", fmt.Errorf("create folder %q: empty fileId in response", name)
	}
	return resp.Data.FileID, nil
}

// Rename changes the name of a file or folder.
func (c *Client) Rename(ctx context.Context, fileID, newName string) error {
	body := map[string]any{
		"fileId":      fileID,
		"name":        newName,
		"description": "",
	}
	return c.personalPostApp(ctx, "/file/update", body, nil)
}

// Delete moves the given files/folders to the recycle bin.
func (c *Client) Delete(ctx context.Context, fileIDs ...string) error {
	if len(fileIDs) == 0 {
		return nil
	}
	body := map[string]any{"fileIds": fileIDs}
	return c.personalPost(ctx, "/recyclebin/batchTrash", body, nil)
}

// Move relocates files into toParentFileID.
func (c *Client) Move(ctx context.Context, toParentFileID string, fileIDs ...string) error {
	if len(fileIDs) == 0 {
		return nil
	}
	body := map[string]any{
		"fileIds":        fileIDs,
		"toParentFileId": toParentFileID,
	}
	return c.personalPost(ctx, "/file/batchMove", body, nil)
}

// pathResolver caches directory-path -> fileId lookups for one client.
type pathResolver struct {
	mu    sync.Mutex
	cache map[string]string
}

func (c *Client) resolver() *pathResolver {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pr == nil {
		c.pr = &pathResolver{cache: map[string]string{"/": RootFolderID, "": RootFolderID}}
	}
	return c.pr
}

// EnsureFolderPath resolves a POSIX-style path (e.g. "/电影/科幻") to a folder
// id, creating any missing intermediate folders. Results are cached.
func (c *Client) EnsureFolderPath(ctx context.Context, path string) (string, error) {
	path = strings.ReplaceAll(strings.TrimSpace(path), "\\", "/")
	if path == "" || path == "/" {
		return RootFolderID, nil
	}
	pr := c.resolver()
	pr.mu.Lock()
	defer pr.mu.Unlock()
	if id, ok := pr.cache[path]; ok {
		return id, nil
	}

	parts := strings.FieldsFunc(path, func(r rune) bool { return r == '/' })
	currentID := RootFolderID
	currentPath := ""
	for _, name := range parts {
		currentPath += "/" + name
		if id, ok := pr.cache[currentPath]; ok {
			currentID = id
			continue
		}
		items, err := c.List(ctx, currentID)
		if err != nil {
			return "", fmt.Errorf("list %q: %w", currentPath, err)
		}
		var found string
		for _, it := range items {
			if it.IsFolder() && it.Name == name {
				found = it.FileID
				break
			}
		}
		if found == "" {
			found, err = c.CreateFolder(ctx, currentID, name)
			if err != nil {
				return "", fmt.Errorf("create %q: %w", currentPath, err)
			}
		}
		pr.cache[currentPath] = found
		currentID = found
	}
	pr.cache[path] = currentID
	return currentID, nil
}

// ResolveFolderPath resolves a POSIX-style path to an existing folder id
// without creating missing segments. Returns an error if any part is missing.
func (c *Client) ResolveFolderPath(ctx context.Context, path string) (string, error) {
	path = strings.ReplaceAll(strings.TrimSpace(path), "\\", "/")
	if path == "" || path == "/" {
		return RootFolderID, nil
	}
	pr := c.resolver()
	pr.mu.Lock()
	defer pr.mu.Unlock()
	if id, ok := pr.cache[path]; ok {
		return id, nil
	}
	parts := strings.FieldsFunc(path, func(r rune) bool { return r == '/' })
	currentID := RootFolderID
	currentPath := ""
	for _, name := range parts {
		currentPath += "/" + name
		if id, ok := pr.cache[currentPath]; ok {
			currentID = id
			continue
		}
		items, err := c.List(ctx, currentID)
		if err != nil {
			return "", fmt.Errorf("list %q: %w", currentPath, err)
		}
		var found string
		for _, it := range items {
			if it.IsFolder() && it.Name == name {
				found = it.FileID
				break
			}
		}
		if found == "" {
			return "", fmt.Errorf("云盘目录不存在: %s", currentPath)
		}
		pr.cache[currentPath] = found
		currentID = found
	}
	pr.cache[path] = currentID
	return currentID, nil
}

// FindChild returns the child with the given name under parentFileID, or
// (nil, nil) if not present.
func (c *Client) FindChild(ctx context.Context, parentFileID, name string) (*FileItem, error) {
	items, err := c.List(ctx, parentFileID)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if items[i].Name == name {
			return &items[i], nil
		}
	}
	return nil, nil
}

type downloadURLResp struct {
	baseResp
	Data struct {
		URL       string `json:"url"`
		CdnURL    string `json:"cdnUrl"`
		CdnSwitch bool   `json:"cdnSwitch"`
	} `json:"data"`
}

// GetDownloadURL returns a direct download URL for a file id.
func (c *Client) GetDownloadURL(ctx context.Context, fileID string) (string, error) {
	body := map[string]any{"fileId": fileID}
	var resp downloadURLResp
	if err := c.personalPost(ctx, "/file/getDownloadUrl", body, &resp); err != nil {
		return "", err
	}
	if resp.Data.CdnSwitch && resp.Data.CdnURL != "" {
		return resp.Data.CdnURL, nil
	}
	return resp.Data.URL, nil
}

// DiskQuota returns the account storage quota. Requires a user domain id,
// which is only available after a password login; returns an error otherwise.
func (c *Client) DiskQuota(ctx context.Context) (*DiskQuota, error) {
	c.mu.RLock()
	udid := c.userDomainID
	c.mu.RUnlock()
	if udid == "" {
		return nil, fmt.Errorf("disk quota requires userDomainID (password login)")
	}
	body := map[string]any{"userDomainId": udid}
	var resp diskQuotaResp
	if err := c.doJSON(ctx, http.MethodPost, diskQuotaURL, headerModePC, body, &resp); err != nil {
		return nil, err
	}
	const mb = 1024 * 1024
	total := resp.Data.DiskSize * mb
	free := resp.Data.FreeDiskSize * mb
	return &DiskQuota{TotalBytes: total, FreeBytes: free, UsedBytes: total - free}, nil
}
