package proxy

import "testing"

func TestAllowlistMatchesDomainAndSubdomains(t *testing.T) {
	allow := NewAllowlist([]string{"bilibili.com", "music.163.com"})

	cases := map[string]bool{
		"bilibili.com":         true,
		"www.bilibili.com":     true,
		"api.live.bilibili.com": true,
		"WWW.Bilibili.COM":     true,
		"music.163.com":        true,
		"interface.music.163.com": true,
		"163.com":              false,
		"evilbilibili.com":     false,
		"bilibili.com.evil.io": false,
		"example.com":          false,
		"":                     false,
	}
	for host, want := range cases {
		if got := allow.Allowed(host); got != want {
			t.Errorf("Allowed(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestEmptyAllowlistAllowsNothing(t *testing.T) {
	if NewAllowlist(nil).Allowed("bilibili.com") {
		t.Fatal("empty allowlist allowed a host")
	}
}
