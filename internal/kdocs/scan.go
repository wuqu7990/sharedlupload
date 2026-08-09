package kdocs

import (
	"net/url"
	"regexp"
	"strings"
)

// Share hosts we accept as 移动云盘分享.
var shareHostSuffixes = []string{
	"caiyun.139.com",
	"yun.139.com",
}

// asciiURLRe finds http(s) URLs that look like 139 share hosts in plain text/JSON.
var asciiURLRe = regexp.MustCompile(`(?i)https?://(?:[a-z0-9.-]+\.)?(?:caiyun|yun)\.139\.com[^\s"'<>\\]{0,800}`)

// NormalizeShareURL cleans a candidate URL; returns "" if not a mobile-cloud share.
func NormalizeShareURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	// Unescape common JSON escapes.
	raw = strings.ReplaceAll(raw, `\/`, `/`)
	raw = strings.ReplaceAll(raw, `\u0026`, `&`)
	raw = strings.TrimRight(raw, `",')]}>`)
	// Drop trailing punctuation leftover from prose.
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

	// Prefer https.
	u.Scheme = "https"
	// Drop fragment noise for shareweb hash routes carefully:
	// yun.139.com/shareweb/#/w/i/<token> needs the fragment.
	// Rebuild clean string.
	out := u.String()
	// Collapse whitespace that shouldn't exist in URLs.
	out = strings.ReplaceAll(out, " ", "")
	out = strings.ReplaceAll(out, "\t", "")
	out = strings.ReplaceAll(out, "\n", "")
	out = strings.ReplaceAll(out, "\r", "")
	return out
}

// ScanText extracts and normalizes share URLs from a UTF-8/ASCII blob.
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
	// Also catch bare host paths without scheme occasionally.
	if strings.Contains(strings.ToLower(s), "caiyun.139.com") || strings.Contains(strings.ToLower(s), "yun.139.com") {
		// already covered by regex mostly
	}
	return out
}

// ScanBytes scans raw network/body bytes for share URLs in UTF-8 and UTF-16LE.
// ksheet/WebOffice payloads often store hyperlinks as UTF-16LE.
func ScanBytes(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	seen := map[string]struct{}{}
	var out []string
	addAll := func(list []string) {
		for _, u := range list {
			if _, ok := seen[u]; ok {
				continue
			}
			seen[u] = struct{}{}
			out = append(out, u)
		}
	}
	addAll(ScanText(string(b)))
	addAll(ScanText(decodeUTF16LELoose(b)))
	return out
}

// decodeUTF16LELoose interprets even-aligned pairs as UTF-16LE runes when
// plausible; non-text regions become spaces so URL regex still works.
func decodeUTF16LELoose(b []byte) string {
	if len(b) < 4 {
		return ""
	}
	// Skip BOM if present.
	start := 0
	if len(b) >= 2 && b[0] == 0xff && b[1] == 0xfe {
		start = 2
	}
	var sb strings.Builder
	sb.Grow(len(b) / 2)
	for i := start; i+1 < len(b); i += 2 {
		r := rune(uint16(b[i]) | uint16(b[i+1])<<8)
		if r == 0 {
			sb.WriteByte(' ')
			continue
		}
		// Basic multilingual plane printable-ish + URL charset.
		if r < 32 && r != '\n' && r != '\r' && r != '\t' {
			sb.WriteByte(' ')
			continue
		}
		if r == 0xfffd {
			sb.WriteByte(' ')
			continue
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

// MergeUnique appends news into base without duplicates (stable order).
func MergeUnique(base []string, news ...string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, u := range base {
		if u == "" {
			continue
		}
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}
	for _, u := range news {
		u = NormalizeShareURL(u)
		if u == "" {
			continue
		}
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}
	return out
}
