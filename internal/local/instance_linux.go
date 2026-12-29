package local

// Linux 仅作本机开发。一次性唤醒凭据依靠已核对的 0700/0600 隔离，不能复用作模型密钥保护。
func sealContact(key string) (string, error)   { return key, nil }
func unsealContact(key string) (string, error) { return key, nil }
