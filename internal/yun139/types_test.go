package yun139

import (
	"encoding/json"
	"testing"
)

func TestFileItemCensoredReasonFromAuditResult(t *testing.T) {
	item := FileItem{ContentAuditInfo: json.RawMessage(`{"auditStatus":1,"auditLevel":30,"auditResult":3}`)}

	censored, reason := item.CensoredReason()
	if !censored || reason != "content_audit_result_3" {
		t.Fatalf("got censored=%v reason=%q", censored, reason)
	}
	info := item.AuditInfo()
	if info.Status != 1 || info.Level != 30 || info.Result != 3 {
		t.Fatalf("unexpected audit info: %#v", info)
	}
}

func TestFileItemNormalAuditIsNotCensored(t *testing.T) {
	tests := []string{
		`{"auditStatus":1,"auditLevel":10,"auditResult":1}`,
		`{"auditStatus":0,"auditLevel":30,"auditResult":3}`,
		`null`,
	}
	for _, raw := range tests {
		item := FileItem{ContentAuditInfo: json.RawMessage(raw)}
		if censored, reason := item.CensoredReason(); censored {
			t.Fatalf("misclassified %s with reason %q", raw, reason)
		}
	}
}

func TestFileItemPunishFlagIsCensored(t *testing.T) {
	item := FileItem{PunishFlag: 1}
	if censored, reason := item.CensoredReason(); !censored || reason != "punish_flag" {
		t.Fatalf("got censored=%v reason=%q", censored, reason)
	}
}

func TestFileItemStructuredRestrictionMarkerIsCensored(t *testing.T) {
	item := FileItem{MetadataAuditInfo: json.RawMessage(`{"illegal":true}`)}
	if censored, reason := item.CensoredReason(); !censored || reason != "metadata_audit_illegal" {
		t.Fatalf("got censored=%v reason=%q", censored, reason)
	}
}

func TestFileItemEmptyOrZeroRestrictionObjectsAreNotCensored(t *testing.T) {
	for _, raw := range []string{
		`{"punishInfo":{}}`,
		`{"illegal":{"status":0}}`,
		`{"illegal":{"status":0,"message":"restricted"}}`,
		`{"forbidden":[]}`,
	} {
		item := FileItem{MetadataAuditInfo: json.RawMessage(raw)}
		if censored, reason := item.CensoredReason(); censored {
			t.Fatalf("misclassified %s with reason %q", raw, reason)
		}
	}
}

func TestFileItemNestedRestrictionStateIsCensored(t *testing.T) {
	item := FileItem{MetadataAuditInfo: json.RawMessage(`{"illegal":{"status":1}}`)}
	if censored, reason := item.CensoredReason(); !censored || reason != "metadata_audit_illegal" {
		t.Fatalf("got censored=%v reason=%q", censored, reason)
	}
}
