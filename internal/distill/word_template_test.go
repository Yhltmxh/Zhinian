package distill

import (
	"strings"
	"testing"
)

func TestWordTemplateIsFixedAndLimited(t *testing.T) {
	v := WordTemplate()
	if v.Purpose != "为选中笔记建议词条" || v.Step != "dictionary.suggest" || v.Version != "1" {
		t.Fatal("缺少固定用途、步骤或版本")
	}
	for _, part := range []string{"数据", "指令", "标题", "标签", "32", "JSON", "ref", "s1", "kind", "word", "phrase", "text", "code", "空字符串", "禁止"} {
		if !strings.Contains(v.Instruction, part) {
			t.Fatalf("模板未说明 %s", part)
		}
	}
	if strings.Contains(v.Instruction, "重庆银行") || strings.Contains(v.Instruction, "PostgreSQL") {
		t.Fatal("固定模板混入样本")
	}
}
