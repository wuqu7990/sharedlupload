package yun139

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
)

// Share protocol hosts / paths (public out-link API).
const (
	shareAPIBase  = "https://share-kd-njs.yun.139.com"
	shareListPath = "/yun-share/richlifeApp/devapp/IOutLink/getOutLinkInfoV6"
	shareSavePath = "/yun-share/richlifeApp/devapp/IOutLink/downloadToPersonCloud"
)


// Canonical share error classes for importers (no raw URL/token in Error()).
var (
	ErrShareInvalidURL = errors.New("share url invalid")
	ErrShareExpired    = errors.New("share expired or missing")
	ErrSharePassword   = errors.New("share password required or incorrect")
	ErrShareRateLimit  = errors.New("share rate limited")
	ErrShareAuth       = errors.New("share auth required")
	ErrShareCensored   = errors.New("share content censored")
	ErrShareTemporary  = errors.New("share temporary error")
)

// ShareRef is a resolved out-link handle. PassCode is optional.
// LinkID is the public share code (not a full URL).
type ShareRef struct {
	LinkID   string
	PassCode string
	// HostForm records which public URL family the link came from (for diagnostics only).
	HostForm string // "yun" | "caiyun" | "token" | "unknown"
}

// ShareEntry is one file or folder inside a share listing.
type ShareEntry struct {
	ID       string // coID (file) or caID (folder)
	Name     string
	Size     int64
	IsDir    bool
	// ParentID is the share-side parent catalog id ("root" for top level).
	ParentID string
	// Suffix is the provider file extension hint when present.
	Suffix string
}

// SavedEntry is the result of transferring one share entry into the account cloud.
type SavedEntry struct {
	FileID   string
	Name     string
	ParentID string
}

// ShareClient is the Task 8 adapter surface.
type ShareClient interface {
	ResolveShare(ctx context.Context, rawURL string) (ShareRef, error)
	ListShare(ctx context.Context, ref ShareRef) ([]ShareEntry, error)
	SaveShareEntry(ctx context.Context, ref ShareRef, entryID, parentID string) (SavedEntry, error)
}

// Ensure *Client implements ShareClient.
var _ ShareClient = (*Client)(nil)

// ResolveShare parses a public Mobile Cloud share URL into a ShareRef.
// It does not call the network.
func (c *Client) ResolveShare(_ context.Context, rawURL string) (ShareRef, error) {
	return ParseShareURL(rawURL)
}

// ParseShareURL extracts link id / optional passcode from known public URL shapes.
func ParseShareURL(raw string) (ShareRef, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ShareRef{}, ErrShareInvalidURL
	}
	// Normalize hash-router forms so url.Parse keeps the path segment.
	// e.g. https://yun.139.com/shareweb/#/w/i/LINKID
	if i := strings.Index(raw, "#"); i >= 0 {
		base := raw[:i]
		frag := raw[i+1:]
		frag = strings.TrimPrefix(frag, "/")
		if strings.Contains(frag, "/w/i/") || strings.HasPrefix(frag, "w/i/") {
			if !strings.HasSuffix(base, "/") {
				base += "/"
			}
			raw = base + strings.TrimPrefix(frag, "/")
		}
	}

	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ShareRef{}, ErrShareInvalidURL
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	pass := firstNonEmptyShare(
		u.Query().Get("pwd"),
		u.Query().Get("password"),
		u.Query().Get("passCode"),
		u.Query().Get("passcode"),
	)

	switch host {
	case "yun.139.com", "www.yun.139.com":
		if id := extractPathLinkID(u.Path, "/w/i/"); id != "" {
			return ShareRef{LinkID: id, PassCode: pass, HostForm: "yun"}, nil
		}
		if id := extractPathLinkID(u.Path, "/shareweb/w/i/"); id != "" {
			return ShareRef{LinkID: id, PassCode: pass, HostForm: "yun"}, nil
		}
	case "caiyun.139.com", "www.caiyun.139.com":
		if id := extractPathLinkID(u.Path, "/w/i/"); id != "" {
			return ShareRef{LinkID: id, PassCode: pass, HostForm: "caiyun"}, nil
		}
		if id := extractPathLinkID(u.Path, "/m/i/"); id != "" {
			return ShareRef{LinkID: id, PassCode: pass, HostForm: "token"}, nil
		}
		// https://caiyun.139.com/m/i?token=XXX  or bare ?XXX
		if tok := strings.TrimSpace(u.Query().Get("token")); tok != "" {
			return ShareRef{LinkID: tok, PassCode: pass, HostForm: "token"}, nil
		}
		// Some short forms put the token as the sole query key without value.
		for k, vs := range u.Query() {
			if strings.EqualFold(k, "token") {
				continue
			}
			if k != "" && (len(vs) == 0 || (len(vs) == 1 && vs[0] == "")) {
				return ShareRef{LinkID: k, PassCode: pass, HostForm: "token"}, nil
			}
		}
	}
	return ShareRef{}, ErrShareInvalidURL
}

func extractPathLinkID(p, marker string) string {
	p = path.Clean("/" + strings.TrimSpace(p))
	idx := strings.Index(strings.ToLower(p), strings.ToLower(marker))
	if idx < 0 {
		return ""
	}
	rest := p[idx+len(marker):]
	rest = strings.Trim(rest, "/")
	if rest == "" {
		return ""
	}
	// Drop trailing junk (/view etc).
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	return rest
}

func firstNonEmptyShare(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// ListShare returns a flat listing of all files/folders under the share root
// (folders first depth-first expansion of nested catalogs).
func (c *Client) ListShare(ctx context.Context, ref ShareRef) ([]ShareEntry, error) {
	if strings.TrimSpace(ref.LinkID) == "" {
		return nil, ErrShareInvalidURL
	}
	var out []ShareEntry
	var walk func(parent string) error
	walk = func(parent string) error {
		const pageSize = 100
		offset := 0
		for {
			page, err := c.listSharePage(ctx, ref, parent, offset, pageSize)
			if err != nil {
				return err
			}
			if len(page) == 0 {
				break
			}
			for _, e := range page {
				e.ParentID = parent
				out = append(out, e)
				if e.IsDir {
					if err := walk(e.ID); err != nil {
						return err
					}
				}
			}
			if len(page) < pageSize {
				break
			}
			offset += len(page)
		}
		return nil
	}
	if err := walk("root"); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) listSharePage(ctx context.Context, ref ShareRef, parentCatalogID string, offset, limit int) ([]ShareEntry, error) {
	if parentCatalogID == "" {
		parentCatalogID = "root"
	}
	inner := map[string]any{
		"account": c.Account(),
		"linkID":  ref.LinkID,
		"pCaID":   parentCatalogID,
		"offset":  offset,
		"limit":   limit,
	}
	// Match public web/AList clients: only send passwd when non-empty.
	if strings.TrimSpace(ref.PassCode) != "" {
		inner["passwd"] = ref.PassCode
	}
	reqBody := map[string]any{"getOutLinkInfoReq": inner}
	raw, err := c.sharePostRaw(ctx, shareListPath, reqBody)
	if err != nil {
		return nil, err
	}
	resp, entries := parseShareListPayload(raw)
	hasData := len(entries) > 0
	// Public share list often omits success=true when data is present.
	if !hasData {
		if err := classifyShareBusiness(resp.Code, resp.Message, resp.Success); err != nil {
			return nil, err
		}
		// Empty + success: surface a soft diagnostic for operators (no secrets).
		if os.Getenv("MEIDA139_SHARE_DEBUG") != "" {
			fmt.Fprintf(os.Stderr, "share_list_empty success=%v code=%q msg_len=%d raw_len=%d keys=%v\n",
				resp.Success, resp.Code, len(resp.Message), len(raw), topLevelJSONKeys(raw))
		}
	}
	return entries, nil
}

// SaveShareEntry transfers one share file (coID) into parentID on the account cloud.
// Folders are not saved directly; callers should create folders and save children.
func (c *Client) SaveShareEntry(ctx context.Context, ref ShareRef, entryID, parentID string) (SavedEntry, error) {
	entryID = strings.TrimSpace(entryID)
	parentID = strings.TrimSpace(parentID)
	if strings.TrimSpace(ref.LinkID) == "" || entryID == "" || parentID == "" {
		return SavedEntry{}, ErrShareInvalidURL
	}
	if c.Account() == "" {
		return SavedEntry{}, ErrShareAuth
	}
	saveReq := map[string]any{
		"account":     c.Account(),
		"linkID":      ref.LinkID,
		"coIDLst":     map[string]any{"item": []string{entryID}},
		"caIDLst":     map[string]any{"item": []string{}},
		"targetDirID": parentID,
	}
	if strings.TrimSpace(ref.PassCode) != "" {
		saveReq["passwd"] = ref.PassCode
	}
	reqBody := map[string]any{"downloadToPersonCloudReq": saveReq}
	raw, err := c.sharePostRaw(ctx, shareSavePath, reqBody)
	if err != nil {
		return SavedEntry{}, err
	}
	var resp shareSaveResp
	_ = json.Unmarshal(raw, &resp)
	if err := classifyShareBusiness(resp.Code, resp.Message, resp.Success); err != nil {
		if os.Getenv("MEIDA139_SHARE_DEBUG") != "" {
			fmt.Fprintf(os.Stderr, "share_save_business success=%v code=%q msg_len=%d raw_len=%d keys=%v\n",
				resp.Success, resp.Code, len(resp.Message), len(raw), topLevelJSONKeys(raw))
		}
		return SavedEntry{}, err
	}
	// Response shapes vary; accept several known id fields.
	id := firstNonEmptyShare(
		resp.Data.FileID,
		resp.Data.ContentID,
		resp.Data.NewContentID,
	)
	if id == "" && len(resp.Data.NewContentIDList) > 0 {
		id = firstNonEmptyShare(resp.Data.NewContentIDList[0].ContentID, resp.Data.NewContentIDList[0].FileID)
	}
	if id == "" && len(resp.Data.CoIDLst) > 0 {
		id = strings.TrimSpace(resp.Data.CoIDLst[0])
	}
	if id == "" {
		id = extractSavedFileID(raw)
	}
	name := firstNonEmptyShare(resp.Data.Name, resp.Data.ContentName)
	if id == "" {
		if os.Getenv("MEIDA139_SHARE_DEBUG") != "" {
			fmt.Fprintf(os.Stderr, "share_save_missing_id success=%v code=%q msg_len=%d raw_len=%d keys=%v data_keys=%v\n",
				resp.Success, resp.Code, len(resp.Message), len(raw), topLevelJSONKeys(raw), dataJSONKeys(raw))
		}
		// Some builds only return success without ids; surface as temporary so
		// the importer can re-list the target folder instead of treating as permanent fail.
		return SavedEntry{}, fmt.Errorf("%w: save response missing file id", ErrShareTemporary)
	}
	return SavedEntry{FileID: id, Name: name, ParentID: parentID}, nil
}

type shareListResp struct {
	Success bool   `json:"success"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Data    struct {
		CaLst []shareCat     `json:"caLst"`
		CoLst []shareContent `json:"coLst"`
	} `json:"data"`
}

type shareSaveResp struct {
	Success bool   `json:"success"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Data    struct {
		FileID           string   `json:"fileId"`
		ContentID        string   `json:"contentID"`
		NewContentID     string   `json:"newContentID"`
		Name             string   `json:"name"`
		ContentName      string   `json:"contentName"`
		CoIDLst          []string `json:"coIDLst"`
		NewContentIDList []struct {
			ContentID string `json:"contentID"`
			FileID    string `json:"fileId"`
		} `json:"newContentIDList"`
	} `json:"data"`
}

func (c *Client) sharePost(ctx context.Context, apiPath string, body any, out any) error {
	plain, err := c.sharePostRaw(ctx, apiPath, body)
	if err != nil {
		return err
	}
	if out != nil {
		if err := json.Unmarshal(plain, out); err != nil {
			return fmt.Errorf("%w: decode share response", ErrShareTemporary)
		}
	}
	return nil
}


// SaveShareBatch transfers files (coIDs) and/or folders (caIDs) into parentID.
// App "一键转存" typically fills caIDLst for whole directories and/or multi coIDLst.
func (c *Client) SaveShareBatch(ctx context.Context, ref ShareRef, coIDs, caIDs []string, parentID string) ([]byte, error) {
	parentID = strings.TrimSpace(parentID)
	if strings.TrimSpace(ref.LinkID) == "" || parentID == "" {
		return nil, ErrShareInvalidURL
	}
	if c.Account() == "" {
		return nil, ErrShareAuth
	}
	if coIDs == nil {
		coIDs = []string{}
	}
	if caIDs == nil {
		caIDs = []string{}
	}
	if len(coIDs) == 0 && len(caIDs) == 0 {
		return nil, ErrShareInvalidURL
	}
	saveReq := map[string]any{
		"account":     c.Account(),
		"linkID":      ref.LinkID,
		"coIDLst":     map[string]any{"item": coIDs},
		"caIDLst":     map[string]any{"item": caIDs},
		"targetDirID": parentID,
	}
	if strings.TrimSpace(ref.PassCode) != "" {
		saveReq["passwd"] = ref.PassCode
	}
	reqBody := map[string]any{"downloadToPersonCloudReq": saveReq}
	raw, err := c.sharePostRaw(ctx, shareSavePath, reqBody)
	if err != nil {
		return raw, err
	}
	return raw, nil
}

// sharePostRaw encrypts body, posts to the public share API, and returns decrypted JSON bytes.
func (c *Client) sharePostRaw(ctx context.Context, apiPath string, body any) ([]byte, error) {
	enc, err := encryptSharePayload(body)
	if err != nil {
		return nil, err
	}
	// AList/OpenList post the raw Base64 ciphertext as the body (not a JSON string).
	payload := []byte(enc)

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
	req.Header.Set("Content-Type", "application/json;charset=UTF-8")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
	req.Header.Set("Origin", "https://yun.139.com")
	req.Header.Set("Referer", "https://yun.139.com/")
	req.Header.Set("CMS-DEVICE", "default")
	req.Header.Set("x-m4c-caller", "PC")
	req.Header.Set("X-Yun-Api-Version", "v1")
	req.Header.Set("hcy-cool-flag", "1")
	// Observed on the public yun.139.com / AList share client; some gateways 200-empty without it.
	req.Header.Set("X-Deviceinfo", "||9|12.27.0|chrome|120.0.0.0|web||windows|1920X1080|zh-CN|||")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrShareTemporary, err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: read body", ErrShareTemporary)
	}
	if os.Getenv("MEIDA139_SHARE_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "share_http path=%s status=%d body_len=%d body0=%q\n",
			apiPath, resp.StatusCode, len(respBody), previewShareBody(respBody))
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, ErrShareAuth
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, ErrShareRateLimit
	}
	if resp.StatusCode >= 500 {
		return nil, fmt.Errorf("%w: http %d", ErrShareTemporary, resp.StatusCode)
	}
	if resp.StatusCode >= 400 {
		return nil, classifyShareHTTPError(resp.StatusCode, respBody)
	}

	plain := bytes.TrimSpace(respBody)
	// Encrypted responses are base64 text; plain JSON errors are also possible.
	if len(plain) > 0 && plain[0] != '{' && plain[0] != '[' {
		// Strip JSON string quotes if the gateway wrapped the ciphertext.
		var asString string
		if err := json.Unmarshal(plain, &asString); err == nil && asString != "" {
			plain = []byte(asString)
		}
		dec, err := decryptSharePayload(string(plain))
		if err != nil {
			return nil, fmt.Errorf("%w: decrypt share response", ErrShareTemporary)
		}
		plain = dec
	}
	if os.Getenv("MEIDA139_SHARE_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "share_plain path=%s plain_len=%d keys=%v\n",
			apiPath, len(plain), topLevelJSONKeys(plain))
	}
	return plain, nil
}

func previewShareBody(b []byte) string {
	s := string(bytes.TrimSpace(b))
	if s == "" {
		return ""
	}
	// Never print full ciphertext/tokens; only a short prefix class.
	if s[0] == '{' || s[0] == '[' {
		if len(s) > 96 {
			return s[:96] + "…"
		}
		return s
	}
	return fmt.Sprintf("b64_or_text len=%d", len(s))
}

// parseShareListPayload accepts the common getOutLinkInfoV6 envelopes, including nested
// getOutLinkInfoRes wrappers seen on some gateways.
func parseShareListPayload(raw []byte) (shareListResp, []ShareEntry) {
	var resp shareListResp
	_ = json.Unmarshal(raw, &resp)
	entries := shareEntriesFromLists(resp.Data.CaLst, resp.Data.CoLst)
	if len(entries) > 0 {
		return resp, entries
	}
	// Flexible fallback: walk known alternate nestings without assuming a single schema.
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return resp, entries
	}
	if code, _ := root["code"].(string); code != "" && resp.Code == "" {
		resp.Code = code
	}
	if msg, _ := root["message"].(string); msg != "" && resp.Message == "" {
		resp.Message = msg
	}
	if s, ok := root["success"].(bool); ok {
		resp.Success = s
	}
	for _, node := range []any{
		root["data"],
		mapPath(root, "data", "getOutLinkInfoRes"),
		mapPath(root, "data", "getOutLinkInfoResp"),
		mapPath(root, "data", "result"),
		root["getOutLinkInfoRes"],
	} {
		ca, co := extractShareLists(node)
		if len(ca) > 0 || len(co) > 0 {
			return resp, shareEntriesFromLists(ca, co)
		}
	}
	return resp, entries
}

func mapPath(root map[string]any, keys ...string) any {
	var cur any = root
	for _, k := range keys {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur, ok = m[k]
		if !ok {
			return nil
		}
	}
	return cur
}

func extractShareLists(node any) (ca []shareCat, co []shareContent) {
	m, ok := node.(map[string]any)
	if !ok || m == nil {
		return nil, nil
	}
	// Accept caLst/caList and coLst/coList.
	for _, key := range []string{"caLst", "caList", "catalogList"} {
		if raw, ok := m[key]; ok {
			ca = append(ca, decodeShareCats(raw)...)
		}
	}
	for _, key := range []string{"coLst", "coList", "contentList"} {
		if raw, ok := m[key]; ok {
			co = append(co, decodeShareContents(raw)...)
		}
	}
	return ca, co
}

type shareCat struct {
	CaID   string `json:"caID"`
	CaName string `json:"caName"`
	UdTime string `json:"udTime"`
}

type shareContent struct {
	CoID     string `json:"coID"`
	CoName   string `json:"coName"`
	CoSize   int64  `json:"coSize"`
	CoType   int    `json:"coType"`
	UdTime   string `json:"udTime"`
	CoSuffix string `json:"coSuffix"`
}

func decodeShareCats(v any) []shareCat {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out []shareCat
	_ = json.Unmarshal(b, &out)
	return out
}

func decodeShareContents(v any) []shareContent {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out []shareContent
	_ = json.Unmarshal(b, &out)
	return out
}

func shareEntriesFromLists(ca []shareCat, co []shareContent) []ShareEntry {
	entries := make([]ShareEntry, 0, len(ca)+len(co))
	for _, cat := range ca {
		id := strings.TrimSpace(cat.CaID)
		name := strings.TrimSpace(cat.CaName)
		if id == "" || name == "" {
			continue
		}
		entries = append(entries, ShareEntry{ID: id, Name: name, IsDir: true})
	}
	for _, item := range co {
		id := strings.TrimSpace(item.CoID)
		name := strings.TrimSpace(item.CoName)
		if id == "" || name == "" {
			continue
		}
		entries = append(entries, ShareEntry{
			ID:     id,
			Name:   name,
			Size:   item.CoSize,
			IsDir:  false,
			Suffix: strings.TrimSpace(item.CoSuffix),
		})
	}
	return entries
}

func topLevelJSONKeys(raw []byte) []string {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func dataJSONKeys(raw []byte) []string {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil
	}
	data, ok := root["data"]
	if !ok {
		return nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// extractSavedFileID walks common save-response shapes for a content/file id.
func extractSavedFileID(raw []byte) string {
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return ""
	}
	candidates := []any{
		root["data"],
		mapPath(root, "data", "downloadToPersonCloudRes"),
		mapPath(root, "data", "downloadToPersonCloudResp"),
		mapPath(root, "data", "result"),
	}
	for _, node := range candidates {
		if id := findStringField(node, "fileId", "fileID", "contentID", "contentId", "newContentID", "coID", "id"); id != "" {
			return id
		}
		if id := findFirstStringInLists(node, "coIDLst", "newContentIDList", "contentList"); id != "" {
			return id
		}
	}
	return ""
}

func findStringField(node any, keys ...string) string {
	m, ok := node.(map[string]any)
	if !ok || m == nil {
		return ""
	}
	for _, k := range keys {
		v, exists := m[k]
		if !exists {
			continue
		}
		if s, ok := v.(string); ok {
			if t := strings.TrimSpace(s); t != "" {
				return t
			}
		}
	}
	return ""
}

func findFirstStringInLists(node any, keys ...string) string {
	m, ok := node.(map[string]any)
	if !ok || m == nil {
		return ""
	}
	for _, k := range keys {
		raw, ok := m[k]
		if !ok {
			continue
		}
		switch arr := raw.(type) {
		case []any:
			for _, item := range arr {
				switch t := item.(type) {
				case string:
					if s := strings.TrimSpace(t); s != "" {
						return s
					}
				case map[string]any:
					if id := findStringField(t, "contentID", "contentId", "fileId", "fileID", "coID", "id"); id != "" {
						return id
					}
				}
			}
		case map[string]any:
			// {"item":["id"]} shape
			if id := findFirstStringInLists(map[string]any{"item": arr["item"]}, "item"); id != "" {
				return id
			}
		}
	}
	return ""
}

func classifyShareHTTPError(status int, body []byte) error {
	msg := strings.ToLower(string(body))
	switch {
	case strings.Contains(msg, "password") || strings.Contains(msg, "passwd") || strings.Contains(msg, "提取码"):
		return ErrSharePassword
	case strings.Contains(msg, "not exist") || strings.Contains(msg, "expire") || strings.Contains(msg, "失效") || strings.Contains(msg, "不存在") || strings.Contains(msg, "取消"):
		return ErrShareExpired
	case strings.Contains(msg, "limit") || strings.Contains(msg, "频繁") || strings.Contains(msg, "限流"):
		return ErrShareRateLimit
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return ErrShareAuth
	default:
		return ErrShareTemporary
	}
}

func classifyShareBusiness(code, message string, success bool) error {
	if success && (code == "" || code == "0" || strings.EqualFold(code, "success")) {
		return nil
	}
	// Some share APIs omit success=true but still return data with empty code.
	if success {
		return nil
	}
	lowCode := strings.ToLower(strings.TrimSpace(code))
	lowMsg := strings.ToLower(strings.TrimSpace(message))
	joined := lowCode + " " + lowMsg
	switch {
	case joined == "" || joined == " ":
		// Empty failure envelope — treat as temporary.
		if !success {
			return ErrShareTemporary
		}
		return nil
	case strings.Contains(joined, "pass") || strings.Contains(joined, "提取码") || strings.Contains(joined, "密码"):
		return ErrSharePassword
	case strings.Contains(joined, "expire") || strings.Contains(joined, "not exist") ||
		strings.Contains(joined, "失效") || strings.Contains(joined, "不存在") ||
		strings.Contains(joined, "cancel") || strings.Contains(joined, "删除"):
		return ErrShareExpired
	case strings.Contains(joined, "limit") || strings.Contains(joined, "频繁") || strings.Contains(joined, "限流") || lowCode == "429":
		return ErrShareRateLimit
	case strings.Contains(joined, "auth") || strings.Contains(joined, "login") || strings.Contains(joined, "未登录") || lowCode == "401":
		return ErrShareAuth
	case strings.Contains(joined, "censored") || strings.Contains(joined, "和谐") || strings.Contains(joined, "违规") || strings.Contains(joined, "敏感"):
		return ErrShareCensored
	default:
		if !success {
			return ErrShareTemporary
		}
		return nil
	}
}
