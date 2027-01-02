package app

import (
	"bytes"
	"testing"
)

// 在 Windows 临时目录以表单入口保存合成 Key，彻底关闭数据根后再核对和试调。
func TestServiceProbeWindowsReopen(t *testing.T) {
	const synthetic = "ZHINIAN-OFFLINE-3C.service-probe-test"
	ctx, root := t.Context(), t.TempDir()
	a, count := liveApp(t, root, "OK", []string{ServiceProbeQuestion})
	var review string
	func() {
		defer closeApp(t, a)
		defer a.Stop()
		if _, err := a.SetModelSettings(ctx, deepChange()); err != nil {
			t.Fatal(err)
		}
		v, err := a.EnterModelKey(ctx, KeyChange{Live: true, Revision: 1, Slot: "global", Action: "protect"}, synthetic)
		if err != nil || v.Keys.Global.State != "protected" {
			t.Fatal("表单未能保护测试凭据", err)
		}
		for area, id := range map[string]string{"settings": "models", "secrets": "api-global"} {
			s, err := a.data.ReadSnapshot(area, id)
			if err != nil || bytes.Contains(s.Body, []byte(synthetic)) {
				t.Fatal("测试设置丢失或出现明文")
			}
		}
		check, err := a.PreviewServiceProbe(ctx)
		if err != nil {
			t.Fatal(err)
		}
		review = check.Review
		count(0)
	}()
	b := NewDeepSeek(openApp(t, root).data, a.service)
	defer closeApp(t, b)
	defer b.Stop()
	got, err := b.RunServiceProbe(ctx, review)
	if err != nil || !got.Matched {
		t.Fatal("重开后未能复用表单保护的凭据", err)
	}
	count(1)
}
