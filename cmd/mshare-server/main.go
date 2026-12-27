package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/multi-share/multi-share/internal/crypto"
	"github.com/multi-share/multi-share/internal/server"
	"github.com/multi-share/multi-share/internal/server/config"
	"github.com/multi-share/multi-share/web"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "hash-password" {
		runHashPassword()
		return
	}

	cfgPath := flag.String("config", "", "YAML 配置文件路径（可选）")
	flag.Parse()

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
