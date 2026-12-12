package proxy

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

const sampleRules = `{
  "version": 3,
  "services": [
    {"id": "bilibili", "name": "B站", "kind": "video",
     "gate": ["bilibili.com"], "media": ["bilivideo.com"], "route_media": true},
    {"id": "netease", "name": "网易云音乐", "kind": "audio",
     "gate": ["music.163.com"], "media": ["music.126.net"], "route_media": false}
  ]
}`

func writeRules(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rules.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadRulesReadsServices(t *testing.T) {
	rules, err := LoadRules(writeRules(t, sampleRules))

	if err != nil {
		t.Fatal(err)
	}
	if rules.Version != 3 || len(rules.Services) != 2 || rules.Services[0].ID != "bilibili" {
		t.Fatalf("got %+v", rules)
	}
}

func TestRoutedDomainsIncludeMediaOnlyWhenTheServiceRoutesMedia(t *testing.T) {
	rules, err := LoadRules(writeRules(t, sampleRules))
	if err != nil {
		t.Fatal(err)
	}

	got := rules.RoutedDomains()

	want := []string{"bilibili.com", "bilivideo.com", "music.163.com"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestLoadRulesRejectsInvalidJSON(t *testing.T) {
	if _, err := LoadRules(writeRules(t, "{not json")); err == nil {
		t.Fatal("expected an error")
	}
}

func TestLoadRulesRejectsAFileWithNoServices(t *testing.T) {
	if _, err := LoadRules(writeRules(t, `{"version": 1, "services": []}`)); err == nil {
		t.Fatal("expected an error")
	}
}
