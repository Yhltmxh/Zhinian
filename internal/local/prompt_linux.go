package local

import "context"

// PromptKey 在没有 Windows 本机窗口的环境中暂停录入。不从终端、浏览器或环境变量取值。
func PromptKey(context.Context, string) (KeyInput, error) { return KeyInput{}, ErrProtection }

// PromptServiceKey 仅 Windows 提供正式窗口，其他平台不接受替代录入途径。
func PromptServiceKey(context.Context, string) (KeyInput, error) { return KeyInput{}, ErrProtection }
