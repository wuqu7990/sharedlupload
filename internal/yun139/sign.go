package yun139

import (
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"net/url"
	"sort"
	"strings"
)

// md5hex returns the lowercase hex MD5 of s.
func md5hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// encodeURIComponent mirrors JavaScript's encodeURIComponent, which the 139
// signing algorithm depends on. Go's url.QueryEscape differs in a few
// characters, so we patch them back to match the browser behaviour.
func encodeURIComponent(str string) string {
	r := url.QueryEscape(str)
	r = strings.ReplaceAll(r, "+", "%20")
	r = strings.ReplaceAll(r, "%21", "!")
	r = strings.ReplaceAll(r, "%27", "'")
	r = strings.ReplaceAll(r, "%28", "(")
	r = strings.ReplaceAll(r, "%29", ")")
	r = strings.ReplaceAll(r, "%2A", "*")
	return r
}

// calcSign reproduces the 139 "mcloud-sign" algorithm:
//
//	sign = MD5( MD5(base64(sort(encodeURIComponent(body)))) + MD5(ts + ":" + rand) ).upper()
//
// The characters of the URI-encoded body are sorted individually (a quirk of
// the original client) before base64 encoding.
func calcSign(body, ts, randStr string) string {
	encoded := encodeURIComponent(body)
	chars := strings.Split(encoded, "")
	sort.Strings(chars)
	sorted := strings.Join(chars, "")
	b64 := base64.StdEncoding.EncodeToString([]byte(sorted))
	res := md5hex(b64) + md5hex(ts+":"+randStr)
	return strings.ToUpper(md5hex(res))
}
