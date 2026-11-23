package data

import "testing"

func TestDetectVideoPlatform(t *testing.T) {
	cases := []struct {
		name string
		url  string
		want string
	}{
		{"bilibili 完整链接", "https://www.bilibili.com/video/BV1AM4y1M71p/", "bilibili"},
		{"bilibili 移动端", "https://m.bilibili.com/video/BV1AM4y1M71p?p=1", "bilibili"},
		{"b23 短链", "https://b23.tv/abcdefg", "bilibili"},
		{"抖音完整链接", "https://www.douyin.com/video/7300000000000000000", "douyin"},
		{"抖音短链", "https://v.douyin.com/iAbCdEf/", "douyin"},
		{"其他平台", "https://example.com/video/1", "other"},
		{"空地址", "   ", ""},
		{"非法地址", "not-a-url", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := detectVideoPlatform(tc.url); got != tc.want {
				t.Fatalf("detectVideoPlatform(%q) = %q, want %q", tc.url, got, tc.want)
			}
		})
	}
}
