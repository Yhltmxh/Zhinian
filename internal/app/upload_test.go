package app

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// 故意保留可追踪的合成标记，文件名不作为来源标识。
const exported = `{"conversation_id":"e1","title":"合成甲","project_id":"p","project_name":"演练","create_time":1704067200,"mapping":{"a":{"id":"a","parent":null,"children":[],"message":{"id":"m","author":{"role":"user"},"content":{"content_type":"text","parts":["甲的原话"]}}}},"current_node":"a"}`

func uploadTicket(t *testing.T, a *App, key string, number int) UploadTicket {
	t.Helper()
	cmd := UploadCommand{Decision: decide(t, a, key), Collection: number}
	got, err := a.PrepareUpload(t.Context(), cmd)
	if err != nil || got.ID == "" || got.Revoked {
		t.Fatal("接收未获准", err)
	}
	again, err := a.PrepareUpload(t.Context(), cmd)
	if err != nil || again != got {
		t.Fatal("重交产生不同的接收许可", err)
	}
	return UploadTicket{Grant: got.ID, Collection: number}
}

func TestUploadOnce(t *testing.T) {
	root := t.TempDir()
	a := openApp(t, root)
	defer closeApp(t, a)
	defer a.Stop()
	if _, err := a.PrepareUpload(t.Context(), UploadCommand{Decision: decide(t, a, "1")}); !errors.Is(err, ErrInvalid) {
		t.Fatal("未指定集合")
	}
	ticket := uploadTicket(t, a, "1", 7)
	for _, bad := range []UploadTicket{{Grant: ticket.Grant, Collection: 8}, {Collection: 7}, {Grant: "G" + strings.Repeat("a", 64), Collection: 7}} {
		body := strings.NewReader(exported)
		if _, err := a.InspectUpload(t.Context(), bad, body); err == nil || body.Len() != len(exported) {
			t.Fatal("权限核实前已读取输入")
		}
	}
	mixed := "[" + exported + "," + exported + `,{"title":"其他"},{"mapping":null}]`
	p, err := a.InspectUpload(t.Context(), ticket, strings.NewReader(mixed))
	if err != nil || p.ID != ticket.Grant || len(p.Options) != 1 || p.Duplicates != 1 || p.Invalid != 1 {
		t.Fatal("不能核对逐项结果", err)
	}
	b, err := json.Marshal(p)
	for _, expected := range []string{`"collection":7`, `"unrecognized":1`, `"project":"演练"`, `"created":"2024-01-01T00:00:00Z"`, `"location":"条目 1 · 会话 1"`} {
		if err != nil || !strings.Contains(string(b), expected) || strings.Contains(string(b), "甲的原话") {
			t.Fatal("清单缺少范围或泄漏正文", expected)
		}
	}
	body := strings.NewReader(exported)
	if _, err := a.InspectUpload(t.Context(), ticket, body); err == nil || body.Len() != len(exported) {
		t.Fatal("旧许可再次接收文件")
	}
	if x, err := a.UploadPreview(t.Context(), ticket); err != nil || !reflect.DeepEqual(p, x) {
		t.Fatal("丢失响应不能核对清单", err)
	}
	if _, err := a.UploadPreview(t.Context(), UploadTicket{Grant: ticket.Grant, Collection: 8}); err == nil {
		t.Fatal("集合错配仍返回标题")
	}
	if _, err := a.Revoke(t.Context(), RevokeCommand{Decision: decide(t, a, "2"), Grant: ticket.Grant}); err != nil {
		t.Fatal(err)
	}
	if got, err := a.UploadPreview(t.Context(), ticket); !errors.Is(err, ErrExpired) || len(got.Options) != 0 {
		t.Fatal("撤销后还能看到临时清单")
	}
	for _, path := range []string{"private/archive", "private/tasks", "sources"} {
		if _, err := os.Stat(filepath.Join(root, path)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("未签收就写入原文")
		}
	}
}

func TestFailedInputSpent(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	ticket := uploadTicket(t, a, "1", 1)
	if p, err := a.InspectUpload(t.Context(), ticket, io.MultiReader(strings.NewReader(exported), errReader{})); err == nil || p.ID != "" || len(p.Options) != 0 || strings.Contains(err.Error(), "禁止回显") {
		t.Fatal("中断后仍可用或泄露错误")
	}
	body := strings.NewReader(exported)
	if _, err := a.InspectUpload(t.Context(), ticket, body); err == nil || body.Len() != len(exported) {
		t.Fatal("失败后静默重传")
	}
	if s, err := a.Permissions(); err != nil || len(s.Grants) != 0 {
		t.Fatal("失败许可仍在有效清单中")
	}
}

type errReader struct{}

// Read 模拟网络中断，内部错误不能越过业务层。
func (errReader) Read([]byte) (int, error) { return 0, errors.New("禁止回显") }

func TestUploadExpiry(t *testing.T) {
	root := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		a := openApp(t, root)
		defer closeApp(t, a)
		defer a.Stop()
		ticket := uploadTicket(t, a, "1", 1)
		if _, err := a.InspectUpload(t.Context(), ticket, strings.NewReader(exported)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(15 * time.Minute)
		synctest.Wait()
		if len(a.previews) != 0 {
			t.Fatal("到期后未释放")
		}
		if _, err := a.UploadPreview(context.Background(), ticket); !errors.Is(err, ErrExpired) {
			t.Fatal("临时清单未过期")
		}
	})
}

func TestInterruptStalledUpload(t *testing.T) {
	for _, event := range []string{"撤销", "停服", "超时"} {
		t.Run(event, func(t *testing.T) {
			root := t.TempDir()
			synctest.Test(t, func(t *testing.T) {
				a := openApp(t, root)
				defer closeApp(t, a)
				defer a.Stop()
				ticket := uploadTicket(t, a, "1", 1)
				r, w := io.Pipe()
				defer w.Close()
				defer r.Close()
				result := make(chan error, 1)
				go func() {
					_, err := a.InspectUpload(t.Context(), ticket, r)
					result <- err
				}()
				synctest.Wait()
				select {
				case <-result:
					t.Fatal("没有进入读取阶段")
				default:
				}
				switch event {
				case "撤销":
					if _, err := a.Revoke(t.Context(), RevokeCommand{Decision: decide(t, a, "2"), Grant: ticket.Grant}); err != nil {
						t.Fatal(err)
					}
				case "停服":
					a.Stop()
				case "超时":
					time.Sleep(21 * time.Second)
				}
				synctest.Wait()
				select {
				case err := <-result:
					if err == nil {
						t.Fatal("中断上传仍然成功")
					}
				default:
					t.Fatal("未中断正在阻塞的读取")
				}
				if len(a.previews) > 0 {
					t.Fatal("中断后残留临时原文")
				}
			})
		})
	}
}

func TestUploadSlots(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	first := uploadTicket(t, a, "1", 1)
	second := uploadTicket(t, a, "2", 1)
	third := uploadTicket(t, a, "3", 2)
	for _, ticket := range []UploadTicket{first, second} {
		if _, err := a.InspectUpload(t.Context(), ticket, strings.NewReader(exported)); err != nil {
			t.Fatal(err)
		}
	}
	body := strings.NewReader(exported)
	if _, err := a.InspectUpload(t.Context(), third, body); !errors.Is(err, ErrUploadBusy) || body.Len() != len(exported) {
		t.Fatal("占满时仍消耗接收许可或读取输入", err)
	}
	// 三次许可中只有前两次已完成接收。查回入口不能由许可数量或签发先后推断。
	check := func(ids ...string) {
		t.Helper()
		status, err := a.Permissions()
		b, marshalErr := json.Marshal(status)
		var view struct {
			// Previews 按许可倒序给出可查回的清单编号。
			Previews []string `json:"previews"`
		}
		if err != nil || marshalErr != nil || json.Unmarshal(b, &view) != nil || !reflect.DeepEqual(view.Previews, ids) || strings.Contains(string(b), "合成甲") {
			t.Fatal("可查回项与当前选择不符，或清单含有标题")
		}
	}
	check(second.Grant, first.Grant)
	if _, err := a.Revoke(t.Context(), RevokeCommand{Decision: decide(t, a, "4"), Grant: first.Grant}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.InspectUpload(t.Context(), third, body); err != nil {
		t.Fatal("未释放容量", err)
	}
	check(third.Grant, second.Grant)
}

func TestReportUnknownBranch(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	input := strings.Replace(exported, `"parent":null`, `"parent":"missing-context"`, 1)
	p, err := a.InspectUpload(t.Context(), uploadTicket(t, a, "1", 3), strings.NewReader(input))
	b, jsonErr := json.Marshal(p)
	if err != nil || jsonErr != nil || len(p.Options) != 1 || !strings.Contains(string(b), `"branch":"unknown"`) || strings.Contains(string(b), "missing-context") || strings.Contains(string(b), "甲的原话") {
		t.Fatal("不能区分待核对路径，或泄露原文和断点标识", err)
	}
}

func TestUploadKeepsPartialChoicesApart(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	raw := strings.Replace(exported, `"children":[]`, `"children":["lost"]`, 1)
	other := strings.Replace(raw, `"current_node":"a"`, `"current_node":null`, 1)
	p, err := a.InspectUpload(t.Context(), uploadTicket(t, a, "1", 1), strings.NewReader("["+raw+","+other+","+raw+"]"))
	if err != nil || len(p.Options) != 2 || p.Duplicates != 1 {
		t.Fatal("分支未知时不同选择被当成同一项", err)
	}
	for _, opt := range p.Options {
		if opt.Branch != "unknown" {
			t.Fatal("缺口被当成可提炼路径")
		}
	}
}
