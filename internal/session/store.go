// store.go 提供会话文件的追加式持久化与跨重启恢复(ADR-0004)。
//
// 会话文件是每行一条 JSON 的文本:首行 Meta 元数据,其后每行一条 MessageParam
// (与 Context Archive 的 history-*.jsonl 同源格式)。平时逐条追加写盘;
// 压缩或回滚替换历史时全量原子重写(临时文件+rename)。恢复时丢弃尾部
// 不完整的回合,保持 Tool Use/Tool Result 配对合法(ADR-0002)。
package session

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
)

// Meta 是会话文件首行的元数据,仅供展示与提示;恢复后的运行配置以当前环境为准。
type Meta struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	Model     string    `json:"model"`
	Workdir   string    `json:"workdir"`
}

// sessionIDPattern 合法会话 id:日期时间-6 位十六进制(可读且可按名排序)。
var sessionIDPattern = regexp.MustCompile(`^\d{8}-\d{6}-[0-9a-f]{6}$`)

// Store 是一个会话文件的持久化句柄。
type Store struct {
	path     string
	dir      string
	meta     Meta
	file     *os.File // 追加写句柄;Rewrite 后重开
	snapshot []byte   // 与文件当前内容一致的字节(元数据行+全部消息行)
}

// SessionsDir 返回 workdir 下的会话文件目录。
func SessionsDir(workdir string) string {
	return filepath.Join(workdir, ".devcode", "sessions")
}

// CreateStore 新建会话文件并返回追加句柄;id 为时间戳加随机后缀。
func CreateStore(dir, model, workdir string) (*Store, error) {
	abs, err := filepath.Abs(workdir)
	if err != nil {
		abs = workdir
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	ensureGitignore(dir)
	meta := Meta{ID: newID(time.Now()), CreatedAt: time.Now().Round(0), Model: model, Workdir: abs}
	snapshot, err := encodeLine(meta)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, meta.ID+".jsonl")
	if err := os.WriteFile(path, snapshot, 0o600); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return &Store{path: path, dir: dir, meta: meta, file: file, snapshot: snapshot}, nil
}

// OpenStore 打开既有会话文件,返回句柄与修剪后的消息历史。
// 仅容忍最后一行损坏(崩溃截断的典型现场);中段损坏视为真实损坏报错。
// 文件字节与重建快照不一致时(尾行损坏丢弃、修剪悬挂回合、尾行缺换行等)
// 先原子重写到与内存一致,再开追加句柄——否则续写落在不一致字节之后,
// 会把尾部问题升级成中段损坏或与残缺行合并而丢消息。
func OpenStore(path string) (*Store, []anthropic.MessageParam, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	content := strings.TrimRight(string(data), "\n")
	if content == "" {
		return nil, nil, fmt.Errorf("会话文件为空: %s", path)
	}
	lines := strings.Split(content, "\n")
	var meta Meta
	if err := json.Unmarshal([]byte(lines[0]), &meta); err != nil {
		return nil, nil, fmt.Errorf("会话文件首行不是合法元数据: %w", err)
	}
	var messages []anthropic.MessageParam
	for i, line := range lines[1:] {
		if line == "" {
			continue
		}
		var m anthropic.MessageParam
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			if i == len(lines[1:])-1 {
				break // 尾行损坏:丢弃,不视为整体失败。
			}
			return nil, nil, fmt.Errorf("会话文件第 %d 行损坏: %w", i+2, err)
		}
		messages = append(messages, m)
	}
	messages = trimDangling(messages)
	snapshot, err := rebuildSnapshot(meta, messages)
	if err != nil {
		return nil, nil, err
	}
	s := &Store{path: path, dir: filepath.Dir(path), meta: meta, snapshot: snapshot}
	if !bytes.Equal(snapshot, data) {
		if err := s.rewrite(snapshot); err != nil {
			return nil, nil, err
		}
	} else {
		file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, nil, err
		}
		s.file = file
	}
	return s, messages, nil
}

// Meta 返回会话元数据。
func (s *Store) Meta() Meta { return s.meta }

// AppendMessage 把一条消息追加写盘(不经缓冲,进程崩溃不丢已写消息)。
func (s *Store) AppendMessage(m anthropic.MessageParam) error {
	if s.file == nil {
		return fmt.Errorf("会话文件已关闭: %s", s.path)
	}
	line, err := encodeLine(m)
	if err != nil {
		return err
	}
	if _, err := s.file.Write(line); err != nil {
		return err
	}
	s.snapshot = append(s.snapshot, line...)
	return nil
}

// Rewrite 用 messages 全量原子重写会话文件(临时文件+rename);与文件当前
// 字节一致时跳过——每轮模型调用都会经过一次 Replace,跳过使常态成本为零。
func (s *Store) Rewrite(messages []anthropic.MessageParam) error {
	next, err := rebuildSnapshot(s.meta, messages)
	if err != nil {
		return err
	}
	if bytes.Equal(next, s.snapshot) {
		return nil
	}
	return s.rewrite(next)
}

// rewrite 以临时文件+rename 原子落盘给定字节,并重开追加句柄。
func (s *Store) rewrite(next []byte) error {
	tmp, err := os.CreateTemp(s.dir, ".rewrite-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(next); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	// 先关闭旧句柄再替换,规避 Windows 上替换被打开文件的限制。
	if s.file != nil {
		s.file.Close()
		s.file = nil
	}
	if err := os.Rename(name, s.path); err != nil {
		os.Remove(name)
		return err
	}
	file, err := os.OpenFile(s.path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	s.file = file
	s.snapshot = next
	return nil
}

// Close 关闭追加句柄。
func (s *Store) Close() error {
	if s.file == nil {
		return nil
	}
	err := s.file.Close()
	s.file = nil
	return err
}

// ListIDs 返回目录中全部合法会话 id(升序);目录不存在时为空。
func ListIDs(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".jsonl")
		if sessionIDPattern.MatchString(id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// LatestID 返回目录中最新的会话 id;没有可恢复会话时 ok=false。
func LatestID(dir string) (string, bool) {
	ids := ListIDs(dir)
	if len(ids) == 0 {
		return "", false
	}
	return ids[len(ids)-1], true
}

// trimDangling 丢弃尾部不完整的回合:最后一条消息是 assistant 且含 tool_use,
// 却没有后续配对的 tool_result(崩溃典型现场),整条移除以维持配对合法。
func trimDangling(messages []anthropic.MessageParam) []anthropic.MessageParam {
	for len(messages) > 0 {
		last := messages[len(messages)-1]
		if last.Role != "assistant" || !hasToolUse(last) {
			break
		}
		messages = messages[:len(messages)-1]
	}
	return messages
}

func hasToolUse(m anthropic.MessageParam) bool {
	for _, b := range m.Content {
		if b.OfToolUse != nil {
			return true
		}
	}
	return false
}

// rebuildSnapshot 重建会话文件的完整字节(元数据行+全部消息行)。
func rebuildSnapshot(meta Meta, messages []anthropic.MessageParam) ([]byte, error) {
	var buf bytes.Buffer
	line, err := encodeLine(meta)
	if err != nil {
		return nil, err
	}
	buf.Write(line)
	for _, m := range messages {
		line, err := encodeLine(m)
		if err != nil {
			return nil, err
		}
		buf.Write(line)
	}
	return buf.Bytes(), nil
}

// encodeLine 编码一行 JSON(Encoder 自带换行;不转义 HTML,同 compact 归档格式)。
func encodeLine(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// newID 生成「日期时间-随机后缀」的会话 id。
func newID(t time.Time) string {
	var b [3]byte
	if _, err := rand.Read(b[:]); err != nil {
		ns := t.UnixNano()
		b[0], b[1], b[2] = byte(ns), byte(ns>>8), byte(ns>>16)
	}
	return t.Format("20060102-150405") + "-" + hex.EncodeToString(b[:])
}

// ensureGitignore 在会话目录缺 .gitignore 时写入忽略全部——workdir 可能是
// 其他仓库,不能只依赖 dev-code 自己的 .gitignore(同 compact 归档目录做法)。
func ensureGitignore(dir string) {
	path := filepath.Join(dir, ".gitignore")
	if _, err := os.Stat(path); err == nil {
		return
	}
	_ = os.WriteFile(path, []byte("*\n"), 0o600)
}
