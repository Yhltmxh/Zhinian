package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/local"
)

// 只接受固定操作和核对值，不允许在命令行传入 API Key、问题、路径或服务地址。
func validAPITest(args []string) bool {
	if len(args) == 1 {
		return args[0] == "setup" || args[0] == "check"
	}
	if len(args) != 2 || args[0] != "send" || len(args[1]) != 64 {
		return false
	}
	_, err := hex.DecodeString(args[1])
	return err == nil
}

// 只有首次配置允许创建测试目录。拒绝指向日用数据的链接，不读当前目录下的配置。
func apiTestDirectory(base string, setup bool) (string, error) {
	if !filepath.IsAbs(base) {
		return "", os.ErrInvalid
	}
	dir := filepath.Join(base, "Zhinian-ApiTest")
	if setup {
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", os.ErrInvalid
	}
	return dir, nil
}

// 测试命令独占目录，不开启浏览器、监听器或常规工作循环。占用时不能转交原实例。
func runAPITest(ctx context.Context, dir string, args []string, out io.Writer) (result error) {
	data, err := local.OpenData(dir)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, data.Close()) }()
	a := app.NewWindows(data)
	defer a.Stop()
	if args[0] == "check" {
		v, err := a.PreviewServiceProbe(ctx)
		if err != nil {
			return err
		}
		p := v.Profile
		_, err = fmt.Fprintf(out, "仅核对本机配置，未发送。%s · %s · %s · %s · %s（上下文 %d，输出上限 %d）\n"+
			"试调将新建并读写测试会话，使用测试 Key 发送以下两条消息，不带上文。回答会暂存并保存，平台可能计费。\n"+
			"系统指令　%s\n测试问题　%s\n"+
			"仅在用户明确授权本次试调后使用核对值 %s\n",
			p.Provider, p.Account, p.Endpoint, p.Protocol, p.Name, p.ContextTokens, p.OutputTokens,
			v.Messages[0].Content, v.Messages[1].Content, v.Review)
		return err
	}
	r, err := a.RunServiceProbe(ctx, args[1])
	if err != nil {
		return err
	}
	return reportAPITest(out, r)
}

// 结果只含匹配状态和用量。收到回答但内容不符时仍返回非零，不能自动重发。
func reportAPITest(out io.Writer, r app.ServiceProbeResult) error {
	known := func(n string) string {
		if n == "" {
			return "未知"
		}
		return n
	}
	status := "回答与预期不符"
	if r.Matched {
		status = "回答符合预期"
	}
	if _, err := fmt.Fprintf(out, "%s。Token 输入 %s，输出 %s，总计 %s。\n", status,
		known(r.Usage.Input.Known), known(r.Usage.Output.Known), known(r.Usage.Total.Known)); err != nil {
		return err
	}
	if !r.Matched {
		return app.ErrConflict
	}
	return nil
}
