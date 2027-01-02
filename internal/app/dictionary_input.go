package app

import "context"

// AllowEditInput 只在同一主体和会话下临时接收一条明确的待办命令，保存另核当前授权。
func (a *App) AllowEditInput(ctx context.Context, c DictionaryAccess) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.canChat(); err != nil {
		return "", err
	}
	s, e := a.policy.Status()
	if e != nil {
		return "", permissionError(e)
	}
	if !s.ChatIn(c.Session, a.mode()) {
		return "", ErrDenied
	}
	id, err := a.policy.AllowEditInput(ctx, c.Head, c.Session)
	return id, permissionError(err)
}

// ReceiveDictionaryEdit 读取前消费对应许可，读取时不占用业务锁。迟到授权不允许继续接收。
func (a *App) ReceiveDictionaryEdit(ctx context.Context, id, intake string, read func() (EditCommand, error)) (EditRef, error) {
	a.mu.Lock()
	err := a.canChat()
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = permissionError(a.policy.CheckEditInput(id, intake, true))
	}
	a.mu.Unlock()
	if err != nil {
		return EditRef{}, err
	}
	c, err := read()
	if err != nil {
		return EditRef{}, err
	}
	if c.Session != id {
		return EditRef{}, ErrDenied
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err = a.policy.CheckEditInput(id, intake, false); err != nil {
		return EditRef{}, permissionError(err)
	}
	return a.changeDictionary(ctx, c)
}
