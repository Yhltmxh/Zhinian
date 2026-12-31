package policy

import "context"

// BeginScan 为已锁定的库建立一次可中止的本机只读检查。许可必须与本次实际挂载一致。
// 修订改变会中止上下文。清单和正文交付前仍需 Acquire，不能把上下文当作新操作的许可。
// 调用方退出时释放扫描，释放前须先交回最后一次 Acquire 的短锁。
func (p *Policy) BeginScan(ctx context.Context, want Access) (context.Context, func(), error) {
	if want.Action != Read || want.Source != "markdown" || want.Grant == "" {
		return nil, nil, ErrDenied
	}
	unlock, err := p.Acquire(ctx, want)
	if err != nil {
		return nil, nil, err
	}
	defer unlock()
	return p.watch(ctx)
}

// 调用方已持有本次决定的短锁。撤销先取消全部慢操作，再尝试提交新修订。
func (p *Policy) watch(ctx context.Context) (context.Context, func(), error) {
	if p.scans == nil {
		p.scans = make(map[context.Context]context.CancelFunc)
	}
	scan, cancel := context.WithCancel(ctx)
	p.scans[scan] = cancel
	return scan, func() {
		cancel()
		p.mu.Lock()
		delete(p.scans, scan)
		p.mu.Unlock()
	}, nil
}

// AcquireReads 在同一修订下复核一组具名读权。只用于已完成读取和解析后的短交接。
// 调用方在移交或放弃时立即释放，不得持锁再调用其他策略入口。
func (p *Policy) AcquireReads(ctx context.Context, h Head, wants []Access) (func(), error) {
	p.mu.Lock()
	if err := ctx.Err(); err != nil {
		p.mu.Unlock()
		return nil, err
	}
	d, err := p.load()
	if err != nil {
		p.mu.Unlock()
		return nil, err
	}
	status := p.status(d)
	if status.Head != h || len(wants) == 0 {
		p.mu.Unlock()
		return nil, ErrDenied
	}
	for _, w := range wants {
		if w.Action != Read || w.Grant == "" || w.Record == "" || status.ReadGrant(w.Source, w.Collection, w.Record) != w.Grant {
			p.mu.Unlock()
			return nil, ErrDenied
		}
	}
	return p.mu.Unlock, nil
}
