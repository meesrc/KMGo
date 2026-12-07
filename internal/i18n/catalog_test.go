package i18n

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Every translation keeps the verbs of the Chinese text, in the same order.
func TestCatalogVerbs(t *testing.T) {
	seen := map[string]bool{}
	for _, row := range catalog {
		if seen[row[0]] {
			t.Errorf("duplicate entry %q", row[0])
		}
		seen[row[0]] = true
		want := verbRe.FindAllString(row[0], -1)
		for i, s := range row[1:] {
			if s == "" {
				t.Errorf("%q: %s missing", row[0], Langs[i+1])
			}
			if got := verbRe.FindAllString(s, -1); !slices.Equal(got, want) {
				t.Errorf("%q (%s): verbs %v, want %v", row[0], Langs[i+1], got, want)
			}
		}
	}
}

// Every Chinese string literal in the program is in the catalog, so a new
// message can't be added without its translations.
func TestCatalogComplete(t *testing.T) {
	known := map[string]bool{}
	for _, row := range catalog {
		known[row[0]] = true
	}
	lit := regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)
	root := filepath.Join("..", "..")
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "frontend", "build", "bin", "node_modules", ".task":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || strings.Contains(p, filepath.Join("internal", "i18n")) {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for n, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "//") {
				continue
			}
			for _, q := range lit.FindAllString(line, -1) {
				s, err := strconv.Unquote(q)
				if err != nil || !hasHan(s) {
					continue
				}
				if !known[s] {
					t.Errorf("%s:%d: %q is not in the catalog", p, n+1, s)
				}
			}
		}
		return nil
	})
}

func TestTranslate(t *testing.T) {
	defer SetLang("zh")
	SetLang("en")
	cases := map[string]string{
		"切回本机":                    "Switched back to this PC",
		"已锁定在 本机，移到屏幕边缘不再切换":     "Locked to this PC, screen edges no longer switch",
		"拒绝来自 1.2.3.4:5 的连接: 密码不匹配": "Rejected connection from 1.2.3.4:5: password mismatch",
		"启动失败: input: 抓取鼠标失败: boom":  "Failed to start: input: failed to grab the mouse: boom",
		"input: Foo 调用失败: x":         "input: Foo call failed: x",
		"input: Foo 失败: x":           "input: Foo failed: x",
		"客户端已连接: pc (1.2.3.4, 1920x1080)": "Client connected: pc (1.2.3.4, 1920x1080)",
		"something else":              "something else",
		"未收录的中文":                  "未收录的中文",
	}
	for in, want := range cases {
		if got := Translate(in); got != want {
			t.Errorf("Translate(%q) = %q, want %q", in, got, want)
		}
	}
	if got := TranslateLine("12:00:00  服务端已停止"); got != "12:00:00  Server stopped" {
		t.Errorf("TranslateLine: %q", got)
	}
	SetLang("zh")
	if got := Translate("切回本机"); got != "切回本机" {
		t.Errorf("zh changed the text: %q", got)
	}
}
