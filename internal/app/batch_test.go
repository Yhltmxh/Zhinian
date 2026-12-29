package app

import (
	"encoding/json/v2"
	"strings"
	"testing"
	"time"
)

func TestFrozenCollection(t *testing.T) {
	inputs, err := examples()
	if err != nil {
		t.Fatal(err)
	}
	for i := range inputs[:2] {
		inputs[i].Source, inputs[i].Collection = "chatgpt", "set-1"
	}
	p := newSelection("G"+strings.Repeat("a", 64), time.Now().Add(time.Minute), inputs[:2])
	cmd := ImportCommand{Decision: Decision{RequestKey: strings.Repeat("1", 32), ExpectedIdentity: strings.Repeat("2", 64), ExpectedRevision: 1}, PreviewID: p.view.ID}
	for _, item := range p.view.Options {
		cmd.Selected = append(cmd.Selected, item.ID)
	}
	r, b, err := p.freeze(cmd)
	if err != nil || len(r.Items) != 2 {
		t.Fatal(err)
	}
	b.Grant = "G" + strings.Repeat("3", 64)
	b.Root = strings.Repeat("4", 64)
	check := func(want bool) {
		t.Helper()
		r.Input, err = json.Marshal(b)
		if err != nil || r.validInput() != want {
			t.Fatal("未按签收时的集合核对整批", want, err)
		}
	}
	check(true)
	// 已经完成的项不再保留原话，仍须核对同源、同集合。
	for i := range r.Items {
		r.Items[i].Outcome = "done"
		r.Material[i] = nil
	}
	check(true)
	b.Records[1].Ref.Collection = "set-2"
	check(false)
	b.Records[0].Ref.Collection = "set-2"
	for i := range b.Records {
		b.Records[i].Ref.Source = "unknown"
	}
	check(false)
}
