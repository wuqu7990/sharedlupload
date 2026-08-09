package yun139

import (
	"encoding/json"
	"strings"
)

// AuditInfo is the structured content-audit state returned by /file/list.
type AuditInfo struct {
	Status int `json:"auditStatus"`
	Level  int `json:"auditLevel"`
	Result int `json:"auditResult"`
}

// AuditInfo returns zero values when the response has no valid audit payload.
func (f FileItem) AuditInfo() AuditInfo {
	var info AuditInfo
	if len(f.ContentAuditInfo) == 0 || string(f.ContentAuditInfo) == "null" {
		return info
	}
	_ = json.Unmarshal(f.ContentAuditInfo, &info)
	return info
}

// CensoredReason reports a deterministic restriction signal and its source.
func (f FileItem) CensoredReason() (bool, string) {
	if f.PunishFlag != 0 {
		return true, "punish_flag"
	}
	if f.PunishMode != 0 {
		return true, "punish_mode"
	}
	info := f.AuditInfo()
	if info.Status == 1 && info.Result == 3 {
		return true, "content_audit_result_3"
	}
	if marker, ok := structuredRestriction(f.ContentAuditInfo); ok {
		return true, "content_audit_" + marker
	}
	if marker, ok := structuredRestriction(f.MetadataAuditInfo); ok {
		return true, "metadata_audit_" + marker
	}
	return false, ""
}

// IsCensoredGuess keeps the existing call sites on the structured rule set.
func (f FileItem) IsCensoredGuess() bool {
	censored, _ := f.CensoredReason()
	return censored
}

func structuredRestriction(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", false
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", false
	}
	return findRestriction(value)
}

func findRestriction(value any) (string, bool) {
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			normalized := strings.ToLower(strings.ReplaceAll(key, "_", ""))
			for _, marker := range []string{"punish", "illegal", "forbidden"} {
				if strings.Contains(normalized, marker) && restrictionMarkerValueSet(item) {
					return marker, true
				}
			}
			if marker, ok := findRestriction(item); ok {
				return marker, true
			}
		}
	case []any:
		for _, item := range v {
			if marker, ok := findRestriction(item); ok {
				return marker, true
			}
		}
	}
	return "", false
}

func restrictionMarkerValueSet(value any) bool {
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			normalized := strings.ToLower(strings.ReplaceAll(key, "_", ""))
			if isRestrictionStateKey(normalized) && restrictionValueSet(item) {
				return true
			}
		}
		return false
	case []any:
		for _, item := range v {
			if restrictionMarkerValueSet(item) {
				return true
			}
		}
		return false
	default:
		return restrictionValueSet(value)
	}
}

func isRestrictionStateKey(key string) bool {
	switch key {
	case "status", "flag", "result", "mode", "code", "value", "enabled":
		return true
	default:
		return false
	}
}

func restrictionValueSet(value any) bool {
	switch v := value.(type) {
	case bool:
		return v
	case float64:
		return v != 0
	case string:
		s := strings.ToLower(strings.TrimSpace(v))
		return s != "" && s != "0" && s != "false" && s != "normal" && s != "allowed"
	case nil:
		return false
	case map[string]any:
		for _, item := range v {
			if restrictionValueSet(item) {
				return true
			}
		}
	case []any:
		for _, item := range v {
			if restrictionValueSet(item) {
				return true
			}
		}
	}
	return false
}
