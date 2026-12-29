package policy

import (
	"encoding/json/v2"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

// 用最长修订号及纳秒时间计算撤销的实际编码长度，边界不依赖工作机磁盘大小。
func TestReserveRoomForRevocations(t *testing.T) {
	revoke := LocalCommand{ExpectedIdentity: sample, RequestKey: strings.Repeat("9", 32), Action: Revoke, ExpectedRevision: math.MaxUint64, Grant: "G" + strings.Repeat("8", 64)}
	b, err := json.Marshal(entry{Command: revoke, Hash: revoke.hash(), Time: time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	if len(b)+1 > revokeBytes {
		t.Fatal("预留不足以写入一次完整撤销")
	}
	drop := revoke
	drop.Action = DropRule
	raw, err := json.Marshal(entry{Command: drop, Hash: drop.hash(), Time: time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC)})
	if err != nil || len(raw)+1 > revokeBytes {
		t.Fatal("移除拒绝规则的预留不足", err)
	}
	d := decisions{Entries: []entry{{Command: decision(Store, 0, '1')}, {Command: decision(Read, 1, '2')}}}
	room := local.SnapshotLimit - 2*revokeBytes
	if !d.fits(room) || d.fits(room+1) || d.fits(local.SnapshotLimit-110) {
		t.Fatal("会签收导致日后无法撤销的授权")
	}
	d.Entries = append(d.Entries, entry{Command: revoke})
	if !d.fits(room+len(b)+1) || d.fits(local.SnapshotLimit-revokeBytes+1) {
		t.Fatal("撤销后未给另一许可保留空间")
	}
}
