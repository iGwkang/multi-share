package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/multi-share/multi-share/internal/core"
	"github.com/multi-share/multi-share/internal/localrpc"
)

func main() {
	dataDir := flag.String("data-dir", core.DefaultGUIDataDir(), "GUI 核心数据目录")
	parentPID := flag.Int("parent-pid", 0, "父进程 PID（退出时自动回收）")
	nickname := flag.String("nickname", "", "设备昵称")
	flag.Parse()

	eng, err := core.New(core.Options{
		DataDir:  *dataDir,
		Nickname: *nickname,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "初始化核心引擎失败: %v\n", err)
		os.Exit(1)
	}
	defer eng.Close()
	if err := eng.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "启动核心引擎失败: %v\n", err)
		os.Exit(1)
	}

	shutdownCh := make(chan struct{}, 1)
	triggerShutdown := func() {
		select {
		case shutdownCh <- struct{}{}:
		default:
		}
	}
	rpcSrv, err := localrpc.Start(eng, triggerShutdown)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}

	// 单行 JSON 输出握手信息供 Flutter 桌面父进程读取
	fmt.Println(rpcSrv.HandshakeJSON())

	// 监控 stdin EOF（父进程崩溃时自动退出避免孤儿进程）
	go func() {
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
		}
		if *parentPID > 0 {
			triggerShutdown()
		}
	}()

	// 监控父进程存活（Windows/Unix 通用轮询）
	if *parentPID > 0 {
		go func() {
			t := time.NewTicker(3 * time.Second)
			defer t.Stop()
			for range t.C {
				proc, err := os.FindProcess(*parentPID)
				if err != nil {
					triggerShutdown()
					return
				}
				if err := proc.Signal(syscall.Signal(0)); err != nil && !strings.Contains(err.Error(), "not supported") {
					triggerShutdown()
					return
				}
			}
		}()
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	select {
	case <-ctx.Done():
	case <-shutdownCh:
	}
	_ = rpcSrv.Close(context.Background())
}
