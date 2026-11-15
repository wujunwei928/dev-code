package ui

import (
	"os"
	"testing"
)

// 行为:定格帧只在 stdout 与 stdin 皆为终端且未指定 --no-logo 时播放;
// 任一非终端(管道/重定向/CI)或 --no-logo 走纯文本横幅(工单分流语义)。
func TestUseSplash(t *testing.T) {
	cases := []struct {
		name                string
		stdoutTTY, stdinTTY bool
		noLogo              bool
		want                bool
	}{
		{"全 TTY", true, true, false, true},
		{"stdout 重定向", false, true, false, false},
		{"stdin 管道", true, false, false, false},
		{"都非终端", false, false, false, false},
		{"--no-logo", true, true, true, false},
		{"--no-logo 且非 TTY", false, false, true, false},
	}
	for _, tc := range cases {
		if got := UseSplash(tc.stdoutTTY, tc.stdinTTY, tc.noLogo); got != tc.want {
			t.Errorf("%s: 期望 %v,实际 %v", tc.name, tc.want, got)
		}
	}
}

// 行为:IsTTY 用运行时终端查询(ioctl)判断,不读环境变量;管道读端非终端。
func TestIsTTY(t *testing.T) {
	r, _, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if IsTTY(r) {
		t.Fatal("管道读端不应被判定为终端")
	}
	if IsTTY(nil) {
		t.Fatal("nil 文件不应被判定为终端")
	}
}
