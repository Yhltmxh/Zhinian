package policy

import (
	"errors"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

// ErrCapacity 拒绝会占用撤销保留空间的新决定。已有授权仍可撤销，不能重置权限表。
var ErrCapacity = errors.New("本地授权记录已接近上限，新授权未生效，已有授权仍可撤销")

// 包括完整撤销命令、最长修订和时间、摘要及分隔符。变更记录格式时必须同步核对上界。
const revokeBytes = 512

func (d decisions) fits(size int) bool {
	active := 0
	for _, e := range d.Entries {
		if e.Command.Action.ends() {
			active--
		} else if e.Command.Action != Classify {
			active++
			if e.Command.Simulation != nil && e.Command.Simulation.Stage {
				active++
			}
		}
	}
	return active >= 0 && size <= local.SnapshotLimit-active*revokeBytes
}
