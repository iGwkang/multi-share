package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/iGwkang/multi-share/internal/autostart"
)

func TestBuildServerAutostartSpec(t *testing.T) {
	tmp := t.TempDir()
	cfgFile := filepath.Join(tmp, "config.yaml")
	if err := os.WriteFile(cfgFile, []byte("server:\n  listen: \":8080\"\n"), 0o644); err != nil {
		t.Fatalf("写入临时配置失败: %v", err)
	}

	action, spec, err := buildServerAutostartSpec(serverAutostartOptions{
		Action:      "on",
		ConfigPath:  cfgFile,
		Scope:       "system",
		StartNow:    true,
		ServiceUser: "mshare",
	})
	if err != nil {
		t.Fatalf("buildServerAutostartSpec 失败: %v", err)
	}
	if action != "enable" {
		t.Fatalf("action = %q, want enable", action)
	}
	if spec.Kind != autostart.KindServer || spec.Name != "mshare-server" || spec.Scope != autostart.ScopeSystem {
		t.Fatalf("意外 spec: %+v", spec)
	}
	if len(spec.Args) != 2 || spec.Args[0] != "-config" || spec.Args[1] != cfgFile {
		t.Fatalf("spec.Args = %v, want [-config %s]", spec.Args, cfgFile)
	}
	if spec.WorkDir != tmp {
		t.Fatalf("WorkDir 应默认取配置目录 %s，实际 %s", tmp, spec.WorkDir)
	}
	if !spec.StartNow || spec.ServiceUser != "mshare" {
		t.Fatalf("StartNow/ServiceUser 不匹配: %+v", spec)
	}

	// enable 模式下配置文件不存在应报错
	_, _, err = buildServerAutostartSpec(serverAutostartOptions{
		Action:     "enable",
		ConfigPath: filepath.Join(tmp, "missing.yaml"),
		Scope:      "auto",
	})
	if err == nil {
		t.Fatal("不存在的配置文件在 enable 时应返回错误")
	}
}
