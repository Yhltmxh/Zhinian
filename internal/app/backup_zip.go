package app

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// BackupSummary 是校验清单中的实际文件和缺项计数，不表明可完整恢复。
type BackupSummary struct {
	// Vault 是主库已复制的正文和附件数。
	Vault int `json:"vault"`
	// Sources 是资料库已复制的磁盘文件数。
	Sources int `json:"sources"`
	// Records 是已核实并选入的逻辑历史记录文件数。
	Records int `json:"records"`
	// Bytes 是原样文件和逻辑记录的合计长度，不含清单与 ZIP 头。
	Bytes int64 `json:"bytes"`
	// Skipped 含忽略目录、链接、隐藏与无法安全定位的入口，目录只计一次。
	Skipped int `json:"skipped"`
	// Excluded 含不支持的格式、保留名称、凭据标记和不可读文本。
	Excluded int `json:"excluded"`
	// Oversize 是单项超限数，不保留截断内容。
	Oversize int `json:"oversize"`
	// Unselected 是未选择的支持附件数。
	Unselected int `json:"unselected"`
	// Restricted 是涉及未获准原话、其他范围或混合材料的记录数。
	Restricted int `json:"restricted"`
	// Unverified 是无法核实的私有记录数，不能用旧代代替。
	Unverified int `json:"unverified"`
}

type backupMember struct {
	// Path 是包内相对名，和 ZIP 条目逐一对应。
	Path string `json:"path"`
	// Format 区分原样文件和各类逻辑记录的导出版本。
	Format string `json:"format"`
	// Bytes 为本项完整字节数。
	Bytes int64 `json:"bytes"`
	// SHA256 以原始字节计算，不使用 ZIP 头信息代替。
	SHA256 string `json:"sha256"`
}

type backupManifest struct {
	// Schema 限定清单格式，与成员内部的格式相互独立。
	Schema int `json:"schema"`
	// Operation 关联单次签收和校验回执。
	Operation string `json:"operation"`
	// Cutoff 是到达任务安全点的 UTC 时刻。
	Cutoff time.Time `json:"cutoff"`
	// Scope 是本次实际批准的目录身份和选项，不存本机绝对路径。
	Scope policy.BackupScope `json:"scope"`
	// Recovery 固定为 unverified，当前副本没有通过完整恢复验证。
	Recovery string `json:"recovery"`
	// Summary 列本次范围中实际写入和未写入的项目。
	Summary BackupSummary `json:"summary"`
	// Members 按文件写入顺序记录，不包括清单自身。
	Members []backupMember `json:"members"`
}

type backupZip struct {
	manifest  backupManifest
	buffer    *bufio.Writer
	writer    *zip.Writer
	seen      map[string]bool
	pathBytes int
	closed    bool
	failed    error
}

// 私有区每批落盘都需重查实际位置。按 1 MiB 缓冲，避免逐个 ZIP 小头反复打开目录。
func newBackupZip(w io.Writer, operation string, cutoff time.Time, scope policy.BackupScope) *backupZip {
	buffer := bufio.NewWriterSize(w, 1<<20)
	return &backupZip{manifest: backupManifest{Schema: 1, Operation: operation, Cutoff: cutoff, Scope: scope, Recovery: "unverified"},
		buffer: buffer, writer: zip.NewWriter(buffer), seen: make(map[string]bool)}
}

func backupRecordID(name, prefix string) (string, bool) {
	base, ok := strings.CutPrefix(name, prefix)
	id, ends := strings.CutSuffix(base, ".json")
	return id, ok && ends
}

func (z *backupZip) allowed(area, name, format string) bool {
	s := z.manifest.Scope
	switch area {
	case "vault", "sources":
		return format == "file" && (area == "vault" && s.Vault != "" || area == "sources" && s.Sources != "") &&
			local.AllowedBackupPath(name, s.Attachments)
	case "records":
		if !s.History {
			return false
		}
		switch format {
		case "policy-v1":
			return name == "policy.json"
		case "vault-v1":
			return name == "vault.json" && s.Vault != ""
		case "readings-v1":
			return name == "readings.json" && s.Sources != ""
		case "task-v1":
			id, ok := backupRecordID(name, "tasks/")
			return ok && jobName.MatchString(id)
		case "category-v1":
			id, ok := backupRecordID(name, "categories/")
			return s.Sources != "" && ok && digestID.MatchString(id)
		case "archive-v1":
			id, ok := backupRecordID(name, "archive/")
			return s.Sources != "" && ok && digestID.MatchString(id)
		}
	}
	return false
}

// 文件已由各自所有者筛选。封装再核对类别、相对名和重名，不允许受污染的清单继续发布。
func (z *backupZip) add(name, format string, data []byte) (err error) {
	if z.closed || z.failed != nil {
		return ErrStorage
	}
	defer func() { z.failed = err }()
	area, rel, _ := strings.Cut(name, "/")
	key := local.FoldName(name)
	if !z.allowed(area, rel, format) || z.seen[key] {
		return ErrInvalid
	}
	if len(data) > local.SnapshotLimit || len(z.manifest.Members) >= 50000 || z.pathBytes+len(name) > local.SnapshotLimit {
		return local.ErrBackupLimit
	}
	if err := z.write(name, data); err != nil {
		return err
	}
	z.seen[key] = true
	z.pathBytes += len(name)
	z.manifest.Members = append(z.manifest.Members, backupMember{Path: name, Format: format, Bytes: int64(len(data)), SHA256: checksum(data)})
	summary := &z.manifest.Summary
	summary.Bytes += int64(len(data))
	switch area {
	case "vault":
		summary.Vault++
	case "sources":
		summary.Sources++
	case "records":
		summary.Records++
	}
	return nil
}

func (z *backupZip) write(name string, data []byte) error {
	header := zip.FileHeader{Name: name, Method: zip.Store, Modified: z.manifest.Cutoff}
	header.SetMode(0600)
	writer, err := z.writer.CreateHeader(&header)
	if err != nil {
		return err
	}
	n, err := writer.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}

// 先完成中央目录与缓冲刷写，再由调用者封存实际文件。途中失败禁止重试或跳过校验。
func (z *backupZip) finish() (err error) {
	if z.closed || z.failed != nil {
		return ErrStorage
	}
	z.closed = true
	defer func() { z.failed = err }()
	b, err := json.Marshal(z.manifest)
	if err != nil {
		return err
	}
	if len(b) > local.SnapshotLimit {
		return local.ErrBackupLimit
	}
	if err := z.write("manifest.json", b); err != nil {
		return err
	}
	if err := z.writer.Close(); err != nil {
		return err
	}
	return z.buffer.Flush()
}

// 校验独立的预期清单和全部实际字节，不能仅看 ZIP 自带的 CRC 或文件总长度。
func (z *backupZip) verify(ctx context.Context, r io.ReaderAt, size int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !z.closed || z.failed != nil {
		return ErrStorage
	}
	reader, err := zip.NewReader(r, size)
	if err != nil || len(reader.File) != len(z.manifest.Members)+1 {
		return ErrStorage
	}
	manifest, err := json.Marshal(z.manifest)
	if err != nil {
		return err
	}
	for i, file := range reader.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		var expected backupMember
		if i < len(z.manifest.Members) {
			expected = z.manifest.Members[i]
		} else {
			expected = backupMember{Path: "manifest.json", Bytes: int64(len(manifest)), SHA256: checksum(manifest)}
		}
		if file.Name != expected.Path || file.Method != zip.Store || !file.Mode().IsRegular() || file.UncompressedSize64 != uint64(expected.Bytes) || file.CompressedSize64 != uint64(expected.Bytes) {
			return ErrStorage
		}
		source, err := file.Open()
		if err != nil {
			return ErrStorage
		}
		hash := sha256.New()
		n, err := io.Copy(hash, io.LimitReader(source, expected.Bytes+1))
		if errors.Join(err, source.Close()) != nil || n != expected.Bytes || hex.EncodeToString(hash.Sum(nil)) != expected.SHA256 {
			return ErrStorage
		}
	}
	return ctx.Err()
}
