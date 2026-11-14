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
		"Remove-Item -Recurse -Force C:\\Windows", // Windows 反斜杠系统目录
		"rm -rf '/'",                             // 引号包裹的盘根
		"rm --recursive --force /",                // 长选项旗标
		"rm -rf /etc; echo done",                  // 目标路径紧接连接符
		"rm -rf /&& echo done",                    // 无空格连接符
		"Remove-Item -Recurse -Force C:\\Windows; echo done",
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
		"git branch -v", // 查询旗标白名单内
		"git branch -a", //
		"echo hello",
		"pwd",
		"cd sub && ls",
		"git status && cat x",
		"git status -uall", // -u 只对 branch 判写,untracked 模式不受影响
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
		"git branch -D feature",   // git 分支删除旗标
		"git branch -m old new",   // git 分支改名旗标
		"git branch feature-v2",   // 位置参数=创建分支(写)
		"git branch -f other HEAD", // 位置参数+强制旗标
		"rg --pre gdb -n main",    // rg --pre 注入预处理命令
		"rg --pre=./p.sh x",       // rg --pre= 等号形态
		"rg --pre\tgdb x",         // 制表符分隔的 --pre
		"env",                     // env 前缀可执行任意命令
		"env GIT=1 git push",      // env 注入环境并执行写命令
		"git diff --no-index --output=proof.patch a.txt b.txt", // --output 写文件
		"git log --output=x.log",  // log --output 写文件
		"git show --output=y",     // show --output 写文件
		"git branch --unset-upstream", // branch 写上游配置
		"git branch -u origin/main",   // branch -u 写上游配置
		"git branch --edit-description", // branch 编辑描述(写+启动编辑器)
		"git branch -e",                // --edit-description 短形态
		"echo review\nmkdir proof",     // 多行命令:第二行未识别命令
		"go test ./...",           // 未识别命令(保守侧)
		"echo hi && rm foo",       // 复合:任一子命令危险
		"echo review > proof.txt", // 重定向写文件
		"cat a.go > b.go",         // 安全首词加重定向
		"grep x a >> b",           // 追加重定向
		"cat < in.txt",            // 安全首词加输入重定向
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
