package yun139

import (
	"encoding/json"
	"strings"
)

// baseResp is the common envelope returned by the personal-cloud API.
type baseResp struct {
	Success bool   `json:"success"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// FileItem is a single entry (file or folder) in a directory listing.
// contentHash comes from /file/list metadata (no download). On this
// personal-cloud account it is usually MD5 (contentHashAlgorithm=md5).
type FileItem struct {
	FileID               string          `json:"fileId"`
	Name                 string          `json:"name"`
	Size                 int64           `json:"size"`
	Type                 string          `json:"type"` // "folder" or "file"
	CreatedAt            string          `json:"createdAt"`
	UpdatedAt            string          `json:"updatedAt"`
	ContentHash          string          `json:"contentHash"`
	ContentHashAlgorithm string          `json:"contentHashAlgorithm"`
	ContentAuditInfo     json.RawMessage `json:"contentAuditInfo"`
	MetadataAuditInfo    json.RawMessage `json:"metadataAuditInfo"`
	PunishFlag           int             `json:"punishFlag"`
	PunishMode           int             `json:"punishMode"`
}

// IsFolder reports whether the entry is a directory.
func (f FileItem) IsFolder() bool { return f.Type == "folder" }

// Hash reports the list-provided content hash and normalized algorithm.
func (f FileItem) Hash() (hash, algo string) {
	hash = strings.ToLower(strings.TrimSpace(f.ContentHash))
	if hash == "" {
		return "", ""
	}
	algo = strings.ToUpper(strings.TrimSpace(f.ContentHashAlgorithm))
	if algo == "" {
		// Heuristic: 32 hex = MD5, 64 hex = SHA256.
		switch len(hash) {
		case 32:
			algo = "MD5"
		case 64:
			algo = "SHA256"
		default:
			algo = "UNKNOWN"
		}
	}
	return hash, algo
}

// IsCensoredGuess reports whether list audit fields suggest the file is restricted.
// Note: do not keyword-scan raw audit JSON (field names like "audit" cause false positives).
func (f FileItem) isCensoredGuessLegacy() bool {
	if f.PunishFlag != 0 || f.PunishMode != 0 {
		return true
	}
	// Common restricted markers seen in 139 audit payloads.
	s := strings.ToLower(string(f.ContentAuditInfo) + " " + string(f.MetadataAuditInfo))
	if s == "" || s == "null null" || s == "null" {
		return false
	}
	for _, k := range []string{`"punish"`, `"illegal"`, `"forbidden"`, "违规", "和谐", "敏感", "下架", "禁止"} {
		if strings.Contains(s, strings.ToLower(k)) {
			return true
		}
	}
	return false
}

type personalListResp struct {
	baseResp
	Data struct {
		Items          []FileItem `json:"items"`
		NextPageCursor string     `json:"nextPageCursor"`
	} `json:"data"`
}

type createFolderResp struct {
	baseResp
	Data struct {
		FileID string `json:"fileId"`
	} `json:"data"`
}

// parallelHashCtx / partInfo describe an upload chunk to the create API.
type parallelHashCtx struct {
	PartOffset int64 `json:"partOffset"`
}

type partInfo struct {
	PartNumber      int64           `json:"partNumber"`
	PartSize        int64           `json:"partSize"`
	ParallelHashCtx parallelHashCtx `json:"parallelHashCtx"`
}

// personalPartInfo is a presigned chunk upload URL returned by the server.
type personalPartInfo struct {
	PartNumber int    `json:"partNumber"`
	UploadURL  string `json:"uploadUrl"`
}

// createResp is the response of POST /file/create.
type createResp struct {
	baseResp
	Data struct {
		FileID      string             `json:"fileId"`
		FileName    string             `json:"fileName"`
		PartInfos   []personalPartInfo `json:"partInfos"`
		Exist       bool               `json:"exist"`
		RapidUpload bool               `json:"rapidUpload"`
		UploadID    string             `json:"uploadId"`
	} `json:"data"`
}

type uploadURLResp struct {
	baseResp
	Data struct {
		FileID    string             `json:"fileId"`
		UploadID  string             `json:"uploadId"`
		PartInfos []personalPartInfo `json:"partInfos"`
	} `json:"data"`
}

type queryRoutePolicyResp struct {
	Success bool   `json:"success"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Data    struct {
		RoutePolicyList []struct {
			ModName  string `json:"modName"`
			HTTPURL  string `json:"httpUrl"`
			HTTPSURL string `json:"httpsUrl"`
		} `json:"routePolicyList"`
	} `json:"data"`
}

// DiskQuota reports total/free space in bytes.
type DiskQuota struct {
	TotalBytes int64
	FreeBytes  int64
	UsedBytes  int64
}

type diskQuotaResp struct {
	baseResp
	Data struct {
		FreeDiskSize int64 `json:"freeDiskSize"`
		DiskSize     int64 `json:"diskSize"`
	} `json:"data"`
}
