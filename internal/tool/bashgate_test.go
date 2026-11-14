package tool

import (
	"context"
	"strings"
	"testing"
)

// 行为:灾难命令命中硬拒绝表,返回 is_error 且不启动进程。
func TestBash_HardDeny(t *testing.T) {
	bash := NewBash(t.TempDir())
	for _, cmd := range []string{
		"rm -rf /",
		"rm -fr /",
		"rm -r -f /",
		"rm -rf /etc",
		"rm /etc/passwd",
		"sudo rm -rf /usr",
		"rm -rf C:\\",
		"Remove-Item -Recurse -Force /",
		"mkfs.ext4 /dev/sda1",
		"dd if=/dev/zero of=/dev/sda",
		"shutdown now",
		"sudo reboot",
		"format D:",
	} {
		res, err := bash.Run(context.Background(), mustJSON(t, BashInput{Command: cmd}))
		if err != nil {
			t.Fatalf("%q 不应 Go error: %v", cmd, err)
		}
		if !res.IsError || !strings.Contains(res.Text, "硬拒绝") {
			t.Errorf("%q 应被硬拒绝,实际: %+v", cmd, res)
		}
	}
}

// 行为:正常命令不命中硬拒绝(词边界与目录范围判定)。
func TestBash_HardDenyNoFalsePositive(t *testing.T) {
	for _, cmd := range []string{
		"rm -rf build",           // 工作目录内删除
		"rm -rf /tmp/devcode-t",  // 临时目录,非系统目录
		"rm -rf C:\\proj\\build", // 非盘根
		"echo format-patch ok",   // format-patch 不是 format 命令
		"cat reformat.txt",
		"perm status && form hello", // 包含 rm 字样但不是 rm 命令
		"git push origin main",
	} {
		if reason := bashHardDenyReason(cmd); reason != "" {
			t.Errorf("%q 不应命中硬拒绝,实际: %s", cmd, reason)
		}
	}
}

// 行为:只读分级——安全命令与复合只读命令免审。
func TestBash_IsReadOnlySafe(t *testing.T) {
	bash := NewBash(t.TempDir())
	for _, cmd := range []string{
		"ls -la",
		"cat a.txt",
		"git status",
		"git diff HEAD~1",
		"git log --oneline",
		"git show",
		"git branch",
		"echo hello",
		"pwd",
		"cd sub && ls",
		"git status && cat x",
		"ls | grep foo",
		"type notes.txt",
		"dir",
		"echo.exe hello", // 剥离 .exe 后缀仍按词表匹配
		"find . -name '*.go'",
	} {
		if !bash.IsReadOnly(mustJSON(t, BashInput{Command: cmd})) {
			t.Errorf("%q 应判定只读", cmd)
		}
	}
}

// 行为:只读分级——危险词、非只读 git 子命令、未识别命令、复合含危险段、词边界误配都判非只读。
func TestBash_IsReadOnlyUnsafe(t *testing.T) {
	bash := NewBash(t.TempDir())
	for _, cmd := range []string{
		"rm foo.txt",              // 危险词
		"del foo.txt",             // Windows 删除
		"git push",                // git 非只读子命令
		"go test ./...",           // 未识别命令(保守侧)
		"echo hi && rm foo",       // 复合:任一子命令危险
		"cat x | sudo tee /etc/y", // 管道后段 sudo
		"find . -name x -delete",  // find 破坏性标志
		"find . -exec rm {} ;",    // find -exec
		"concat a b",      // 词边界:包含 cat 但首词不是 cat
		"permutation sort", // 词边界:包含 rm 但首词不是
		"echo.ext.exe x",  // 剥离 .exe 后是 echo.ext,不在词表(保守侧)
	} {
		if bash.IsReadOnly(mustJSON(t, BashInput{Command: cmd})) {
			t.Errorf("%q 应判定非只读", cmd)
		}
	}
}
