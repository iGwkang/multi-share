package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/iGwkang/multi-share/internal/autostart"
	"github.com/iGwkang/multi-share/internal/crypto"
	"github.com/iGwkang/multi-share/internal/server"
	"github.com/iGwkang/multi-share/internal/server/config"
	"github.com/iGwkang/multi-share/web"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "hash-password" {
		runHashPassword()
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "init" {
		if err := runInitSubcommand(os.Args[2:], os.Stdin, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "生成配置失败: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "autostart" {
		if err := runAutostartSubcommand(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "自启动配置失败: %v\n", err)
			os.Exit(1)
		}
		return
	}

	cfgPath := flag.String("config", "", "YAML 配置文件路径（可选）")
	autostartAction := flag.String("autostart", "", "配置服务端开机自启动动作：status | enable | disable（兼容 on | off）")
	autostartScope := flag.String("autostart-scope", "auto", "服务端自启动作用域：auto | system | user")
	autostartNow := flag.Bool("autostart-now", false, "启用/关闭自启动时同时启动/停止系统服务")
	autostartUser := flag.String("autostart-user", "", "Linux 系统级 systemd 服务运行用户（可选，如 mshare）")
	autostartWorkDir := flag.String("autostart-workdir", "", "自启动工作目录（默认取配置文件所在目录）")
	asJSON := flag.Bool("json", false, "搭配 -autostart 以 JSON 格式输出真实状态")
	flag.Parse()

	if strings.TrimSpace(*autostartAction) != "" {
		if err := executeServerAutostart(serverAutostartOptions{
			Action:      *autostartAction,
			ConfigPath:  *cfgPath,
			Scope:       *autostartScope,
			StartNow:    *autostartNow,
			ServiceUser: *autostartUser,
			WorkDir:     *autostartWorkDir,
			AsJSON:      *asJSON,
		}, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "自启动配置失败: %v\n", err)
			os.Exit(1)
		}
		return
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "加载配置失败: %v\n", err)
		os.Exit(1)
	}

	level := slog.LevelInfo
	switch strings.ToLower(cfg.Log.Level) {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	opts := &slog.HandlerOptions{Level: level}
	if strings.ToLower(cfg.Log.Format) == "json" {
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, opts)))
	} else {
		slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, opts)))
	}

	app, err := server.New(cfg, web.StaticFS())
	if err != nil {
		fmt.Fprintf(os.Stderr, "初始化服务端失败: %v\n", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := app.Run(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "服务端退出异常: %v\n", err)
		os.Exit(1)
	}
}

func runHashPassword() {
	fmt.Fprint(os.Stderr, "请输入管理员口令: ")
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprintf(os.Stderr, "读取口令失败: %v\n", err)
		os.Exit(1)
	}
	pwd := strings.TrimRight(line, "\r\n")
	if pwd == "" {
		fmt.Fprintln(os.Stderr, "口令不能为空")
		os.Exit(1)
	}
	phc, err := crypto.HashArgon2idPHC([]byte(pwd))
	if err != nil {
		fmt.Fprintf(os.Stderr, "生成哈希失败: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(phc)
}

type serverAutostartOptions struct {
	Action      string
	ConfigPath  string
	Scope       string
	StartNow    bool
	ServiceUser string
	WorkDir     string
	AsJSON      bool
}

func runAutostartSubcommand(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("autostart", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfgPath := fs.String("config", "", "YAML 配置文件路径（可选）")
	scope := fs.String("scope", "auto", "作用域：auto | system | user")
	startNow := fs.Bool("now", false, "启用/关闭时立即启动/停止服务")
	serviceUser := fs.String("user", "", "Linux 系统级 systemd 服务运行用户（可选）")
	workDir := fs.String("workdir", "", "工作目录（默认取配置文件所在目录）")
	asJSON := fs.Bool("json", false, "以 JSON 格式输出真实状态")

	action := "status"
	parseArgs := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action = args[0]
		parseArgs = args[1:]
	}
	if err := fs.Parse(parseArgs); err != nil {
		return err
	}
	if fs.NArg() > 0 && action == "status" {
		action = fs.Arg(0)
	}
	return executeServerAutostart(serverAutostartOptions{
		Action:      action,
		ConfigPath:  *cfgPath,
		Scope:       *scope,
		StartNow:    *startNow,
		ServiceUser: *serviceUser,
		WorkDir:     *workDir,
		AsJSON:      *asJSON,
	}, out)
}

func buildServerAutostartSpec(opts serverAutostartOptions) (string, autostart.Spec, error) {
	action, err := autostart.NormalizeAction(opts.Action)
	if err != nil {
		return "", autostart.Spec{}, err
	}
	scope, err := autostart.NormalizeScope(opts.Scope)
	if err != nil {
		return "", autostart.Spec{}, err
	}

	var srvArgs []string
	workDir := strings.TrimSpace(opts.WorkDir)
	if strings.TrimSpace(opts.ConfigPath) != "" {
		absCfg, err := filepath.Abs(opts.ConfigPath)
		if err != nil {
			return "", autostart.Spec{}, fmt.Errorf("解析配置文件绝对路径失败: %w", err)
		}
		if action == "enable" {
			if st, err := os.Stat(absCfg); err != nil {
				return "", autostart.Spec{}, fmt.Errorf("配置文件不可访问 (%s): %w", absCfg, err)
			} else if st.IsDir() {
				return "", autostart.Spec{}, fmt.Errorf("配置文件路径不能是目录: %s", absCfg)
			}
		}
		srvArgs = append(srvArgs, "-config", absCfg)
		if workDir == "" {
			workDir = filepath.Dir(absCfg)
		}
	}

	spec := autostart.Spec{
		Kind:        autostart.KindServer,
		Name:        "mshare-server",
		DisplayName: "multi-share Server",
		Description: "multi-share 自部署服务端",
		Args:        srvArgs,
		WorkDir:     workDir,
		Scope:       scope,
		ServiceUser: strings.TrimSpace(opts.ServiceUser),
		StartNow:    opts.StartNow,
	}
	return action, spec, nil
}

func executeServerAutostart(opts serverAutostartOptions, out io.Writer) error {
	action, spec, err := buildServerAutostartSpec(opts)
	if err != nil {
		return err
	}
	var st autostart.Status
	switch action {
	case "enable":
		st, err = autostart.Enable(spec)
	case "disable":
		st, err = autostart.Disable(spec)
	case "status":
		st, err = autostart.Query(spec)
	}
	if err != nil {
		return err
	}
	printServerAutostartStatus(out, st, opts.AsJSON)
	return nil
}

func printServerAutostartStatus(w io.Writer, st autostart.Status, asJSON bool) {
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(st)
		return
	}
	stateText := "未开启"
	if st.Enabled {
		stateText = "已开启"
	}
	fmt.Fprintf(w, "服务端开机自启动: %s\n", stateText)
	fmt.Fprintf(w, "实现方式:         %s (scope=%s)\n", st.Backend, st.Scope)
	fmt.Fprintf(w, "配置位置:         %s\n", st.TargetPath)
	if st.Command != "" {
		fmt.Fprintf(w, "启动命令:         %s\n", st.Command)
	}
	if st.Detail != "" {
		fmt.Fprintf(w, "状态说明:         %s\n", st.Detail)
	}
}
