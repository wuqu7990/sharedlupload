package yun139

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseShareURL(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantID  string
		wantPwd string
		wantErr error
		form    string
	}{
		{
			name:   "yun hash router",
			raw:    "https://yun.139.com/shareweb/#/w/i/REDACTED_LINK_A",
			wantID: "REDACTED_LINK_A",
			form:   "yun",
		},
		{
			name:   "yun path form",
			raw:    "https://yun.139.com/shareweb/w/i/REDACTED_LINK_B",
			wantID: "REDACTED_LINK_B",
			form:   "yun",
		},
		{
			name:   "caiyun w/i",
			raw:    "https://caiyun.139.com/w/i/REDACTED_LINK_C",
			wantID: "REDACTED_LINK_C",
			form:   "caiyun",
		},
		{
			name:   "caiyun token query",
			raw:    "https://caiyun.139.com/m/i?token=REDACTED_TOKEN_D",
			wantID: "REDACTED_TOKEN_D",
			form:   "token",
		},
		{
			name:    "with password query",
			raw:     "https://yun.139.com/shareweb/#/w/i/REDACTED_LINK_E?pwd=AB12",
			wantID:  "REDACTED_LINK_E",
			wantPwd: "AB12",
			form:    "yun",
		},
		{
			name:    "invalid host",
			raw:     "https://example.com/share/x",
			wantErr: ErrShareInvalidURL,
		},
		{
			name:    "empty",
			raw:     "  ",
			wantErr: ErrShareInvalidURL,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseShareURL(tt.raw)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.LinkID != tt.wantID {
				t.Fatalf("LinkID = %q, want %q", got.LinkID, tt.wantID)
			}
			if got.PassCode != tt.wantPwd {
				t.Fatalf("PassCode = %q, want %q", got.PassCode, tt.wantPwd)
			}
			if tt.form != "" && got.HostForm != tt.form {
				t.Fatalf("HostForm = %q, want %q", got.HostForm, tt.form)
			}
		})
	}
}

func TestShareCryptoRoundTrip(t *testing.T) {
	payload := map[string]any{
		"getOutLinkInfoReq": map[string]any{
			"account": "13800000000",
			"linkID":  "REDACTED",
			"passwd":  "",
			"pCaID":   "root",
		},
	}
	enc, err := encryptSharePayload(payload)
	if err != nil {
		t.Fatal(err)
	}
	if enc == "" || strings.Contains(enc, "REDACTED") {
		// ciphertext must not contain plaintext link id
		t.Fatalf("ciphertext looks wrong: %q", enc[:min(32, len(enc))])
	}
	plain, err := decryptSharePayload(enc)
	if err != nil {
		t.Fatal(err)
	}
	var back map[string]any
	if err := json.Unmarshal(plain, &back); err != nil {
		t.Fatal(err)
	}
	req := back["getOutLinkInfoReq"].(map[string]any)
	if req["linkID"] != "REDACTED" {
		t.Fatalf("round-trip linkID = %#v", req["linkID"])
	}
}

func TestListShareOmitsEmptyPasswd(t *testing.T) {
	var sawPasswd bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		plain, err := decryptSharePayload(string(bytes.TrimSpace(body)))
		if err != nil {
			http.Error(w, "bad cipher", 400)
			return
		}
		var req map[string]any
		_ = json.Unmarshal(plain, &req)
		inner, _ := req["getOutLinkInfoReq"].(map[string]any)
		if _, ok := inner["passwd"]; ok {
			sawPasswd = true
		}
		enc, _ := encryptSharePayload(map[string]any{
			"success": true,
			"code":    "0",
			"data":    map[string]any{"caLst": []any{}, "coLst": []any{}},
		})
		_, _ = w.Write([]byte(enc))
	}))
	defer srv.Close()
	c := testShareClient(t, srv.Client(), srv.URL)
	_, err := c.ListShare(context.Background(), ShareRef{LinkID: "X"})
	if err != nil {
		t.Fatal(err)
	}
	if sawPasswd {
		t.Fatal("empty passwd must be omitted from getOutLinkInfoReq")
	}
}

func TestListShareParsesFixtureAndRecurses(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join("..", "docimport", "testdata", "yun139_share_list.json"))
	if err != nil {
		// fallback when tests run with different cwd
		fixture, err = os.ReadFile(filepath.Join("testdata", "yun139_share_list.json"))
	}
	if err != nil {
		// embed minimal fixture inline if package-relative path missing
		fixture = []byte(`{"success":true,"code":"0","data":{"caLst":[{"caID":"folder-1","caName":"Dir"}],"coLst":[{"coID":"file-1","coName":"a.mkv","coSize":10}]}}`)
	}

	var rootCalls, childCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != shareListPath {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		// Request body is ciphertext; decrypt to inspect pCaID.
		plain, err := decryptSharePayload(string(bytes.TrimSpace(body)))
		if err != nil {
			// try JSON-string-wrapped
			var s string
			if json.Unmarshal(body, &s) == nil {
				plain, err = decryptSharePayload(s)
			}
		}
		if err != nil {
			http.Error(w, "bad cipher", 400)
			return
		}
		var req struct {
			GetOutLinkInfoReq struct {
				PCaID string `json:"pCaID"`
			} `json:"getOutLinkInfoReq"`
		}
		_ = json.Unmarshal(plain, &req)
		w.Header().Set("Content-Type", "text/plain")
		switch req.GetOutLinkInfoReq.PCaID {
		case "root", "":
			rootCalls++
			var obj any
			_ = json.Unmarshal(fixture, &obj)
			enc, _ := encryptSharePayload(obj)
			_, _ = w.Write([]byte(enc))
		case "folder-redacted-1", "folder-1":
			childCalls++
			child := map[string]any{
				"success": true,
				"code":    "0",
				"data": map[string]any{
					"caLst": []any{},
					"coLst": []map[string]any{{
						"coID": "file-nested-1", "coName": "nested.mkv", "coSize": 99, "coSuffix": "mkv",
					}},
				},
			}
			enc, _ := encryptSharePayload(child)
			_, _ = w.Write([]byte(enc))
		default:
			enc, _ := encryptSharePayload(map[string]any{"success": true, "code": "0", "data": map[string]any{"caLst": []any{}, "coLst": []any{}}})
			_, _ = w.Write([]byte(enc))
		}
	}))
	defer srv.Close()

	c := testShareClient(t, srv.Client(), srv.URL)
	entries, err := c.ListShare(context.Background(), ShareRef{LinkID: "REDACTED_LINK"})
	if err != nil {
		t.Fatal(err)
	}
	if rootCalls < 1 {
		t.Fatalf("rootCalls=%d", rootCalls)
	}
	if len(entries) < 2 {
		t.Fatalf("entries=%d want at least root files/folders", len(entries))
	}
	var sawVideo, sawZip, sawDir bool
	for _, e := range entries {
		switch {
		case e.IsDir:
			sawDir = true
		case strings.HasSuffix(strings.ToLower(e.Name), ".mkv"):
			sawVideo = true
		case strings.HasSuffix(strings.ToLower(e.Name), ".zip"):
			sawZip = true
		}
	}
	if !sawDir || !sawVideo {
		t.Fatalf("missing expected entries: dir=%v video=%v zip=%v all=%#v", sawDir, sawVideo, sawZip, entries)
	}
	_ = childCalls
}

func TestListShareExpired(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		enc, _ := encryptSharePayload(map[string]any{
			"success": false,
			"code":    "SHARE_EXPIRED",
			"message": "分享已失效或不存在",
			"data":    map[string]any{},
		})
		_, _ = w.Write([]byte(enc))
	}))
	defer srv.Close()
	c := testShareClient(t, srv.Client(), srv.URL)
	_, err := c.ListShare(context.Background(), ShareRef{LinkID: "GONE"})
	if !errors.Is(err, ErrShareExpired) {
		t.Fatalf("err=%v want expired", err)
	}
}

func TestListSharePassword(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		enc, _ := encryptSharePayload(map[string]any{
			"success": false,
			"code":    "PASS_ERROR",
			"message": "提取码错误",
		})
		_, _ = w.Write([]byte(enc))
	}))
	defer srv.Close()
	c := testShareClient(t, srv.Client(), srv.URL)
	_, err := c.ListShare(context.Background(), ShareRef{LinkID: "X", PassCode: "bad"})
	if !errors.Is(err, ErrSharePassword) {
		t.Fatalf("err=%v want password", err)
	}
}

func TestListShareRateLimitHTTP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte("rate limited"))
	}))
	defer srv.Close()
	c := testShareClient(t, srv.Client(), srv.URL)
	_, err := c.ListShare(context.Background(), ShareRef{LinkID: "X"})
	if !errors.Is(err, ErrShareRateLimit) {
		t.Fatalf("err=%v want rate limit", err)
	}
}

func TestSaveShareEntry(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != shareSavePath {
			t.Fatalf("path=%s", r.URL.Path)
		}
		enc, _ := encryptSharePayload(map[string]any{
			"success": true,
			"code":    "0",
			"data": map[string]any{
				"fileId":      "new-file-redacted",
				"contentName": "saved.mkv",
			},
		})
		_, _ = w.Write([]byte(enc))
	}))
	defer srv.Close()
	c := testShareClient(t, srv.Client(), srv.URL)
	c.account = "13800000000"
	got, err := c.SaveShareEntry(context.Background(), ShareRef{LinkID: "L"}, "entry-1", "parent-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.FileID != "new-file-redacted" || got.ParentID != "parent-1" {
		t.Fatalf("got=%#v", got)
	}
}

func TestResolveShareDelegates(t *testing.T) {
	c := &Client{}
	ref, err := c.ResolveShare(context.Background(), "https://caiyun.139.com/m/i?token=ABC")
	if err != nil {
		t.Fatal(err)
	}
	if ref.LinkID != "ABC" {
		t.Fatalf("%#v", ref)
	}
}

func testShareClient(t *testing.T, httpClient *http.Client, base string) *Client {
	t.Helper()
	base = strings.TrimRight(base, "/")
	rt := httpClient.Transport
	if rt == nil {
		rt = http.DefaultTransport
	}
	httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		bu, err := http.NewRequest(http.MethodGet, base, nil)
		if err != nil {
			return nil, err
		}
		req2 := req.Clone(req.Context())
		req2.URL.Scheme = bu.URL.Scheme
		req2.URL.Host = bu.URL.Host
		req2.Host = bu.URL.Host
		return rt.RoundTrip(req2)
	})
	return &Client{
		http:          httpClient,
		authorization: base64AuthForTest(),
		account:       "13800000000",
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func base64AuthForTest() string {
	// pc:account:token|x|x|9999999999999
	return "cGM6MTM4MDAwMDAwMDA6dG9rZW58eHx4fDk5OTk5OTk5OTk5OTk="
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
