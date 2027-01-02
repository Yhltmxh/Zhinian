package chat

import (
	"fmt"
	"testing"
)

func TestDictionaryShortCodeHelp(t *testing.T) {
	for _, text := range []string{"短码是什么意思？", "短码怎么用", "短码是什么"} {
		if op, err := Maintenance(text); err != nil || op.Action != "clarify" {
			t.Errorf("把短码用法当成具体查词 %q: %v %v", text, op, err)
		}
	}
}

func TestDictionaryToolGrounding(t *testing.T) {
	for _, tt := range []struct{ q, n, args, want string }{
		{"查一下“收到，稍后回复。”", "query", `{"action":"find","term":"收到，稍后回复。"}`, "find"},
		{"我想知道这里有没有「知年」这条记录？", "query", `{"action":"find","term":"知年"}`, "find"},
		{"我想找「知年」和「知年测试」", "query", `{"action":"find","term":"知年"}`, ""},
		{"把它的词面改成“好的，收到。”", "update", `{"action":"change_text","target":"current","text":"好的，收到。"}`, "focus"},
		{"把它的词面改成“好的，收到。”", "update", `{"action":"change_text","target":"current","text":"收到。"}`, ""},
		{"顺便把 goroutine 加到我的词典里", "update", `{"action":"add","kind":"phrase","text":"goroutine"}`, "add"},
		{"顺便把 goroutine 加到我的词典里", "update", `{"action":"add","kind":"phrase","text":"goroutine","code":"go"}`, ""},
		{"把刚才那个词加到我的词典里", "update", `{"action":"add","kind":"phrase","text":"goroutine"}`, ""},
		{"我平时打字经常用到「知年」，帮忙收进个人词库，读作 zhi nian", "update", `{"action":"add","kind":"word","text":"知年","code":"zhi nian"}`, "add"},
		{"这条快捷短语以后用 hf 就好", "update", `{"action":"change_code","target":"current","code":"hf"}`, "focus"},
		{"我的词典里收了多少个词？", "query", `{"action":"summary"}`, "summary"},
		{"我们继续讲 Go 的接口吧", "query", `{"action":"summary"}`, ""},
		{"以前加过「知年」这个词吗？", "query", `{"action":"find","term":"知年"}`, "find"},
		{"帮我查看我的词典", "query", `{"action":"summary"}`, "summary"},
		{"现在我的个人词典里有多少个词？", "query", `{"action":"summary"}`, "summary"},
		{"看看我的词典里都有哪些词条", "query", `{"action":"entries"}`, "entries"},
		{"我的词库里面有「知年」吗？", "query", `{"action":"find","term":"知年"}`, "find"},
		{"帮我查一下知年在不在词典里", "query", `{"action":"find","term":"知年"}`, "find"},
		{"把「代码」加进词典", "update", `{"action":"add","kind":"word","text":"代码"}`, "add"},
		{"帮我在词典里添加一个新词「云原生」", "update", `{"action":"add","kind":"word","text":"云原生"}`, "add"},
		{"新增词条“别名”，拼音 bie ming", "update", `{"action":"add","kind":"word","text":"别名","code":"bie ming"}`, "add"},
		{"给我的词库加一条「不用客气」，短码 byk", "update", `{"action":"add","kind":"phrase","text":"不用客气","code":"byk"}`, "add"},
		{"查一下「不用客气」", "query", `{"action":"find","term":"不用客气"}`, "find"},
		{"不要把「代码」加进词典", "update", `{"action":"add","kind":"word","text":"代码"}`, ""},
		{"她说「查词典」", "query", `{"action":"summary"}`, ""},
		{"「查词典」", "query", `{"action":"find","term":"查词典"}`, ""},
		{"给我的词库加一条「不用客气」，短码 byk", "update", `{"action":"add","kind":"phrase","text":"不用客气","code":"by"}`, ""},
		{"不要新增词条“别名”，拼音 bie ming", "update", `{"action":"add","kind":"word","text":"别名","code":"bie ming"}`, ""},
		{"新增词条“别名”和“代码”", "update", `{"action":"add","kind":"word","text":"别名"}`, ""},
		{"给我的词库加一条「不用客气」，短码 byk", "update", `{"action":"add","kind":"phrase","text":"客气","code":"byk"}`, ""},
		{"我想把「知年」加入词典", "update", `{"action":"add","kind":"word","text":"知年"}`, "add"},
		{"把词典里的「知年」改成「知年助手」", "update", `{"action":"change_text","target":"知年","text":"知年助手"}`, "find"},
		{"把词典里的「知年」改成「知年助手」", "update", `{"action":"change_text","target":"知年","text":"助手"}`, ""},
		{"这个词典里都有啥词条", "query", `{"action":"entries"}`, "entries"},
		{"说说怎么实现一个词典", "query", `{"action":"entries"}`, ""},
		{"我的词库里有「知年」和「知晓」吗", "query", `{"action":"find","term":"知年"}`, ""},
		{"我的词典里有没有「知年」这个词？", "query", `{"action":"find","term":"知年"}`, "find"},
		{"有没有「重庆银行」这个词？", "query", `{"action":"find","term":"重庆银行"}`, "find"},
		{"请查一下词典里的知年", "query", `{"action":"find","term":"知年"}`, "find"},
		{"我的词典里有没有知年？", "query", `{"action":"find","term":"知年"}`, "find"},
		{"帮忙查查个人词库里的重码", "query", `{"action":"conflicts"}`, "conflicts"},
		{"比较第 1 版和第 3 版词表", "query", `{"action":"compare","from":"1","to":"3"}`, "compare"},
		{"帮我把‘知年’添加到词库，拼音是 zhi nian", "update", `{"action":"add","kind":"word","text":"知年","code":"zhi nian"}`, "add"},
		{"能帮我把「知年」加进词库吗？", "update", `{"action":"add","kind":"word","text":"知年"}`, "add"},
		{"把它加到我的词库，短码 ta", "update", `{"action":"add","kind":"phrase","text":"它","code":"ta"}`, ""},
		{"把「知年」加入我的词典", "update", `{"action":"add","kind":"word","text":"知年"}`, "add"},
		{"从词典里排除 zncs", "update", `{"action":"exclude","target":"zncs"}`, "find"},
		{"帮我把「知年」从我的词库里删掉", "update", `{"action":"exclude","target":"知年"}`, "find"},
		{"在词典里恢复“知年”", "update", `{"action":"restore","target":"知年"}`, "find"},
		{"帮我把「知年」从我的词库里删掉", "update", `{"action":"exclude","target":"知"}`, ""},
		{"把「知年」和「别的」加到词典", "update", `{"action":"add","kind":"word","text":"知年"}`, ""},
		{"把「知年」加到词典，拼音是 zhi nian", "update", `{"action":"add","kind":"word","text":"知年","code":"zhi"}`, ""},
		{"不要从词典里排除 zncs", "update", `{"action":"exclude","target":"zncs"}`, ""},
		{"查短码 zncs", "query", `{"action":"find","term":"zncs"}`, "find"},
		{"太长了，以后敲 sh 就出这句吧", "update", `{"action":"change_code","target":"current","code":"sh"}`, "focus"},
		{"输入 hf 的时候帮我打出这句话", "update", `{"action":"change_code","target":"current","code":"hf"}`, "focus"},
		{"把『知年』加进词典，拼音 zhi nian", "update", `{"action":"add","kind":"word","text":"知年","code":"zhi nian"}`, "add"},
		{"排除它", "update", `{"action":"exclude","target":"current"}`, "focus"},
		{"哪个都行", "update", `{"action":"exclude","target":"current"}`, ""},
		{"不要把它改成 sh", "update", `{"action":"change_code","target":"current","code":"sh"}`, ""},
		{"把它改成 sh 或 hf", "update", `{"action":"change_code","target":"current","code":"sh"}`, ""},
		{"他说“把它改成 sh”", "update", `{"action":"change_code","target":"current","code":"sh"}`, ""},
		{"把它改成 sh", "update", `{"action":"change_code","target":"current","code":"s"}`, ""},
		{"把它改成 sh", "update", `{"action":"change_code","target":"current","code":"sh","confirm":true}`, ""},
		{"查 abc", "query", `{"action":"find","term":"bc"}`, ""},
		{"查 abc", "query", `{"action":"find","term":"abc","path":null}`, ""},
		{"查 abc", "query", `{"action":"find","term":"abc","term":"abc"}`, ""},
		{"查 abc", "update", `{"action":"find","term":"abc"}`, ""},
		{"查 abc", "export", `{"action":"find","term":"abc"}`, ""},
	} {
		raw := fmt.Sprintf(`{"name":"dictionary_%s","arguments":%q}`, tt.n, tt.args)
		op, err := VerifyTool(tt.q, raw)
		if (err != nil) != (tt.want == "") || op.Action != tt.want {
			t.Errorf("未按原句核对 %q %s: %v %v", tt.q, tt.args, op, err)
		}
	}
}

func TestDictionaryAddUsesAvailableInputMethod(t *testing.T) {
	for _, tt := range []struct{ question, kind, text string }{
		{"顺便把 goroutine 加到我的词典里。", "phrase", "goroutine"},
		{"把 Go 语言加入词库", "phrase", "Go 语言"},
		{"请把“知年”加到个人词典", "word", "知年"},
		{"把刚才那个词加到我的词典里", "", ""},
		{"把它加进词典", "", ""},
		{"把「小明」和「知年」加到词典", "", ""},
		{"把它加到我的词库，短码 ta", "", ""},
	} {
		op, err := Maintenance(tt.question)
		if err != nil || op.Change.Kind != tt.kind || op.Change.Text != tt.text || tt.kind == "" && op.Action != "clarify" {
			t.Errorf("错误的输入类型或猜测了词面 %q: %v %v", tt.question, op, err)
		}
	}
}
