// Package archive 保存获准的对话证据与资料库阅读版，维护两者的版本和定位关系。
package archive

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ErrInvalid 表示单条会话身份、内容或定位不完整，不应影响同批其他记录。
var ErrInvalid = errors.New("会话身份、消息或位置无法核实")

// Input 是来源解析后的一条会话。调用者须在处理期间保持内容不变。
type Input struct {
	// Source 为已支持的数据源标识。
	Source string `json:"source"`
	// Collection 是来源下稳定的本地集合标识。
	Collection string `json:"collection"`
	// Key 为来源可核实的会话键。仅 ChatGPT 缺键快照可为空，此时只复用完全相同的版本。
	Key string `json:"key"`
	// Location 保留此次输入的局部位置，不参加身份判断。
	Location string `json:"location"`
	// Title 是当时的标题，不能用来生成文件路径。
	Title string `json:"title"`
	// Created 是能从导出确认的会话开始时间，不能用最近导出时间代替。
	Created string `json:"created,omitzero"`
	// ProjectKey 与名称同时可核实时才有值，属于本次来源和集合。
	ProjectKey string `json:"projectKey,omitzero"`
	// ProjectName 只供显示，不作为项目身份。
	ProjectName string `json:"projectName,omitzero"`
	// Branch 仅在存在分叉或缺口时设置。完整单路径沿用初版编码和指纹。
	Branch *Branch `json:"branch,omitzero"`
	// Messages 中父消息排在子消息前面。相邻的两项未必属于同一路径。
	Messages []Message `json:"messages"`
}

// Message 保存可定位到原话的最小证据。未知时间不补导入时间。
type Message struct {
	// Key 是上游消息标识。
	Key string `json:"key"`
	// Parent 指向本会话的父消息，起点为空。
	Parent string `json:"parent"`
	// Position 是本次会话内从 1 计数的局部位置。
	Position int `json:"position"`
	// Role 保留可判明的发言方，不明确时为 unknown。
	Role string `json:"role"`
	// Text 按原样保留代码缩进、前后空白和换行。
	Text string `json:"text"`
	// At 有值时使用包含时区的 RFC 3339，缺失时为空。
	At string `json:"at"`
}

// Ref 只定位特定集合内的一次对话内容，不赋予读取许可。
type Ref struct {
	// Source 参与授权核实，禁止在数据源之间合并。
	Source string `json:"source"`
	// Collection 用于区分同一来源的多组数据。
	Collection string `json:"collection"`
	// ID 是持久会话标识，和标题、输入位置无关。
	ID string `json:"id"`
	// Version 是有序消息、角色与元数据的确定性指纹。
	Version string `json:"version"`
}

// Scope 将会话和版本同时绑定到许可。即使知道另一个会话 ID 也不能用相同版本参数读取。
func (r Ref) Scope() string {
	if len(r.ID) != 65 || !strings.HasPrefix(r.ID, "C") || len(r.Version) != 64 {
		return ""
	}
	if _, err := hex.DecodeString(r.ID[1:] + r.Version); err != nil {
		return ""
	}
	return fingerprint([]byte(r.ID + r.Version))
}

// StoreScope 将本次签收的局部位置一起冻结。位置变化不影响原样判重，但需要匹配新的保存决定。
func (r Ref) StoreScope(location string) string {
	record := r.Scope()
	if record == "" || !label(location) {
		return ""
	}
	return fingerprint([]byte(record + "\x00" + location))
}

// time.Parse 可接受一位小时、逗号小数或越界的时区偏移。输入仅允许纳秒精度的明确时区。
var timestamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)

// ChatGPTCollection 将用户为一个账号选定的本机编号转换为稳定集合，不依赖导出文件名。
func ChatGPTCollection(number int) (string, error) {
	collection := "set-" + strconv.Itoa(number)
	if !policy.KnownSource("chatgpt", collection) {
		return "", ErrInvalid
	}
	return collection, nil
}

func optionalTime(s string) bool {
	if s == "" {
		return true
	}
	_, err := time.Parse(time.RFC3339Nano, s)
	return err == nil && timestamp.MatchString(s)
}

const maxEvidence = 2 << 20

// MaxMessages 限制单一会话版本中的消息总数，也是版本内可引用位置的上限。
const MaxMessages = 4096

// Identify 分开计算会话身份和版本。只检验输入，不读取磁盘或决定权限。
func Identify(in Input) (Ref, error) {
	ref, _, err := Measure(in)
	return ref, err
}

// Measure 在核实原文版本的同时返回带批次位置的实际 JSON 字节数，供接收时累计限额。
func Measure(in Input) (Ref, int, error) {
	snapshot := in.Source == "chatgpt" && in.Key == ""
	if !policy.KnownSource(in.Source, in.Collection) || !snapshot && !label(in.Key) || !label(in.Location) || !label(in.Title) ||
		len(in.Messages) == 0 || len(in.Messages) > MaxMessages || !optionalTime(in.Created) ||
		(in.ProjectKey != "" || in.ProjectName != "") && (!label(in.ProjectKey) || !label(in.ProjectName)) {
		return Ref{}, 0, ErrInvalid
	}
	if !in.validPath() {
		return Ref{}, 0, ErrInvalid
	}
	for i, m := range in.Messages {
		if m.Position != i+1 || !label(m.Key) ||
			speaker(m.Role) == "" || strings.TrimSpace(m.Text) == "" || strings.ContainsRune(m.Text, 0) {
			return Ref{}, 0, ErrInvalid
		}
		if !optionalTime(m.At) {
			return Ref{}, 0, ErrInvalid
		}
	}
	identity, err := json.Marshal([]string{"conversation-v1", in.Source, in.Collection, in.Key})
	if err != nil {
		return Ref{}, 0, ErrInvalid
	}
	// 包装位置变化不产生新版本。按固定结构编码，消息原文和有效元数据逐字参与。
	position, err := json.Marshal(in.Location)
	if err != nil {
		return Ref{}, 0, ErrInvalid
	}
	in.Location = ""
	encoded, err := json.Marshal(in)
	if err != nil || len(encoded) > maxEvidence {
		return Ref{}, 0, ErrInvalid
	}
	// 已编码的空位置占两个引号，计量时换回本次位置。
	size := len(encoded) + len(position) - 2
	version := fingerprint(append([]byte("evidence-v1\x00"), encoded...))
	if snapshot {
		// 仅凭完整快照判重。和上游键分开编码，原键恰好等于指纹也不能认领快照。
		identity = []byte("snapshot-v1\x00" + version)
	}
	return Ref{Source: in.Source, Collection: in.Collection, ID: "C" + fingerprint(identity), Version: version}, size, nil
}

func label(s string) bool {
	return len(s) <= 4096 && utf8.ValidString(s) && !strings.ContainsRune(s, 0) && strings.TrimSpace(s) != ""
}

func fingerprint(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}
