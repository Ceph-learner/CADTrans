package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestJobFolderName(t *testing.T) {
	id := "20261210-131552-211"
	// 用本平台的路径分隔符拼路径：CI 跑在 Linux 上，写死 `D:\a\x.dwg` 时
	// filepath.Base 不认反斜杠，会把整串当成文件名。
	p := func(parts ...string) string {
		return filepath.Join(append([]string{"root"}, parts...)...)
	}
	cases := []struct {
		files []string
		want  string
	}{
		{[]string{p("图纸", "保护配置图.dwg")}, "保护配置图_20261210-131552-211"},
		{[]string{p("a", "一次图.dwg"), p("a", "二次图.dwg")}, "一次图等2个_20261210-131552-211"},
		{[]string{p("a", "bad:name?.dwg")}, "bad_name__20261210-131552-211"},
		{[]string{p("a", " .dwg")}, "CADTrans_20261210-131552-211"},
		{nil, "CADTrans_20261210-131552-211"},
	}
	for _, c := range cases {
		if got := jobFolderName(c.files, id); got != c.want {
			t.Errorf("jobFolderName(%v) = %q, want %q", c.files, got, c.want)
		}
	}
	long := p("a", strings.Repeat("长", 80)+".dwg")
	got := jobFolderName([]string{long}, id)
	if n := len([]rune(strings.TrimSuffix(got, "_20261210-131552-211"))); n != 40 {
		t.Errorf("long name not cut to 40 runes: %d (%q)", n, got)
	}
}
