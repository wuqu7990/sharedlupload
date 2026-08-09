package kdocs

import "testing"

func TestNormalizeShareURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"https://caiyun.139.com/m/i?abc123", "https://caiyun.139.com/m/i?abc123"},
		{`https:\/\/caiyun.139.com\/m\/i?x`, "https://caiyun.139.com/m/i?x"},
		{"https://yun.139.com/shareweb/#/w/i/TOKEN", "https://yun.139.com/shareweb/#/w/i/TOKEN"},
		{"https://example.com/x", ""},
		{"", ""},
	}
	for _, tc := range cases {
		got := NormalizeShareURL(tc.in)
		if got != tc.want {
			t.Fatalf("NormalizeShareURL(%q)=%q want %q", tc.in, got, tc.want)
		}
	}
}

func TestScanTextAndUTF16(t *testing.T) {
	s := `foo https://caiyun.139.com/m/i?aaa bar https://yun.139.com/shareweb/#/w/i/bbb`
	got := ScanText(s)
	if len(got) < 2 {
		t.Fatalf("ScanText got %v", got)
	}
	// UTF-16LE encode a URL
	u := "https://caiyun.139.com/m/i?utf16"
	var b []byte
	for _, r := range u {
		b = append(b, byte(r), 0)
	}
	got2 := ScanBytes(b)
	if len(got2) != 1 || got2[0] != u {
		t.Fatalf("ScanBytes utf16 got %v", got2)
	}
}
