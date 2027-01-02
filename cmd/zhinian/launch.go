package main

import (
	"context"
	"crypto/hmac"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/local"
)

// 只有拿到数据根独占权的进程才拥有监听器。启动器不能代替用户确认任何业务动作。
func launch(ctx context.Context, args []string, out io.Writer, browse func(string) error) (result error) {
	if len(args) > 0 && args[0] == "-api-test" {
		if !validAPITest(args[1:]) || runtime.GOOS != "windows" {
			return os.ErrInvalid
		}
		dir, err := apiTestDirectory(os.Getenv("LOCALAPPDATA"), args[1] == "setup")
		if err != nil {
			return err
		}
		if args[1] != "setup" {
			return runAPITest(ctx, dir, args[1:], out)
		}
		// 只有配置时启动原工作台，不接受附加目录或改变模型出口的开关。
		args = []string{"-data", dir}
	}
	flags := flag.NewFlagSet("zhinian", flag.ContinueOnError)
	// 解析器默认会回显错误参数，启动失败统一只显示安全提示。
	flags.SetOutput(io.Discard)
	dir := flags.String("data", "", "数据根")
	vault := flags.String("vault", "", "已有主库")
	sources := flags.String("sources", "", "已有资料库")
	backup := flags.String("backup", "", "已有的库外备份目录")
	imeExport := flags.String("ime-export", "", "已有的独立词表导出目录，须为本机绝对路径")
	demo := flags.Bool("ime-demo", false, "在独立合成目录启用词表模拟建议")
	preview := flags.Bool("preview-only", false, "停用正式模型出口，只预览协议请求")
	manual := flags.Bool("no-browser", false, "只显示本机地址")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return os.ErrInvalid
	}
	chosen, empty := false, false
	flags.Visit(func(f *flag.Flag) {
		if f.Name != "no-browser" && f.Name != "ime-demo" && f.Value.String() == "" {
			empty = true
		}
		if f.Name == "data" {
			chosen = true
		}
	})
	// 模拟回答只用于用户明确指定的三处隔离目录，绝不回落到日用数据根。
	if *demo && (*preview || !chosen || *vault == "" || *imeExport == "" || *backup != "" || *sources != "") {
		return os.ErrInvalid
	}
	if empty {
		return os.ErrInvalid
	}
	if !chosen {
		base, err := os.UserConfigDir()
		if runtime.GOOS == "windows" {
			base = os.Getenv("LOCALAPPDATA")
			err = nil
		}
		if err != nil || !filepath.IsAbs(base) {
			return os.ErrInvalid
		}
		*dir = filepath.Join(base, "Zhinian")
	}
	if *manual {
		browse = nil
	}
	data, err := local.OpenWorkspaceWithIME(*dir, *vault, *sources, *backup, *imeExport)
	if errors.Is(err, local.ErrInUse) {
		// 联络回执只证明数据根与进程身份。离线启动器不能把用户送入模式不明的旧实例。
		if *preview || *demo {
			return err
		}
		if err := notify(ctx, *dir, *manual, out); err != nil {
			return err
		}
		if *vault != "" || *sources != "" || *backup != "" || *imeExport != "" {
			if _, err := fmt.Fprintln(out, "原窗口沿用已选目录。需要更换时，请先停止原实例。"); err != nil {
				return err
			}
		}
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, data.Close()) }()
	l, err := listen()
	if err != nil {
		return err
	}
	newCore := app.NewWindows
	if *demo {
		newCore = app.NewIMEDemo
	} else if *preview {
		newCore = app.New
	}
	return run(ctx, l, out, data, browse, 5*time.Second, newCore)
}

// notify 只连接已校验的本机地址。端口可能已经重用，拒绝代理与重定向，
// 必须验证原实例的回执，不跟随新地址、不自行打开页面或抢锁。
func notify(ctx context.Context, dir string, manual bool, out io.Writer) error {
	host, proof, expected, err := local.Activation(dir, manual)
	if err != nil {
		return err
	}
	origin := "http://" + host
	req, err := http.NewRequestWithContext(ctx, "POST", origin+"/api/activate", strings.NewReader("{}"))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", origin)
	req.Header.Set("X-Zhinian-Request", "1")
	req.Header.Set("X-Zhinian-Activation", proof)
	client := http.Client{
		Timeout:       4 * time.Second,
		Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true, MaxResponseHeaderBytes: 16 << 10},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 1025))
	if err = errors.Join(err, res.Body.Close()); err != nil {
		return err
	}
	var reply struct {
		// Receipt 必须与当前实例和本次唤醒方向匹配，绝不输出。
		Receipt string `json:"receipt"`
	}
	if res.StatusCode != 200 || len(b) > 1024 || json.Unmarshal(b, &reply, json.RejectUnknownMembers(true)) != nil ||
		!hmac.Equal([]byte(reply.Receipt), []byte(expected)) {
		return local.ErrInUse
	}
	_, err = fmt.Fprintln(out, "知年已启动，请回到原窗口继续配对。")
	return err
}
