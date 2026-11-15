package main

import (
	"bytes"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// replStub 接缝测试的 REPL 启动 stub:记录收到的选项并返回预设错误(nil 表示成功)。
type replStub struct {
	calls []runOptions
	err   error
}

func (s *replStub) run(opts runOptions) error {
	s.calls = append(s.calls, opts)
	return s.err
}

// newTestRoot 构造注入 stub 与输出缓冲的根命令,CLI 层输出全部落在缓冲里。
func newTestRoot(stub *replStub) (*cobra.Command, *bytes.Buffer, *bytes.Buffer) {
	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
	deps := rootDeps{stdout: out, stderr: errOut, runREPL: stub.run}
	cmd := newRootCommand(deps)
	return cmd, out, errOut
}

// runTestCommand 以 SetArgs + executeCommand 驱动根命令,返回进程退出码。
func runTestCommand(cmd *cobra.Command, errOut *bytes.Buffer, args ...string) int {
	cmd.SetArgs(args)
	return executeCommand(cmd, errOut)
}

// 行为:version 子命令输出版本三要素 devcode v<Version> (<Commit>, go<Go版本>)。
// 默认值 dev/none(注入值经构建期 ldflags 单独验证);不进 REPL、退出码 0。
func TestVersionCommand(t *testing.T) {
	stub := &replStub{}
	cmd, out, errOut := newTestRoot(stub)
	if code := runTestCommand(cmd, errOut, "version"); code != 0 {
		t.Fatalf("version 应成功: code=%d stderr=%q", code, errOut.String())
	}
	want := fmt.Sprintf("devcode v%s (%s, %s)\n", "dev", "none", runtime.Version())
	if got := out.String(); got != want {
		t.Fatalf("version 输出: 期望 %q,实际 %q", want, got)
	}
	if len(stub.calls) != 0 {
		t.Fatal("version 不应进入 REPL")
	}
}

// 行为:无参数进 REPL——runREPL 恰被调用一次、收到零值选项;
// CLI 层自身不产生输出(横幅由 runREPL 负责),退出码 0。
func TestDefaultRunsREPL(t *testing.T) {
	stub := &replStub{}
	cmd, out, errOut := newTestRoot(stub)
	if code := runTestCommand(cmd, errOut); code != 0 {
		t.Fatalf("默认路径应成功: code=%d stderr=%q", code, errOut.String())
	}
	if len(stub.calls) != 1 {
		t.Fatalf("runREPL 应恰被调用一次,实际 %d 次", len(stub.calls))
	}
	if stub.calls[0] != (runOptions{}) {
		t.Fatalf("默认应为零值选项,实际 %+v", stub.calls[0])
	}
	if out.Len() != 0 || errOut.Len() != 0 {
		t.Fatalf("CLI 层不应有输出: stdout=%q stderr=%q", out.String(), errOut.String())
	}
}

// 行为:runREPL 返回的错误经 executeCommand 以 ✗ 前缀写入 stderr、退出码非零(迁移前 REPL 失败的语义)。
func TestREPLPropagates(t *testing.T) {
	stub := &replStub{err: errors.New("boom")}
	cmd, out, errOut := newTestRoot(stub)
	if code := runTestCommand(cmd, errOut); code != 1 {
		t.Fatalf("失败应退出码 1,实际 %d", code)
	}
	if want := "✗ boom\n"; errOut.String() != want {
		t.Fatalf("stderr: 期望 %q,实际 %q", want, errOut.String())
	}
	if out.Len() != 0 {
		t.Fatalf("不应写 stdout: %q", out.String())
	}
}

// 行为:-c/-r 旗标解析入选项结构并如实传给 runREPL;各自单独使用合法,退出码 0、无 stderr。
func TestFlagParsing(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want runOptions
	}{
		{"-c", []string{"-c"}, runOptions{continueLatest: true}},
		{"-r 指定 id", []string{"-r", "abc123"}, runOptions{resumeID: "abc123"}},
		{"--no-logo", []string{"--no-logo"}, runOptions{noLogo: true}},
		{"-r 与 --no-logo 组合", []string{"-r", "abc123", "--no-logo"}, runOptions{resumeID: "abc123", noLogo: true}},
	}
	for _, tc := range cases {
		stub := &replStub{}
		cmd, _, errOut := newTestRoot(stub)
		if code := runTestCommand(cmd, errOut, tc.args...); code != 0 {
			t.Errorf("%s: 应成功: code=%d stderr=%q", tc.name, code, errOut.String())
			continue
		}
		if len(stub.calls) != 1 || stub.calls[0] != tc.want {
			t.Errorf("%s: 选项 %+v,期望 %+v", tc.name, stub.calls, tc.want)
		}
	}
}

// 行为:-c 与 -r 同用时仍报互斥:文案「-c 与 -r 不能同时使用」不变,以 ✗ 前缀走 stderr,
// 退出码非零,runREPL 不被调用(与迁移前一致)。
func TestExclusiveFlags(t *testing.T) {
	stub := &replStub{}
	cmd, out, errOut := newTestRoot(stub)
	if code := runTestCommand(cmd, errOut, "-c", "-r", "abc123"); code != 1 {
		t.Fatalf("互斥应退出码 1,实际 %d", code)
	}
	if want := "✗ -c 与 -r 不能同时使用\n"; errOut.String() != want {
		t.Fatalf("stderr: 期望 %q,实际 %q", want, errOut.String())
	}
	if len(stub.calls) != 0 {
		t.Fatal("互斥时不应进入 REPL")
	}
	if out.Len() != 0 {
		t.Fatalf("互斥不应写 stdout: %q", out.String())
	}
}

// 行为:--help/-h 输出 cobra 结构化帮助到 stdout:用法行、根旗标说明、version 子命令;
// completion 脚本生成器刻意不启用(骨架只暴露 spec 内的子命令)。不进 REPL,退出码 0。
func TestHelp(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"-h"}} {
		stub := &replStub{}
		cmd, out, errOut := newTestRoot(stub)
		if code := runTestCommand(cmd, errOut, args...); code != 0 {
			t.Fatalf("%v: 帮助应成功: code=%d stderr=%q", args, code, errOut.String())
		}
		help := out.String()
		for _, want := range []string{
			"Usage:", "Available Commands:", "version",
			"-c, --continue", "-r, --resume", "--no-logo",
		} {
			if !strings.Contains(help, want) {
				t.Errorf("%v: 帮助缺 %q", args, want)
			}
		}
		if strings.Contains(help, "completion") {
			t.Errorf("%v: completion 生成器不应出现在帮助里", args)
		}
		if len(stub.calls) != 0 {
			t.Fatalf("%v: 帮助不应进入 REPL", args)
		}
	}
}
