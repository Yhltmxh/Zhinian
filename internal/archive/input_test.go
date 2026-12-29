package archive

import (
	"bytes"
	"encoding/base64"
	"encoding/json/v2"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

func markdown(in Input, ref Ref) []byte { return readingCopy(in, ref, currentSchema, nil) }

func exampleInput() Input {
	return Input{Source: "example", Collection: "sample", Key: "first", Location: "内置样本 · 1", Title: "一次合成操作", Messages: []Message{
		{Key: "m1", Position: 1, Role: "user", Text: "前文\n    保留空白  \n", At: "2026-06-01T13:14:00+08:00"},
		{Key: "m2", Parent: "m1", Position: 2, Role: "assistant", Text: "请检查配置。"},
	}}
}

func mustRef(t *testing.T, in Input) Ref {
	t.Helper()
	r, err := Identify(in)
	if err != nil || r.Source != in.Source || r.Collection != in.Collection || len(r.Version) != 64 || !strings.HasPrefix(r.ID, "C") {
		t.Fatalf("原文标识不可用 %v", err)
	}
	return r
}

func TestIdentifyVersions(t *testing.T) {
	a := exampleInput()
	base := mustRef(t, a)
	a.Location = "另一批 · 2"
	if got := mustRef(t, a); got != base {
		t.Fatal("按导出包装重复导入")
	}
	a.Key = "other"
	other := mustRef(t, a)
	if other.ID == base.ID || other.Version == base.Version {
		t.Fatal("按标题或内容合并不同会话")
	}
	for _, change := range []func(*Input){
		func(v *Input) { v.Title += "（改名）" },
		func(v *Input) { v.Messages[0].Text = strings.TrimSpace(v.Messages[0].Text) },
		func(v *Input) { v.Messages[1].Role = "user" },
		func(v *Input) { v.Messages[1].At = "2026-06-02T00:00:00Z" },
	} {
		b := exampleInput()
		change(&b)
		ref := mustRef(t, b)
		if ref.ID != base.ID || ref.Version == base.Version {
			t.Fatal("未分开会话和内容身份")
		}
	}
}

func TestInvalidEvidence(t *testing.T) {
	for _, change := range []func(*Input){
		func(v *Input) { v.Source = "other" }, func(v *Input) { v.Collection = "" }, func(v *Input) { v.Key = "" }, func(v *Input) { v.Title = " " }, func(v *Input) { v.Location = "" },
		func(v *Input) { v.Messages = nil }, func(v *Input) { v.Messages[1].Key = "m1" }, func(v *Input) { v.Messages[1].Parent = "missing" },
		func(v *Input) { v.Messages[0].At = "昨天" }, func(v *Input) { v.Messages[0].Text = " " }, func(v *Input) { v.Messages[1].Role = "USER" },
		func(v *Input) { v.Messages[1].Position = 1 }, func(v *Input) { v.Messages[1].Text = string([]byte{0xff}) },
		func(v *Input) { v.Messages[0].Text = strings.Repeat("界", 1<<20) }, func(v *Input) { v.Messages = slices.Repeat(v.Messages, 3000) },
	} {
		in := exampleInput()
		change(&in)
		if ref, err := Identify(in); err == nil || ref != (Ref{}) {
			t.Fatal("异常会话获得可被保存的身份")
		}
	}
}

func TestReadableOriginal(t *testing.T) {
	in := exampleInput()
	in.Title = "# 标题\n![图](https://outside.invalid/)"
	in.Key = "../标题"
	in.Messages[1].Role = "unknown"
	in.Messages[1].Text = "~~~\n~~~text\n<script>测试</script>\n~~~~~\n![[外部引用]]"
	r := mustRef(t, in)
	body := markdown(in, r)
	for _, text := range []string{"用户", "未知角色", "未提供时间", "2026-06-01T13:14:00+08:00", "m1", "m2", r.ID, "内置样本", in.Messages[0].Text, in.Messages[1].Text} {
		if !bytes.Contains(body, []byte(text)) {
			t.Fatalf("阅读版遗漏合成信息 %q", text)
		}
	}
	if strings.Contains(string(body), "\n![图]") || !strings.Contains(string(body), "~~~~~~text\n"+in.Messages[1].Text+"\n~~~~~~\n") {
		t.Fatal("标题或原话能提前结束纯文本区域")
	}
}

func TestRequiresRFC3339(t *testing.T) {
	for _, value := range []string{"2026-01-01T00:00:00+24:00", "2026-01-01T00:00:00+08:60", "2026-01-01T1:00:00Z", "2026-01-01T00:00:00,123Z", "2026-01-01T00:00:00.1234567890Z"} {
		in := exampleInput()
		in.Messages[0].At = value
		if _, err := Identify(in); err == nil {
			t.Errorf("接受不可靠的时间 %s", value)
		}
	}
}

func TestPublishedTextIndependentOfBatchLocation(t *testing.T) {
	in := exampleInput()
	ref := mustRef(t, in)
	in.Location = "首次接收所见的临时批次甲"
	before := markdown(in, ref)
	in.Location = "此次授权的另一批次乙"
	after := markdown(in, ref)
	if !bytes.Equal(before, after) || bytes.Contains(before, []byte("临时批次甲")) || bytes.Contains(after, []byte("另一批次乙")) {
		t.Fatal("重新批准同一内容时把早先的临时位置带入阅读版")
	}
}

func TestChatGPTInput(t *testing.T) {
	in := exampleInput()
	first, err := ChatGPTCollection(1)
	if _, zero := ChatGPTCollection(0); zero == nil || err != nil || first != "set-1" {
		t.Fatal("集合编号未核实")
	}
	in.Source, in.Collection = "chatgpt", first
	one := mustRef(t, in)
	body := string(markdown(in, one))
	if !strings.Contains(body, "ChatGPT") || strings.Contains(body, "内置样本") {
		t.Fatal("混淆数据源")
	}
	in.Collection = "set-9999"
	if other := mustRef(t, in); other.ID == one.ID || other.Scope() == one.Scope() {
		t.Fatal("跨账号合并同键会话")
	}
	for _, collection := range []string{"sample", "set-0", "set-1/", "set-01", "set-10000", "set-２", ""} {
		in.Collection = collection
		if _, err := Identify(in); err == nil {
			t.Fatal("误认本地集合")
		}
	}
}

func TestMeasureBoundEvidence(t *testing.T) {
	in := exampleInput()
	f := mustRef(t, in)
	for _, location := range []string{in.Location, "条目 1 · 会话 1", "引号\"和换行\n"} {
		in.Location = location
		body, _ := json.Marshal(in)
		ref, n, err := Measure(in)
		if err != nil || ref != f || n != len(body) {
			t.Fatal("批次位置必须计入容量，但不参与判重")
		}
	}
}

// 多条回复共用一个短上文时，可用的 2 MiB 证据几乎全是消息键。阅读版必须仍能登记文件。
func TestReadingCopySizeForPunctuation(t *testing.T) {
	in := chatInput()
	in.Messages = in.Messages[:1]
	for i := range 475 {
		key := strings.Repeat("~", 4020) + strconv.Itoa(i)
		in.Messages = append(in.Messages, Message{Key: key, Parent: "m1", Text: "同级回复", Role: "assistant", Position: i + 2})
	}
	in.Branch = &Branch{Tip: in.Messages[1].Key}
	r := mustRef(t, in)
	legacy := render(in, r, 2, nil)
	if len(legacy) <= local.SnapshotLimit {
		t.Fatal("未重现旧格式的字符展开")
	}
	if body := markdown(in, r); !bytes.Equal(body, readingCopy(in, r, 2, nil)) || len(body) > local.SnapshotLimit || !bytes.Contains(body, []byte(in.Messages[1].Key)) {
		t.Fatalf("合法输入无法保留完整定位，阅读版共 %d 字节", len(body))
	}
}

func TestReadingCopyKeepsKeysUnambiguous(t *testing.T) {
	in := fork()
	in.Messages[2].Key = "choice\tA"
	in.Messages[3].Key = "choice A"
	in.Branch.Tip = in.Messages[3].Key
	in.Messages[0].Key = "x``\n![图](outside)"
	in.Messages[1].Parent = in.Messages[0].Key
	ref := mustRef(t, in)
	legacy := readingCopy(in, ref, 2, nil)
	if !validSchema(2, nil) || validSchema(2, &delta{}) || !bytes.Contains(legacy, []byte("消息 choice A")) {
		t.Fatal("上一版首份格式不兼容，或误认开发中的旧增量")
	}
	body := string(markdown(in, ref))
	for _, key := range []string{"`\"choice\\tA\"`", "`\"choice A\"`", "```\"x``\\n![图](outside)\"```"} {
		if !strings.Contains(body, key) {
			t.Error("未保留有歧义的定位键", key)
		}
	}
}

func TestConversationWithoutUpstreamKey(t *testing.T) {
	in := chatInput()
	in.Key = ""
	ref := mustRef(t, in)
	in.Location = "另一份文件中的位置"
	if r := mustRef(t, in); r != ref {
		t.Fatal("仅因上传位置变化丢失完全相同的快照")
	}
	if !bytes.Contains(markdown(in, ref), []byte("来源会话键未提供")) {
		t.Fatal("阅读版没有说明身份限制")
	}
	for _, change := range []func(*Input){
		func(x *Input) { x.Key = ref.Version },
		func(x *Input) { x.Collection = "set-4" },
		func(x *Input) { x.Title += "改名" },
		func(x *Input) { x.Messages[0].Text += " " },
		func(x *Input) { x.Messages[1].Role = "user" },
	} {
		other := chatInput()
		other.Key = ""
		change(&other)
		if r := mustRef(t, other); r.ID == ref.ID || r.Scope() == ref.Scope() {
			t.Fatal("按近似内容或另一个集合错误认领同一会话")
		}
	}
}

// DEL 在 JSON 中占一字节，带引号的原样输出却占四字节。把合法证据填到边界，
// 第二份仅改标题，各条都沿用，需要为出处和版本另留空间。
func TestDeltaWithLargeEscapedKeys(t *testing.T) {
	in := chatInput()
	in.Title = strings.Repeat("~", 4096)
	in.Key, in.ProjectKey, in.ProjectName = in.Title, in.Title, in.Title
	in.Branch = &Branch{}
	in.Messages = in.Messages[:1]
	for i := range 500 {
		in.Messages = append(in.Messages, Message{Key: "k" + strconv.Itoa(i), Parent: "m1", Position: i + 2, Role: "user", Text: "x"})
	}
	size := in
	size.Location = ""
	encoded, err := json.Marshal(size)
	if err != nil {
		t.Fatal(err)
	}
	left := maxEvidence - len(encoded)
	for i := 1; i < len(in.Messages); i++ {
		n := min(left, 4096-len(in.Messages[i].Key))
		in.Messages[i].Key += strings.Repeat("\x7f", n)
		left -= n
	}
	base := mustRef(t, in)
	more := in
	more.Title = "x" + in.Title[1:]
	ref := mustRef(t, more)
	c := compareVersions(ref, more)
	c.plan.First = base.Version
	c.consider(base, in, nil)
	if left != 0 || len(render(more, ref, 3, &c.plan)) <= local.SnapshotLimit {
		t.Fatal("未覆盖旧版增量超限的边界")
	}
	raw := more.Messages[1].Key
	want := "（Base64URL）`" + base64.RawURLEncoding.EncodeToString([]byte(raw)) + "`"
	if !validSchema(3, &c.plan) || messageKey(currentSchema, raw) != want || messageKey(3, raw) == want {
		t.Fatal("无法辨认原键编码，或旧回执格式已变化")
	}
	if body := readingCopy(more, ref, currentSchema, &c.plan); len(body) > local.SnapshotLimit {
		t.Fatalf("阅读版超过写入上限，共 %d 字节", len(body))
	}
	// 模拟旧版已经收好证据，但文件超限，连新建意图也未能登记。升级后重交必须能
	// 继续此操作，文件已暂存、已发布和回执补记时也必须使用完全相同的字节。
	a := openArchive(t, t.TempDir())
	saveVersion(t, a, in, "1")
	r := request(t, a, more, "2")
	e := evidence{Schema: 3, Input: more, Ref: ref, Delta: &c.plan, Write: ref.write(r.Root, true)}
	if err := a.persist(e, 0); err != nil || !a.data.UnusedWrite(e.Write.Operation) {
		t.Fatal("未能模拟超限遗留证据", err)
	}
	if _, err := a.Save(t.Context(), r); err != nil {
		t.Fatal("升级后仍因阅读版超限无法继续", err)
	}
	if ok, err := a.Confirmed(t.Context(), r); err != nil || !ok {
		t.Fatal("不能核实升级后补办的回执", err)
	}
}
