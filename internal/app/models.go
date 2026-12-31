package app

import (
	"context"
	"errors"
	"github.com/Yhltmxh/Zhinian/internal/model"
)

// ModelChange 只提交本机模型选项，不能携带凭据。
type ModelChange = model.Change

func modelError(err error) error {
	switch {
	case errors.Is(err, model.ErrInvalid):
		return ErrInvalid
	case errors.Is(err, model.ErrConflict):
		return ErrConflict
	case errors.Is(err, model.ErrStorage):
		return ErrStorage
	default:
		return err
	}
}

// ModelSettings 查询本机选项。未配置和无法读取须分别处理。
func (a *App) ModelSettings(ctx context.Context) (model.Settings, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return model.Settings{}, ErrStopped
	}
	if err := ctx.Err(); err != nil {
		return model.Settings{}, err
	}
	v, err := model.Load(a.data)
	if err != nil {
		return model.Settings{}, modelError(err)
	}
	if err := ctx.Err(); err != nil {
		return model.Settings{}, err
	}
	return v, nil
}

// SetModelSettings 与预览复核共用应用锁。保存不授予外发许可，也不创建任务。
func (a *App) SetModelSettings(ctx context.Context, c ModelChange) (model.Settings, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return model.Settings{}, ErrStopped
	}
	if a.imeDemo && c.Profiles.Global.DeepSeek() || a.trial != nil && !c.Profiles.Global.DeepSeek() {
		return model.Settings{}, ErrDenied
	}
	v, err := model.Save(ctx, a.data, c)
	if f := a.inFlight; err == nil && f.cancel != nil && f.recipient.Mode != "" && v.Revision != f.recipient.Revision {
		f.cancel()
	}
	return v, modelError(err)
}
