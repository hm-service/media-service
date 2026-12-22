package i18n

import (
	"reflect"
	"sort"
	"testing"
)

func TestNegotiate(t *testing.T) {
	cases := []struct {
		header string
		want   Language
	}{
		{"", English},
		{"en-US,en;q=0.9", English},
		{"zh-CN,zh;q=0.9,en;q=0.8", Chinese},
		{"fr-FR", English},
		{"fr-FR,en;q=0.9", English},
		{"en;q=0.4,zh;q=0.9", Chinese},
		{"zh;q=0", English},
		{"*", English},
		{"zh-Hans-CN", Chinese},
		{"de;q=1,zh-CN;q=0.5", Chinese},
		{"en;q=0,zh;q=0.1,*;q=1", Chinese},
		{"en;q=0,*;q=0.5", Chinese},
		{"en-US;q=0,en;q=1,zh;q=0.5", Chinese},
		{"*;q=0.5,zh;q=0.5", Chinese},
		{"zh;q=0,*;q=1", English},
		{"zh;q=0.5,en;q=0.5", Chinese},
		{"en;q=0.5,zh;q=0.5", English},
		{"en;q=0.5,zh-CN;q=0.5", Chinese},
	}
	for _, item := range cases {
		if got := Negotiate(item.header); got != item.want {
			t.Errorf("Negotiate(%q) = %q, want %q", item.header, got, item.want)
		}
	}
}

func TestTranslate(t *testing.T) {
	if got := T(English, "http.status.404"); got != "Not Found" {
		t.Fatalf("T(English) = %q", got)
	}
	if got := T(Chinese, "http.status.404"); got != "未找到" {
		t.Fatalf("T(Chinese) = %q", got)
	}
	if got := T(English, "error.request.param_range", "width", 1, 2048); got != "width must be an integer in [1, 2048]" {
		t.Fatalf("T with args = %q", got)
	}
	if got := T(English, "missing.key"); got != "missing.key" {
		t.Fatalf("unknown key = %q, want the key itself", got)
	}
}

func TestLanguageFilesHaveSameKeys(t *testing.T) {
	keys := func(lang Language) []string {
		out := make([]string, 0, len(messages[lang]))
		for key := range messages[lang] {
			out = append(out, key)
		}
		sort.Strings(out)
		return out
	}
	if got, want := keys(Chinese), keys(English); !reflect.DeepEqual(got, want) {
		t.Fatalf("language key sets differ:\nzh-cn: %v\nen-us: %v", got, want)
	}
}
