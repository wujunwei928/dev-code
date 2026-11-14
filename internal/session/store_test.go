package session

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
)

// msgFromJSON 用 JSON 构造 MessageParam(tool_use 等结构化块走反序列化最直接)。
func msgFromJSON(t *testing.T, s string) anthropic.MessageParam {
	t.Helper()
	var m anthropic.MessageParam
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("无效消息 JSON %q: %v", s, err)
	}
	return m
}

// mustPersisted 建立落盘会话,返回会话、句柄与文件路径。
func mustPersisted(t *testing.T) (*Session, *Store, string) {
	t.Helper()
	dir := t.TempDir()
	sess, store, err := NewPersisted(dir, "glm-4.6", ".")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return sess, store, filepath.Join(dir, store.Meta().ID+".jsonl")
}

func TestNewPersistedMetaAndGitignore(t *testing.T) {
	dir := t.TempDir()
	_, store, err := NewPersisted(dir, "glm-4.6", "w")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	meta := store.Meta()
	if !sessionIDPattern.MatchString(meta.ID) {
		t.Fatalf("会话 id 不合法: %s", meta.ID)
	}
	if meta.Model != "glm-4.6" || meta.Workdir == "" || meta.CreatedAt.IsZero() {
		t.Fatalf("元数据不完整: %+v", meta)
	}
	// workdir 可能是其他仓库,目录应自带 .gitignore。
	if _, err := os.Stat(filepath.Join(dir, ".gitignore")); err != nil {
		t.Fatal("会话目录缺少 .gitignore")
	}
}

func TestAppendThenResumeRoundTrip(t *testing.T) {
	sess, _, path := mustPersisted(t)
	sess.AppendUser("你好")
	sess.Append(msgFromJSON(t, `{"role":"assistant","content":[{"type":"text","text":"在"}]}`))
	sess.Append(msgFromJSON(t, `{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Read","input":{"path":"a.go"}}]}`))
	sess.Append(msgFromJSON(t, `{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"内容"}]}]}`))

	resumed, store2, err := Resume(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store2.Close()
	if resumed.Len() != 4 {
		t.Fatalf("完整配对应恢复 4 条,实际 %d", resumed.Len())
	}
	if b := resumed.Messages()[0].Content[0].OfText; b == nil || b.Text != "你好" {
		t.Fatalf("首条消息文本不符: %+v", resumed.Messages()[0].Content[0])
	}
	if want := strings.TrimSuffix(filepath.Base(path), ".jsonl"); store2.Meta().ID != want {
		t.Fatalf("恢复后 id 不符: %s want %s", store2.Meta().ID, want)
	}
}

func TestResumeTrimsDanglingToolUse(t *testing.T) {
	sess, store, path := mustPersisted(t)
	sess.AppendUser("hi")
	sess.Append(msgFromJSON(t, `{"role":"assistant","content":[{"type":"text","text":"看下"}]}`))
	// 崩溃现场:assistant 发出 tool_use 后进程终止,没有配对的 tool_result。
	// 恢复前原句柄已随进程退出释放(此处显式 Close,否则 Windows 上
	// 恢复时的修复性 rename 会因文件仍被写句柄持有而失败)。
	sess.Append(msgFromJSON(t, `{"role":"assistant","content":[{"type":"tool_use","id":"t9","name":"Read","input":{}}]}`))
	store.Close()

	resumed, store2, err := Resume(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store2.Close()
	if resumed.Len() != 2 {
		t.Fatalf("悬挂 tool_use 应被修剪为 2 条,实际 %d", resumed.Len())
	}
}

func TestOpenToleratesCorruptTailOnly(t *testing.T) {
	sess, store, path := mustPersisted(t)
	sess.AppendUser("hi")
	store.Close()
	// 模拟崩溃截断的尾行(半个 JSON)。
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"role":"user","content":[{"type":"text","text":"被截`)
	f.Close()

	resumed, store2, err := Resume(path)
	if err != nil {
		t.Fatalf("尾行损坏应容忍: %v", err)
	}
	defer store2.Close()
	if resumed.Len() != 1 {
		t.Fatalf("尾行损坏应只剩 1 条有效消息,实际 %d", resumed.Len())
	}
}

func TestOpenRejectsCorruptMiddleLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "20260101-000000-aaaaaa.jsonl")
	content := `{"id":"20260101-000000-aaaaaa","created_at":"2026-01-01T00:00:00Z","model":"m","workdir":"/w"}` + "\n" +
		`{"broken` + "\n" +
		`{"role":"user","content":[{"type":"text","text":"x"}]}` + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Resume(path); err == nil {
		t.Fatal("中段损坏应报错而非静默丢消息")
	}
}

func TestRewriteSkipsUnchangedAndStaysUsable(t *testing.T) {
	sess, _, path := mustPersisted(t)
	sess.AppendUser("a")
	sess.AppendUser("b")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	// 无变化的 Replace(每轮模型调用的常态):跳过重写,文件字节不变。
	sess.Replace(sess.Messages())
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("无变化的 Replace 不应重写文件")
	}

	// 有变化的 Replace:全量原子重写,行数与内存一致。
	msgs := sess.Messages()
	sess.Replace(msgs[:1])
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(data), "\n"); got != 2 { // 元数据行 + 1 条消息
		t.Fatalf("重写后应为 2 行,实际 %d", got)
	}
	// 重写后继续追加仍写入同一文件。
	sess.AppendUser("c")
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(data), "\n"); got != 3 {
		t.Fatalf("重写后追加应为 3 行,实际 %d", got)
	}
}

func TestListIDsAndLatest(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{
		"20260101-000000-aaaaaa.jsonl",
		"20260102-000000-bbbbbb.jsonl",
		"junk.jsonl",
		"20260103-000000-cccccc.tmp",
		".rewrite-123",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"20260101-000000-aaaaaa", "20260102-000000-bbbbbb"}
	if got := ListIDs(dir); len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("ListIDs = %v, want %v", got, want)
	}
	if id, ok := LatestID(dir); !ok || id != want[1] {
		t.Fatalf("LatestID = %s,%v want %s", id, ok, want[1])
	}
	if _, ok := LatestID(filepath.Join(dir, "不存在")); ok {
		t.Fatal("目录不存在时不应有可恢复会话")
	}
}

// appendRaw 直接向会话文件追加原始字节(模拟崩溃撕裂写)。
func appendRaw(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(s); err != nil {
		t.Fatal(err)
	}
}

// 行为:恢复时把丢弃过内容的文件先修复到与内存一致——带换行的损坏尾行
// 不会因续写升级成中段损坏,再次恢复成功且两条消息完整。
func TestResumeRepairsCorruptTailWithNewline(t *testing.T) {
	sess, store, path := mustPersisted(t)
	sess.AppendUser("hi")
	store.Close()
	appendRaw(t, path, `{"broken`+"\n")

	s2, st2, err := Resume(path)
	if err != nil || s2.Len() != 1 {
		t.Fatalf("首次恢复应容忍尾行损坏: err=%v len=%d", err, s2.Len())
	}
	s2.AppendUser("继续")
	st2.Close()

	s3, st3, err := Resume(path)
	defer st3.Close()
	if err != nil {
		t.Fatalf("续写后再次恢复应成功(文件已在恢复时修复): %v", err)
	}
	if s3.Len() != 2 || s3.Messages()[1].Content[0].OfText.Text != "继续" {
		t.Fatalf("续写消息应完整保留,实际 %d 条", s3.Len())
	}
}

// 行为:无换行的撕裂写(真实崩溃形态)——续写行不与垃圾行合并而被静默丢弃。
func TestResumeRepairsCorruptTailTornWrite(t *testing.T) {
	sess, store, path := mustPersisted(t)
	sess.AppendUser("hi")
	store.Close()
	appendRaw(t, path, `{"role":"user","content":[{"type":"text","text":"被截`)

	s2, st2, err := Resume(path)
	if err != nil || s2.Len() != 1 {
		t.Fatalf("首次恢复应容忍并只剩 1 条: err=%v len=%d", err, s2.Len())
	}
	s2.AppendUser("继续")
	st2.Close()

	s3, st3, err := Resume(path)
	defer st3.Close()
	if err != nil {
		t.Fatalf("再次恢复应成功: %v", err)
	}
	if s3.Len() != 2 || s3.Messages()[1].Content[0].OfText.Text != "继续" {
		t.Fatalf("续写消息不应与垃圾行合并丢失,实际 %d 条", s3.Len())
	}
}

// 行为:恢复修剪掉的悬挂 tool_use 落盘清除,续写后不再复活。
func TestResumeRepairsTrimmedDangling(t *testing.T) {
	sess, store, path := mustPersisted(t)
	sess.AppendUser("hi")
	sess.Append(msgFromJSON(t, `{"role":"assistant","content":[{"type":"tool_use","id":"t9","name":"Read","input":{}}]}`))
	store.Close()

	s2, st2, err := Resume(path)
	if err != nil || s2.Len() != 1 {
		t.Fatalf("首次恢复应修剪为 1 条: err=%v len=%d", err, s2.Len())
	}
	s2.AppendUser("继续")
	st2.Close()

	s3, st3, err := Resume(path)
	defer st3.Close()
	if err != nil {
		t.Fatalf("再次恢复应成功: %v", err)
	}
	if s3.Len() != 2 {
		t.Fatalf("修剪应已落盘,恢复应为 2 条,实际 %d", s3.Len())
	}
	for i, m := range s3.Messages() {
		for _, b := range m.Content {
			if b.OfToolUse != nil {
				t.Fatalf("第 %d 条仍含未配对 tool_use,悬挂回合复活", i+1)
			}
		}
	}
}

// 行为:尾行 JSON 完整但缺换行(撕裂写的另一半形态)——恢复时补齐,
// 续写不与残缺行合并,再次恢复消息完整。
func TestResumeRepairsTailWithoutNewline(t *testing.T) {
	sess, store, path := mustPersisted(t)
	sess.AppendUser("hi")
	store.Close()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.TrimSuffix(data, []byte("\n")), 0o600); err != nil {
		t.Fatal(err)
	}

	s2, st2, err := Resume(path)
	if err != nil || s2.Len() != 1 {
		t.Fatalf("缺尾换行应正常恢复: err=%v len=%d", err, s2.Len())
	}
	s2.AppendUser("继续")
	st2.Close()

	s3, st3, err := Resume(path)
	defer st3.Close()
	if err != nil {
		t.Fatalf("续写后再次恢复应成功: %v", err)
	}
	if s3.Len() != 2 || s3.Messages()[1].Content[0].OfText.Text != "继续" {
		t.Fatalf("续写消息不应与残缺行合并丢失,实际 %d 条", s3.Len())
	}
}

func TestSessionDegradesWhenStoreFails(t *testing.T) {
	sess, store, _ := mustPersisted(t)
	store.Close() // 强制后续写盘失败
	sess.AppendUser("仍然可用")
	if sess.Len() != 1 {
		t.Fatalf("降级后 Append 仍应生效,Len=%d", sess.Len())
	}
	if sess.store != nil {
		t.Fatal("写盘失败后应降级为内存会话(store=nil)")
	}
	sess.Replace(sess.Messages()) // store 已降级,Replace 不应 panic
	sess.AppendUser("再追加")
	if sess.Len() != 2 {
		t.Fatalf("降级为一次性,后续操作不受影响,Len=%d", sess.Len())
	}
}
