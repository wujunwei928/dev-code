// Package repl 实现终端交互层:读取用户输入、驱动模型调用、流式渲染输出,
// 并维护多轮会话历史。后续可在此层套 TUI,不动 agent 核心。
package repl

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/wujunwei928/dev-code/internal/llm"
	"github.com/wujunwei928/dev-code/internal/session"
)

// REPL 是终端交互循环。
type REPL struct {
	model   llm.LanguageModel
	session *session.Session
	system  []anthropic.TextBlockParam
	in      *bufio.Reader
	out     io.Writer
	prompt  string
}

// Config 用于构造 REPL。
type Config struct {
	Model   llm.LanguageModel          // Provider
	Session *session.Session           // 会话历史
	System  []anthropic.TextBlockParam // System Prompt 装配结果
	In      io.Reader                  // 用户输入流
	Out     io.Writer                  // 输出流
	Prompt  string                     // 提示符,留空用 "> "
}

// New 构造 REPL。
func New(cfg Config) *REPL {
	if cfg.Prompt == "" {
		cfg.Prompt = "> "
	}
	return &REPL{
		model:   cfg.Model,
		session: cfg.Session,
		system:  cfg.System,
		in:      bufio.NewReader(cfg.In),
		out:     cfg.Out,
		prompt:  cfg.Prompt,
	}
}

// Run 运行 REPL 主循环,直到遇到 /exit、输入结束(EOF)或 ctx 取消。
func (r *REPL) Run(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		fmt.Fprint(r.out, r.prompt)
		line, err := r.readLine()
		if err == io.EOF {
			fmt.Fprintln(r.out)
			return nil
		}
		if err != nil {
			return err
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if isExitCommand(line) {
			return nil
		}
		if err := r.handleTurn(ctx, line); err != nil {
			if ctx.Err() != nil {
				// ctx 取消(如 Ctrl+C):直接退出,不打印工具/模型错误。
				return ctx.Err()
			}
			// Issue 01 验收:API 失败时输出清晰错误信息,不崩溃,回到提示符。
			fmt.Fprintf(r.out, "⚠ %v\n", err)
		}
	}
}

// handleTurn 处理一次用户输入:发起模型调用、流式渲染、写回历史。
// 失败时不污染历史(本次输入不写入),以便用户重试。
func (r *REPL) handleTurn(ctx context.Context, input string) error {
	// 临时构造本次请求消息:当前历史 + 本次 user 输入(不立即写入 session)。
	messages := append(r.session.Messages(), anthropic.NewUserMessage(anthropic.NewTextBlock(input)))
	call := llm.Call{
		System:   r.system,
		Messages: messages,
	}
	msg, err := r.model.Stream(ctx, call, func(e llm.Event) {
		if e.Type == llm.EventTextDelta {
			fmt.Fprint(r.out, e.TextDelta)
		}
	})
	if err != nil {
		return err
	}
	fmt.Fprintln(r.out)
	// 成功才写回历史。
	r.session.AppendUser(input)
	r.session.Append(msg.ToParam())
	return nil
}

// readLine 读取一行输入,去除末尾换行。
// 仅当未读到任何内容就遇到 EOF 时返回 io.EOF。
func (r *REPL) readLine() (string, error) {
	line, err := r.in.ReadString('\n')
	line = strings.TrimRight(line, "\r\n")
	if err == nil {
		return line, nil
	}
	if err == io.EOF && line != "" {
		return line, nil // 有内容伴随 EOF,先返回内容
	}
	return "", err // 纯 EOF 或其他错误
}

// isExitCommand 报告输入是否为退出命令。
func isExitCommand(line string) bool {
	return line == "/exit" || line == "/quit"
}
