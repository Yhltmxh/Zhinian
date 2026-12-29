package local

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"net/netip"
	"os"
	"regexp"
	"sync"
)

const contactName = "contact.json"

var instanceKey = regexp.MustCompile(`^[A-Z2-7]{26,128}$`)

type contact struct {
	// Host 只接受实际 IPv4 回环监听地址和非零端口，不接受协议或路径。
	Host string `json:"host"`
	// Key 是当前实例生成的一次性随机值，限当前用户读取，不是页面配对码。
	Key string `json:"key"`
}

func loopback(host string) bool {
	addr, err := netip.ParseAddrPort(host)
	return err == nil && addr.Addr() == netip.AddrFrom4([4]byte{127, 0, 0, 1}) && addr.Port() != 0 && addr.String() == host
}

// 请求和回执分别绑定地址和方向。即使旧端口已被别的进程占用，回显请求也不是有效答复。
func (c contact) proof(action string) string {
	mac := hmac.New(sha256.New, []byte(c.Key))
	mac.Write([]byte(action + "\x00" + c.Host))
	return hex.EncodeToString(mac.Sum(nil))
}

// Instance 持有本进程的联络信息，仅用于重复启动时唤回原窗口。
type Instance struct {
	mu      sync.Mutex
	data    *Data
	dir     *os.Root
	current contact
}

// 从已核过权限的私有运行目录读取。地址、凭据格式或用户保护无法验证时拒绝唤醒。
// 解开的值只留在进程内用于证明身份，不能直接发送或记进诊断。
func readContact(dir *os.Root) (contact, error) {
	b, err := readPrivate(dir, contactName, 1024)
	if err != nil {
		return contact{}, err
	}
	var c contact
	if json.Unmarshal(b, &c, json.RejectUnknownMembers(true)) != nil || !loopback(c.Host) || len(c.Key) > 900 {
		return contact{}, errUnsafe
	}
	c.Key, err = unsealContact(c.Key)
	if err != nil || !instanceKey.MatchString(c.Key) {
		return contact{}, errUnsafe
	}
	return c, nil
}

// 联络目录移出私有区后，旧句柄也不能继续用来读取、轮换或移除文件。
func (i *Instance) read() (contact, error) {
	if err := i.data.verifyBoundary(); err != nil {
		return contact{}, err
	}
	run, err := i.data.private.Lstat("run")
	if err != nil || !sameDirectory(i.dir, run) {
		return contact{}, errUnsafe
	}
	return readContact(i.dir)
}

// 仅在初始化或持有实例锁时轮换。先替换磁盘数据再切换内存凭据，失败不能确认唤醒。
func (i *Instance) rotate() error {
	c := contact{Host: i.current.Host, Key: rand.Text()}
	stored := c
	var err error
	stored.Key, err = sealContact(c.Key)
	if err != nil {
		return err
	}
	b, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	if err = replacePrivate(i.dir, contactName, b); err != nil {
		return err
	}
	i.current = c
	return nil
}

// Announce 在取得目录锁和监听地址后调用一次。原进程异常退出遗留的凭据不再有效。
// 必须在释放数据根前 Close，不允许将联络信息纳入备份。
func (d *Data) Announce(host string) (*Instance, error) {
	if !loopback(host) {
		return nil, errUnsafe
	}
	dir, err := d.area("run", true)
	if err != nil {
		return nil, err
	}
	if _, err := readContact(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, errors.Join(err, dir.Close())
	}
	i := &Instance{data: d, dir: dir, current: contact{Host: host}}
	if err := i.rotate(); err != nil {
		return nil, errors.Join(err, dir.Close())
	}
	return i, nil
}

// Accept 校验一次性唤醒请求并先轮换凭据。失败不可打开浏览器，成功回执也不能用于登录。
// 返回的 manual 为真时只在原窗口更新短码。为假时仍应遵守原进程的禁用设置。
func (i *Instance) Accept(proof string) (receipt string, manual bool, err error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	manual = hmac.Equal([]byte(proof), []byte(i.current.proof("manual")))
	if i.dir == nil || !manual && !hmac.Equal([]byte(proof), []byte(i.current.proof("open"))) {
		return "", false, errUnsafe
	}
	seen, err := i.read()
	if err != nil || seen != i.current {
		return "", false, errUnsafe
	}
	receipt = seen.proof("accepted")
	if err := i.rotate(); err != nil {
		return "", false, err
	}
	return receipt, manual, nil
}

// Close 使所有唤醒请求失效并只清理本进程的联络文件。
func (i *Instance) Close() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.dir == nil {
		return nil
	}
	c, err := i.read()
	if err == nil && c == i.current {
		err = i.dir.Remove(contactName)
	} else {
		err = errUnsafe
	}
	err = errors.Join(err, i.dir.Close())
	i.dir = nil
	i.current = contact{}
	return err
}

// Activation 仅供未能取得目录锁的启动器读取。返回回环地址、一次性请求及预期回执。
// 请求只交给该地址，收到匹配回执才确认原实例已响应，不能把任何凭据写入日志。
// manual 为真时，唤醒证明只允许更新配对码。
func Activation(path string, manual bool) (host, proof, receipt string, err error) {
	dir, err := absoluteRoot(path)
	if err != nil {
		return "", "", "", errUnsafe
	}
	resolved, err := resolveDir(dir)
	if err != nil {
		return "", "", "", err
	}
	root, err := os.OpenRoot(resolved)
	if err != nil {
		return "", "", "", err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	if !activeDataRoot(root) {
		return "", "", "", ErrLibrary
	}
	private, err := openPrivate(root, false)
	if err != nil {
		return "", "", "", err
	}
	defer func() { err = errors.Join(err, private.Close()) }()
	run, err := childDir(private, "run", false)
	if err != nil {
		return "", "", "", err
	}
	defer func() { err = errors.Join(err, run.Close()) }()
	c, err := readContact(run)
	if err != nil {
		return "", "", "", err
	}
	action := "open"
	if manual {
		action = "manual"
	}
	return c.Host, c.proof(action), c.proof("accepted"), nil
}
