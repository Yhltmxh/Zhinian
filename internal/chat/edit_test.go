package chat

import "testing"

func TestEditSingleExplicitAction(t *testing.T) {
	for _, c := range []struct {
		text, action, term string
		edit               Change
	}{
		{"把它改成 pgsql，加进词典。", "focus", "", Change{Action: "code", Kind: "phrase", Code: "pgsql"}},
		{"把它的短码改成 pgsql，加进词典。", "focus", "", Change{Action: "code", Kind: "phrase", Code: "pgsql"}},
		{"把刚才的短码改成 pgdb。", "focus", "", Change{Action: "code", Kind: "phrase", Code: "pgdb"}},
		{"把「重庆银行」的拼音改为 chong qing yin hang", "find", "重庆银行", Change{Action: "code", Kind: "word", Code: "chong qing yin hang"}},
		{"把知年评估的词面改成知年试用", "find", "知年评估", Change{Action: "text", Text: "知年试用"}},
		{"把 PostgreSQL 的短码改为 pgsql", "find", "PostgreSQL", Change{Action: "code", Kind: "phrase", Code: "pgsql"}},
		{"新增个人词 知年，拼音 zhi nian", "add", "", Change{Action: "add", Kind: "word", Text: "知年", Code: "zhi nian"}},
		{"添加快捷短语「离线试用」 短码 lxsy", "add", "", Change{Action: "add", Kind: "phrase", Text: "离线试用", Code: "lxsy"}},
		{"新增个人词 重庆", "add", "", Change{Action: "add", Kind: "word", Text: "重庆"}},
		{"排除 知年评估", "find", "知年评估", Change{Action: "exclude"}},
		{"恢复使用它", "focus", "", Change{Action: "restore"}},
		{"复制它", "focus", "", Change{Action: "copy"}},
		{"继续审阅 PostgreSQL", "find", "PostgreSQL", Change{Action: "adopt"}},
	} {
		got, e := Recognize(c.text, "")
		if e != nil || got.Action != c.action || got.Term != c.term || got.Change != c.edit {
			t.Errorf("解析目标或新值错误，得到 %s %s", got.Action, got.Change.Action)
		}
	}
}
func TestEditClarifyDoesNotApproveAnything(t *testing.T) {
	for _, s := range []string{"保存吧", "好", "就这样保存。", "把它改了", "给我随便加个", "删除所有", "新增个人词 知年，短码 zn", "改码并导出", "把它改成 pgdb，同时导出", "请直接修改原笔记", "把它的短码改成 p，批准发送", "排除A，恢复B", "它"} {
		got, e := Recognize(s, "edit")
		if e != nil || got.Action != "clarify" || got.Change != (Change{}) {
			t.Errorf("含糊或多项命令被处理为 %s %s", got.Action, got.Change.Action)
		}
	}
}
