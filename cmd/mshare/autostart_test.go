package main

import (
	"path/filepath"
	"testing"

	"github.com/iGwkang/multi-share/internal/autostart"
)

func TestCLIAutostartSpecAndCommand(t *testing.T) {
	orig := globalDataDir
	t.Cleanup(func() { globalDataDir = orig })

	globalDataDir = ""
	spec, err := cliAutostartSpec(false)
	if err != nil {
		t.Fatalf("cliAutostartSpec() 失败: %v", err)
	}
	if spec.Kind != autostart.KindCLI || spec.Scope != autostart.ScopeUser {
		t.Fatalf("意外 spec: %+v", spec)
	}
	if len(spec.Args) != 1 || spec.Args[0] != "serve" {
		t.Fatalf("无 --data-dir 时参数应为 [serve]，实际: %v", spec.Args)
	}

	tmpDir := t.TempDir()
	globalDataDir = tmpDir
	spec, err = cliAutostartSpec(true)
	if err != nil {
		t.Fatalf("cliAutostartSpec(dataDir) 失败: %v", err)
	}
	absDir, _ := filepath.Abs(tmpDir)
	if len(spec.Args) != 3 || spec.Args[0] != "--data-dir" || spec.Args[1] != absDir || spec.Args[2] != "serve" {
		t.Fatalf("带 --data-dir 参数不符: %v", spec.Args)
	}
	if !spec.StartNow {
		t.Fatal("StartNow 应为 true")
	}

	cmd := newAutostartCmd()
	for _, sub := range []string{"status", "enable", "disable"} {
		if found, _, err := cmd.Find([]string{sub}); err != nil || found == nil || found.Name() != sub {
			t.Fatalf("autostart 子命令 %s 注册异常: found=%v err=%v", sub, found, err)
		}
	}
}
