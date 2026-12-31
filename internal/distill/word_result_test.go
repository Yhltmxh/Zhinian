package distill

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

type wordProof bool

func (v wordProof) Valid() bool { return bool(v) }

func TestWordResult(t *testing.T) {
	ctx := t.Context()
	data, err := local.OpenData(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := data.Close(); err != nil {
			t.Error(err)
		}
	})
	p := policy.New(data)
	h, err := p.Head()
	if err != nil {
		t.Fatal(err)
	}
	batch, err := ExtractWords(wordInputs(), nil, []byte("["+wordOne+","+wordTwo+"]"))
	if err != nil {
		t.Fatal(err)
	}
	saved, err := batch.Saved(data)
	if err != nil || saved || len(batch.Record()) != 64 {
		t.Fatal("未授权即保存或没有固定原建议", err)
	}
	cmd := policy.LocalCommand{RequestKey: strings.Repeat("a", 32), ExpectedIdentity: h.Identity, Action: policy.Store, Source: "ime-result", Collection: "sample", WordInput: strings.Repeat("d", 64), Records: []string{batch.Record()}}
	if err = batch.Save(ctx, data, p, cmd, "", wordProof(true)); err == nil {
		t.Fatal("缺少保存许可")
	}
	r, _, err := p.Decide(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	other, err := local.OpenData(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := other.Close(); err != nil {
			t.Error(err)
		}
	})
	if err = batch.Save(ctx, other, p, cmd, r.ID, wordProof(true)); !errors.Is(err, policy.ErrDenied) {
		t.Error("用原数据根的许可跨根写入", err)
	}
	if err = batch.Save(ctx, data, p, cmd, r.ID, wordProof(false)); err == nil {
		t.Fatal("来源已释放")
	}
	if err = batch.Save(ctx, data, p, cmd, r.ID, wordProof(true)); err != nil {
		t.Fatal(err)
	}
	if ok, err := batch.Saved(data); !ok || err != nil {
		t.Fatal("查不到原结果", err)
	}
	if err = batch.Verify(ctx, data, p, r.ID); !errors.Is(err, policy.ErrDenied) {
		t.Fatal("用保存许可阅读", err)
	}
	cmd.RequestKey, cmd.Action, cmd.ExpectedRevision = strings.Repeat("b", 32), policy.Read, 1
	read, _, err := p.Decide(ctx, cmd)
	if err != nil || batch.Verify(ctx, data, p, read.ID) != nil {
		t.Fatal("不能复核原结果", err)
	}
	if err = batch.Verify(ctx, other, p, read.ID); !errors.Is(err, policy.ErrDenied) {
		t.Error("用原数据根的许可跨根核对", err)
	}
	altered, err := ExtractWords(wordInputs(), nil, []byte("[]"))
	if err != nil || altered.Record() == batch.Record() || altered.Verify(ctx, data, p, read.ID) == nil {
		t.Fatal("相同输入收到不同答案时应停止复用")
	}
	snap, err := data.ReadSnapshot("results", "word-"+batch.Key)
	if err != nil || snap.Revision != 1 || !bytes.Contains(snap.Body, []byte("重庆银行")) || bytes.Contains(snap.Body, []byte("接口联调")) || bytes.Contains(snap.Body, []byte("s1\"")) {
		t.Fatal("没有保存最小原建议", err)
	}
	batch.Items[0].Code = "other"
	if batch.Verify(ctx, data, p, read.ID) == nil {
		t.Fatal("允许覆盖原始结果")
	}
}
