package model

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

func TestRecipientRechecksCredentials(t *testing.T) {
	path := t.TempDir()
	var first local.DemoCredential
	var bound string
	for _, phase := range []string{"configure", "restart"} {
		withModelData(t, path, func(d *local.Data) {
			var s Simulation
			c := command()
			if phase == "configure" {
				if _, err := s.Resolve(d); err != ErrInvalid {
					t.Fatal("未设置也能预览")
				}
				if _, err := Save(t.Context(), d, c); err != nil {
					t.Fatal(err)
				}
			}
			v, err := s.Resolve(d)
			if err != nil || v.Revision != 1 || !v.Override || v.Profile != *c.Profiles.Dictionary || len(v.Fingerprint()) != 64 {
				t.Fatal("词典接收方错误", err)
			}
			nested := struct{ preview Simulation }{s}
			if strings.Contains(fmt.Sprintf("%v %+v %#v %#v", s, s, &s, nested), "ZHINIAN-OFFLINE-") {
				t.Fatal("诊断泄露嵌套的合成值")
			}
			if !s.credential.Matches(s.binding) {
				t.Fatal("缺少临时凭据")
			}
			if phase == "configure" {
				first, bound = *s.credential, v.Fingerprint()
				return
			}
			if first == *s.credential || bound != v.Fingerprint() {
				t.Fatal("进程重启后复用了合成凭据或丢失设置")
			}
			raw, err := json.Marshal(v)
			if err != nil || bytes.Contains(raw, []byte("ZHINIAN-OFFLINE-")) {
				t.Fatal("预览含合成凭据")
			}
			old := s.credential
			c.Profiles.Dictionary = nil
			c.Profiles.Global.Account = "changed-account"
			c.ExpectedRevision, c.RequestKey = 1, strings.Repeat("b", 32)
			if _, err := Save(t.Context(), d, c); err != nil {
				t.Fatal(err)
			}
			global, err := s.Resolve(d)
			if err != nil || global.Override || global.Profile != c.Profiles.Global || global.Fingerprint() == bound || old.Matches(s.binding) {
				t.Fatal("切换账号或默认模型后沿用旧凭据")
			}
		})
	}
	// Windows 对实例锁文件禁止共享读取，须关闭两个实例后再扫描整个目录。
	if err := filepath.WalkDir(path, func(file string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		raw, err := os.ReadFile(file)
		if bytes.Contains(raw, []byte("ZHINIAN-OFFLINE-")) || strings.Contains(entry.Name(), "credential") {
			t.Fatal("数据或日志中出现合成凭据")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRecipientBindsAllOptions(t *testing.T) {
	v := Recipient{Profile: sampleProfile(), Revision: 1}
	for _, change := range []func(*Recipient){
		func(r *Recipient) { r.Profile.Provider = "不同" }, func(r *Recipient) { r.Profile.Account = "other" },
		func(r *Recipient) { r.Profile.Endpoint += "/next" }, func(r *Recipient) { r.Profile.Protocol = "other" },
		func(r *Recipient) { r.Profile.Name = "large" }, func(r *Recipient) { r.Profile.ContextTokens++ },
		func(r *Recipient) { r.Profile.OutputTokens++ }, func(r *Recipient) { r.Revision++ }, func(r *Recipient) { r.Override = true },
	} {
		next := v
		change(&next)
		if v.Fingerprint() == next.Fingerprint() {
			t.Fatal("接收方未绑定全部选项")
		}
	}
}

func TestOldAliasesReadOnlyRevision(t *testing.T) {
	for _, field := range []string{"global", "dictionary", "provider", "model", "reserved"} {
		t.Run(field, func(t *testing.T) {
			d := open(t, t.TempDir())
			c := command()
			switch field {
			case "global":
				c.Profiles.Global.Account = "SK-测试组"
			case "dictionary":
				c.Profiles.Dictionary.Account = "ZHINIAN-OFFLINE-TEST"
			case "provider":
				c.Profiles.Global.Provider = "Bearer 旧示例"
			case "model":
				c.Profiles.Global.Name = "sk-sample"
			case "reserved":
				c.Profiles.Global.Name = DisplayName("sk-sample")
			}
			if !c.valid() {
				t.Fatal("这个样本不符合旧版语法")
			}
			raw, err := json.Marshal(record{Schema: 1, Change: c})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = d.SaveSnapshot("settings", "models", 0, raw); err != nil {
				t.Fatal(err)
			}
			got, err := Load(d)
			if err != nil || got.Revision != 1 || got.Profiles != nil {
				t.Fatal("旧配置没有单独保留修订供重配", err)
			}
			var demo Simulation
			if _, err = demo.ResolveChat(d); err == nil {
				t.Fatal("旧别名进入新预览")
			}
			if _, err = Save(t.Context(), d, c); err != ErrInvalid {
				t.Fatal("接受了旧别名的新提交", err)
			}
			next := command()
			next.RequestKey, next.ExpectedRevision = strings.Repeat("c", 32), 1
			if v, e := Save(t.Context(), d, next); e != nil || v.Revision != 2 || v.Profiles == nil {
				t.Fatal("无法重配", e)
			}
		})
	}
}
