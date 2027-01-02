package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestIMETableOccupied(t *testing.T) {
	target, dir := imePairTarget(t)
	p := stageExample(t, target, IMESpace{}, "E"+strings.Repeat("f", 64))
	stage := filepath.Join(dir, p.temporary())
	name, err := windows.UTF16PtrFromString(filepath.Join(stage, "zhinian_phrase.txt"))
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	err = target.PublishIME(t.Context(), IMESpace{}, p)
	if windows.CloseHandle(h) != nil || err == nil {
		t.Fatal("占用时发布或未释放")
	}
	assertPair(t, stage)
	if _, err := os.Lstat(filepath.Join(dir, p.Operation)); !os.IsNotExist(err) {
		t.Fatal("受阻后仍留下成品")
	}
}

// 直接进入系统交接，利用最后一次取消查询模拟另一方在关闭文件后、改名前动作。
type imeMoveProbe struct {
	context.Context
	probe func() error
}

func (c imeMoveProbe) Err() error { return c.probe() }

func TestIMEHandoffWindows(t *testing.T) {
	for _, race := range []string{"发布", "取消", "同名抢建", "外层新增", "手动收紧"} {
		t.Run(race, func(t *testing.T) {
			dest, root := imePairTarget(t)
			acl := directoryACL(t, root).String()
			ctx := t.Context()
			p := stageExample(t, dest, IMESpace{}, "E"+strings.Repeat("b", 64))
			stage := filepath.Join(root, p.temporary())
			final := filepath.Join(root, p.Operation)
			path := func(name string) string { return filepath.Join(stage, name) }
			pair, err := dest.lockStage(ctx, IMESpace{}, p, publishIME)
			if err != nil {
				t.Fatal(err)
			}
			defer pair.close()
			if err = pair.dir.Close(); err != nil {
				t.Fatal(err)
			}
			pair.dir = nil
			var manual string
			ran := false
			atMove := imeMoveProbe{ctx, func() error {
				if ran {
					return nil
				}
				ran = true
				if pair.dict != nil || pair.table != nil {
					t.Fatal("没有覆盖句柄释放窗口")
				}
				if os.WriteFile(path("第三份"), []byte("人工"), 0600) == nil || os.WriteFile(path(imeDictionary), []byte("改写"), 0600) == nil || os.Rename(path(imeTable), path("移走")) == nil {
					t.Fatal("交接中可以加入、改写或移走条目")
				}
				switch race {
				case "手动收紧":
					saved := directoryACL(t, path(imeDictionary))
					applyOwnRead(t, path(imeDictionary))
					manual = directoryACL(t, path(imeDictionary)).String()
					t.Cleanup(func() {
						// 若回归错误导致已经改名，成品目录仍属于本用例。
						file := path(imeDictionary)
						if _, err := os.Lstat(file); err != nil {
							file = filepath.Join(final, imeDictionary)
						}
						acl, _, e := saved.DACL()
						if e == nil {
							e = windows.SetNamedSecurityInfo(file, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
						}
						if e != nil {
							t.Error(e)
						}
					})
				case "取消":
					return context.Canceled
				case "同名抢建":
					if err := os.Mkdir(final, 0700); err != nil {
						t.Fatal(err)
					}
				case "外层新增":
					if err := os.WriteFile(filepath.Join(root, "其他"), []byte("不动"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				return nil
			}}
			err = dest.finishIMEDirectory(atMove, IMESpace{}, p, pair, publishIME)
			if !ran || directoryACL(t, root).String() != acl {
				t.Fatal("未覆盖交接或改动了外层权限")
			}
			if race == "发布" {
				if err != nil {
					t.Fatal(err)
				}
				assertPair(t, final)
			} else {
				if err == nil || race == "取消" && !errors.Is(err, context.Canceled) {
					t.Fatal("迟到的取消或竞争没有拦住发布", err)
				}
				assertPair(t, stage)
				if manual != "" && directoryACL(t, path(imeDictionary)).String() != manual {
					t.Fatal("改回了人工收紧的权限")
				}
				if race == "同名抢建" {
					if list, err := os.ReadDir(final); err != nil || len(list) != 0 {
						t.Fatal("同名空目录已被替换")
					}
				}
			}
		})
	}
}

func applyOwnRead(t *testing.T, path string) {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FR;;;" + user.User.Sid.String() + ")")
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := sd.DACL()
	if err == nil {
		err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestIMEManualRights(t *testing.T) {
	dest, root := imePairTarget(t)
	ctx := t.Context()
	p := stageExample(t, dest, IMESpace{}, "E"+strings.Repeat("e", 64))
	path := filepath.Join(root, p.temporary(), imeDictionary)
	applyOwnRead(t, path)
	acl := directoryACL(t, path).String()
	err := dest.PublishIME(ctx, IMESpace{}, p)
	if err == nil {
		t.Fatal("已有人改过权限，仍发布或改变文件")
	}
	if directoryACL(t, path).String() != acl {
		t.Fatal("复核时改动了人工权限")
	}
}

func TestIMEExtraStreamsWindows(t *testing.T) {
	for _, location := range []string{"目录", "词典", "短语"} {
		for _, action := range []string{"发布", "取消", "成品"} {
			t.Run(location+"-"+action, func(t *testing.T) {
				target, root := imePairTarget(t)
				ctx := t.Context()
				p := stageExample(t, target, IMESpace{}, "E"+strings.Repeat("c", 64))
				path := filepath.Join(root, p.temporary())
				if action == "成品" {
					if err := target.PublishIME(ctx, IMESpace{}, p); err != nil {
						t.Fatal(err)
					}
					path = filepath.Join(root, p.Operation)
				}
				if location == "词典" {
					path = filepath.Join(path, imeDictionary)
				} else if location == "短语" {
					path = filepath.Join(path, imeTable)
				}
				stream := path + ":extra"
				if err := os.WriteFile(stream, []byte("人工"), 0600); err != nil {
					t.Fatal("未能创建合成具名数据流", err)
				}
				var err error
				switch action {
				case "发布":
					err = target.PublishIME(ctx, IMESpace{}, p)
				case "取消":
					err = target.DiscardIME(ctx, IMESpace{}, p)
				default:
					err = target.VerifyIME(ctx, p)
				}
				if err == nil {
					t.Fatal("放行了带额外数据流的版本")
				}
				if b, err := os.ReadFile(stream); err != nil || string(b) != "人工" {
					t.Fatal("未保留人工内容", err)
				}
			})
		}
	}
}

func TestIMEDiscardSealedWindows(t *testing.T) {
	dest, root := imePairTarget(t)
	ctx := t.Context()
	p := stageExample(t, dest, IMESpace{}, "E"+strings.Repeat("6", 64))
	stage := filepath.Join(root, p.temporary())
	pair, err := dest.lockStage(ctx, IMESpace{}, p, discardIME)
	if err != nil {
		t.Fatal(err)
	}
	defer pair.close()
	if err = pair.dir.Close(); err != nil {
		t.Fatal(err)
	}
	pair.dir = nil
	changed := false
	probe := imeMoveProbe{ctx, func() error {
		if !changed {
			changed = true
			applyOwnRead(t, filepath.Join(stage, imeTable))
		}
		return nil
	}}
	err = dest.finishIMEDirectory(probe, IMESpace{}, p, pair, discardIME)
	if err == nil || !changed {
		t.Fatal("未覆盖封存后人工收紧第二份权限")
	}
	if err = pair.close(); err != nil {
		t.Fatal(err)
	}
	assertPair(t, stage)
}

func TestIMETamperOldDuringRename(t *testing.T) {
	dest, root := imePairTarget(t)
	ctx := t.Context()
	p := stageExample(t, dest, IMESpace{}, "E"+strings.Repeat("7", 64))
	if err := dest.PublishIME(ctx, IMESpace{}, p); err != nil {
		t.Fatal(err)
	}
	space := IMESpace{History: []IMESite{dest.Site()}, Outputs: []IMEFolder{p.IMEFolder}, Required: []IMEStamp{p}}
	q := stageExample(t, dest, space, "E"+strings.Repeat("8", 64))
	pair, err := dest.lockStage(ctx, space, q, publishIME)
	if err != nil {
		t.Fatal(err)
	}
	defer pair.close()
	if err = pair.dir.Close(); err != nil {
		t.Fatal(err)
	}
	pair.dir = nil
	release, err := dest.holdReceipts(ctx, space)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	changed := false
	probe := imeMoveProbe{ctx, func() error {
		if !changed {
			changed = true
			old := filepath.Join(root, p.Operation)
			if os.WriteFile(filepath.Join(old, imeDictionary), []byte("改"), 0600) == nil {
				t.Fatal("允许改写上次原件")
			}
			if err := os.WriteFile(filepath.Join(old, "人工"), []byte("不动"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	}}
	err = dest.finishIMEDirectory(probe, space, q, pair, publishIME)
	if err == nil || !changed {
		t.Fatal("混入旧版后仍允许发布")
	}
	assertPair(t, filepath.Join(root, q.temporary()))
}
