package kdocs

import "testing"

func TestNormalizeShareURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"https://caiyun.139.com/m/i?abc123", "https://caiyun.139.com/m/i?abc123"},
		{"https://yun.139.com/shareweb/#/w/i/2wFGqTctPEqod", "https://yun.139.com/shareweb/#/w/i/2wFGqTctPEqod"},
		{"https://example.com/x", ""},
	}
	for _, c := range cases {
		got := NormalizeShareURL(c.in)
		if got != c.want {
			t.Fatalf("NormalizeShareURL(%q)=%q want %q", c.in, got, c.want)
		}
	}
}

func TestScanTextEscapedOTL(t *testing.T) {
	body := `{"href":"https:\/\/yun.139.com\/shareweb\/#\/w\/i\/2wFGs0hpYZAvy","x":1}`
	got := ScanText(body)
	if len(got) != 1 {
		t.Fatalf("got %v", got)
	}
	if !stringsHas(got[0], "2wFGs0hpYZAvy") {
		t.Fatalf("unexpected %q", got[0])
	}
}

func TestScanTextUnicodeSolidus(t *testing.T) {
	body := `https:\u002f\u002fyun.139.com\u002fshareweb\u002f#\u002fw\u002fi\u002f2wFGRn26q2sq9`
	got := ScanText(body)
	if len(got) < 1 {
		t.Fatalf("expected link, got %v", got)
	}
}

func TestIsKDocsOTLOpenURL(t *testing.T) {
	if !IsKDocsOTLOpenURL("https://www.kdocs.cn/api/v3/office/file/xxx/open/otl") {
		t.Fatal("expected true")
	}
	if IsKDocsOTLOpenURL("https://example.com/open/otl") {
		t.Fatal("expected false")
	}
}

func stringsHas(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 ||
		(func() bool {
			for i := 0; i+len(sub) <= len(s); i++ {
				if s[i:i+len(sub)] == sub {
					return true
				}
			}
			return false
		})())
}
