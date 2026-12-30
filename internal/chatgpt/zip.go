package chatgpt

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/flate"
	"hash/crc32"
	"io"
	"io/fs"
	"regexp"
	"strings"
	"unicode"
)

const (
	maxEntries  = 1024
	maxExpanded = 64 << 20
	maxEntry    = 32 << 20
)

var device = regexp.MustCompile(`^(CON|CONIN\$|CONOUT\$|AUX|PRN|NUL|COM[0-9¹²³]|LPT[0-9¹²³])$`)

// 不在磁盘创建包内路径。仍按 Windows 逐段拒绝越界、设备、数据流和文件与目录重名。
func safeEntry(file *zip.File, names, parents map[string]bool) bool {
	name := strings.TrimSuffix(file.Name, "/")
	dir := file.Mode().IsDir()
	if len(name) > 1024 || file.NonUTF8 || !fs.ValidPath(name) || strings.ContainsAny(name, `\:*?"<>|`) ||
		strings.IndexFunc(name, unicode.IsControl) != -1 || strings.HasSuffix(file.Name, "/") != dir ||
		file.Flags&1 != 0 || file.Mode().Type()&^fs.ModeDir != 0 ||
		dir && !emptyDirectory(file) {
		return false
	}
	key := strings.ToUpper(name)
	if _, exists := names[key]; exists || !dir && parents[key] {
		return false
	}
	names[key] = dir
	for part := range strings.SplitSeq(key, "/") {
		stem, _, _ := strings.Cut(part, ".")
		if len(part) > 255 || strings.TrimRight(part, ". ") != part || device.MatchString(strings.TrimRight(stem, " ")) {
			return false
		}
	}
	for i, c := range key {
		if c == '/' {
			if isDir, exists := names[key[:i]]; exists && !isDir {
				return false
			}
			parents[key[:i]] = true
		}
	}
	return true
}

// 部分导出器给目录也写入空 Deflate 流。标准库按目录打开时不会检查这段数据，
// 直接核对原始压缩段，不能让声明为目录的普通文件逃过内容检查。
func emptyDirectory(f *zip.File) bool {
	if f.UncompressedSize64 != 0 || f.CRC32 != 0 {
		return false
	}
	if f.Method == zip.Store {
		return f.CompressedSize64 == 0
	}
	if f.Method != zip.Deflate || f.CompressedSize64 > 4096 {
		return false
	}
	raw, err := f.OpenRaw()
	if err != nil {
		return false
	}
	block, err := io.ReadAll(io.LimitReader(raw, 4097))
	if err != nil || uint64(len(block)) != f.CompressedSize64 {
		return false
	}
	buffer := bytes.NewReader(block)
	r := flate.NewReader(buffer)
	var single [1]byte
	_, readErr := io.ReadFull(r, single[:])
	closeErr := r.Close()
	return readErr == io.EOF && closeErr == nil && buffer.Len() == 0
}

func isZip(b []byte) bool {
	return bytes.HasPrefix(b, []byte("PK\x03\x04")) || bytes.HasPrefix(b, []byte("PK\x05\x06"))
}

// ZIP 目录需要随机访问。仅在内存保留已限制的上传字节，逐条流式读取，绝不解包到文件树。
func (batch *inspection) readZIP(input io.Reader) error {
	raw, err := io.ReadAll(input)
	if err != nil {
		return ErrFormat
	}
	// 标准库先读完整目录再交回条目，预检目录签名数量，避免极多空文件带来的分配。
	if len(raw) > MaxUpload || bytes.Count(raw, []byte("PK\x01\x02")) > maxEntries {
		return ErrLimit
	}
	zipReader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return ErrFormat
	}
	if len(zipReader.File) > maxEntries {
		return ErrLimit
	}
	names, parents := map[string]bool{}, map[string]bool{}
	var declared uint64
	for _, file := range zipReader.File {
		if !safeEntry(file, names, parents) {
			return ErrFormat
		}
		if file.UncompressedSize64 > maxEntry || declared+file.UncompressedSize64 > maxExpanded {
			return ErrLimit
		}
		declared += file.UncompressedSize64
	}
	remaining := int64(maxExpanded)
	for i, file := range zipReader.File {
		if err := batch.ctx.Err(); err != nil {
			return err
		}
		if file.Mode().IsDir() {
			continue
		}
		n, err := batch.readEntry(file, i+1, min(remaining, maxEntry))
		if err != nil {
			return err
		}
		remaining -= n
	}
	return nil
}

// readEntry 即使忽略内容也要读到末尾，核对实耗和 CRC，不用下一条内容掩盖本条损坏。
func (batch *inspection) readEntry(file *zip.File, index int, limit int64) (int64, error) {
	entry, err := file.Open()
	if err != nil {
		return 0, ErrFormat
	}
	sum := crc32.NewIEEE()
	limited := &io.LimitedReader{R: checkedReader{batch.ctx, io.TeeReader(entry, sum)}, N: limit + 1}
	input := bufio.NewReader(limited)
	err = batch.readContent(input, index)
	closeErr := entry.Close()
	if limited.N == 0 {
		return 0, ErrLimit
	}
	if err != nil {
		return 0, err
	}
	n := limit + 1 - limited.N
	if closeErr != nil || uint64(n) != file.UncompressedSize64 || sum.Sum32() != file.CRC32 {
		return 0, ErrFormat
	}
	return n, nil
}

func (batch *inspection) readContent(input *bufio.Reader, index int) error {
	first, err := firstByte(input)
	if err != nil && err != io.EOF {
		return ErrFormat
	}
	if first == '{' || first == '[' {
		return batch.readJSON(input, index)
	}
	if first == 'P' {
		b, err := input.Peek(4)
		if isZip(b) || err != nil && err != io.EOF {
			return ErrFormat
		}
	}
	batch.report.Ignored++
	_, err = io.Copy(io.Discard, input)
	return err
}
