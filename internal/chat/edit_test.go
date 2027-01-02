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

// 直接在本机提出改码与收到建议后核对同一句话，都只能把唯一新值交给本机引用。
func TestEditRelativeCode(t *testing.T) {
	for _, text := range []string{
		"麻烦把刚查到的那条短码换成 pgdb",
		"刚那条的简码我想换一个，就用 pgdb 吧",
		"请帮我将刚刚找到的那一条的简码调整为「pgdb」，谢谢！",
		"劳驾，给刚才选中的这个词条换一下简码，就用 pgdb。",
		"把刚才找到的这条的短码改成 pgdb 吧",
		"短码改成 pgdb",
	} {
		for _, mode := range []string{"", "edit"} {
			got, err := Recognize(text, mode)
			if err != nil || got != (Operation{Action: "focus", Change: Change{Action: "code", Kind: "phrase", Code: "pgdb"}}) {
				t.Errorf("改码未保留唯一新值，得到 %s %s", got.Action, got.Change.Action)
			}
		}
		if got, err := Recognize(text, "query"); err != nil || got.Change != (Change{}) || got.Action == "focus" {
			t.Fatal("按字面查找不能变成改码", err)
		}
	}
	for _, text := range []string{
		"不要把刚查到的那条短码换成 pgdb", "短码改成 pgdb 或 pgdc", "把它的简码改成 pgdb 还是 pgdc",
		"麻烦把刚查到的那条短码换成 pgdb，再保存", "把它的短码改成 pgdb 然后导出",
		"把它的短码改成 znpg 换成 pgdb", "短码如果想改就用 pgdb", "把刚才的短码改成 “pgdb",
	} {
		if got, err := Recognize(text, ""); err != nil || got != (Operation{Action: "clarify"}) {
			t.Errorf("否定、新旧不明或多个值未澄清，得到 %s %s", got.Action, got.Change.Action)
		}
	}
	for _, term := range []string{"希望", "它们", "刚查到的那条线路", "小猫"} {
		got, err := Recognize("把"+term+"的短码换成 pgdb", "")
		if err != nil || got.Action != "find" || got.Term != term || got.Change.Code != "pgdb" {
			t.Error("不能把点名词条当成上一条")
		}
	}
}

// “加进词典”只说明本机拟改的用途，不能把前面的指代当成词面，也不能当作保存确认。
func TestEditRelativeCodeWithDictionarySuffix(t *testing.T) {
	for _, text := range []string{
		"把刚查到的那条的短码换成 pgdb，加进词典。",
		"麻烦把刚查到的那条短码换成 pgdb，加入词典",
		"把刚才找到的那一条 的简码改为「pgdb」, 加进词典",
		"请把这条建议的简码设为 pgdb",
		"帮我把上面那条的短码调整为 pgdb",
	} {
		for _, mode := range []string{"", "edit"} {
			op, err := Recognize(text, mode)
			if err != nil || op != (Operation{Action: "focus", Change: Change{Action: "code", Kind: "phrase", Code: "pgdb"}}) {
				t.Errorf("本机改码未指向已选条目，得到 %s", op.Action)
			}
		}
		if op, err := Recognize(text, "query"); err != nil || op.Change != (Change{}) {
			t.Fatal("字面查词不能成为改码", err)
		}
	}
	for _, text := range []string{
		"不要把刚查到的那条短码换成 pgdb，加进词典",
		"把它的短码换成 pgdb 或 abcd，加进词典",
		"把刚查到的那条短码换成 pgdb，加进词典，再导出",
		"把这条建议的短码换成 pgdb，然后保存",
	} {
		if op, err := Recognize(text, ""); err != nil || op != (Operation{Action: "clarify"}) {
			t.Errorf("含糊或多项命令未澄清，得到 %s", op.Action)
		}
	}
	if op, err := Recognize("把「上面那条」的短码改成 pgdb，加进词典", ""); err != nil || op.Action != "find" || op.Term != "上面那条" {
		t.Fatal("引号里的词面不能当成指代", err)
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
