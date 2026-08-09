package kdocs

import (
	"net/url"
	"regexp"
	"strings"
	"unicode/utf16"
)

// Share hosts we accept as 移动云盘分享.
var shareHostSuffixes = []string{
	"caiyun.139.com",
	"yun.139.com",
}

// Plain ASCII http(s) URLs on 139 share hosts.
var asciiURLRe = regexp.MustCompile(`(?i)https?://(?:[a-z0-9.-]+\.)?(?:caiyun|yun)\.139\.com[^\s"'<>\\]{0,800}`)

// OTL/JSON bodies often write solidus as /, \/, or \u002f — plain :// regex misses these.
// Ported from 139meida internal/docimport otlBodyMobileCloudURLPattern.
var otlEscapedURLRe = regexp.MustCompile(`(?i)https:(?:/|\\/|\\u002[fF]){2}(?:yun|caiyun)\.139\.com(?:[^"'\\s<>]|\\/|\\u002[fF])*`)

// NormalizeShareURL cleans a candidate URL; returns "" if not a mobile-cloud share.
func NormalizeShareURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	raw = unescapeJSONSolidus(raw)
	raw = strings.ReplaceAll(raw, `\u0026`, `&`)
	raw = strings.ReplaceAll(raw, `\u0026`, `&`)
	raw = strings.TrimRight(raw, `",')]}>\`)
	for strings.HasSuffix(raw, ".") || strings.HasSuffix(raw, ",") || strings.HasSuffix(raw, ";") {
		raw = strings.TrimRight(raw, ".,;")
	}

	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	okHost := false
	for _, suf := range shareHostSuffixes {
		if host == suf || strings.HasSuffix(host, "."+suf) {
			okHost = true
			break
		}
	}
	if !okHost {
		return ""
	}

	u.Scheme = "https"
	path := strings.ToLower(u.EscapedPath())
	frag := u.Fragment
	okShare := strings.Contains(path, "/m/i") ||
		strings.Contains(path, "/shareweb") ||
		strings.Contains(path, "/w/i") ||
		strings.Contains(frag, "/w/i/") ||
		strings.Contains(frag, "w/i/")
	if !okShare && strings.Contains(host, "caiyun") && (u.RawQuery != "" || strings.Contains(path, "/i")) {
		okShare = true
	}
	if !okShare {
		return ""
	}
	out := u.String()
	out = strings.ReplaceAll(out, " ", "")
	out = strings.ReplaceAll(out, "	", "")
	out = strings.ReplaceAll(out, "\n", "")
	out = strings.ReplaceAll(out, "\r", "")
	// OTL sometimes glues junk after token: ...token/*xxx
	if i := strings.Index(out, "/*"); i > 0 {
		out = out[:i]
	}
	return out
}

func unescapeJSONSolidus(s string) string {
	s = strings.ReplaceAll(s, `\u002f`, `/`)
	s = strings.ReplaceAll(s, `\u002F`, `/`)
	s = strings.ReplaceAll(s, `\/`, `/`)
	return s
}

// ScanText extracts and normalizes share URLs from a UTF-8/ASCII blob (incl. OTL JSON escapes).
func ScanText(s string) []string {
	if s == "" {
		return nil
	}
	seen := map[string]struct{}{}
	var out []string
	add := func(raw string) {
		n := NormalizeShareURL(raw)
		if n == "" {
			return
		}
		if _, ok := seen[n]; ok {
			return
		}
		seen[n] = struct{}{}
		out = append(out, n)
	}
	for _, m := range asciiURLRe.FindAllString(s, -1) {
		add(m)
	}
	for _, m := range otlEscapedURLRe.FindAllString(s, -1) {
		add(m)
	}
	// Fallback: fully unescape a window around 139 hosts then re-scan plain form.
	if strings.Contains(strings.ToLower(s), "139.com") {
		unesc := unescapeJSONSolidus(s)
		if unesc != s {
			for _, m := range asciiURLRe.FindAllString(unesc, -1) {
				add(m)
			}
		}
	}
	return out
}

// ScanBytes scans raw network/body bytes for share URLs in UTF-8 and UTF-16LE.
func ScanBytes(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	seen := map[string]struct{}{}
	var out []string
	merge := func(part []string) {
		for _, p := range part {
			if p == "" {
				continue
			}
			if _, ok := seen[p]; ok {
				continue
			}
			seen[p] = struct{}{}
			out = append(out, p)
		}
	}
	merge(ScanText(string(b)))
	// UTF-16LE decode of whole buffer (ksheet) — best-effort.
	if len(b) >= 4 {
		merge(ScanText(decodeUTF16LE(b)))
	}
	return out
}

func decodeUTF16LE(b []byte) string {
	if len(b) < 2 {
		return ""
	}
	// drop odd trailing byte
	n := len(b) / 2
	u16 := make([]uint16, n)
	for i := 0; i < n; i++ {
		u16[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
	}
	return string(utf16.Decode(u16))
}

// MergeUnique appends news into base without duplicates (order preserved).
func MergeUnique(base []string, news ...string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, s := range base {
		n := NormalizeShareURL(s)
		if n == "" {
			n = strings.TrimSpace(s)
		}
		if n == "" {
			continue
		}
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		out = append(out, n)
	}
	for _, s := range news {
		n := NormalizeShareURL(s)
		if n == "" {
			n = strings.TrimSpace(s)
		}
		if n == "" {
			continue
		}
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		out = append(out, n)
	}
	return out
}

// IsKDocsOTLOpenURL reports whether URL is a KDocs office OTL/open API that embeds share links.
func IsKDocsOTLOpenURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host != "kdocs.cn" && host != "www.kdocs.cn" {
		return false
	}
	path := strings.ToLower(u.EscapedPath())
	if path == "" {
		return false
	}
	if strings.Contains(path, "/otl") {
		return true
	}
	if strings.Contains(path, "/office/file/") && strings.Contains(path, "open") {
		return true
	}
	return false
}
