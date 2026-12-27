//go:build darwin

package autostart

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
)

func resolveDarwinScope(spec Spec) Scope {
	if spec.Scope == ScopeUser || spec.Scope == ScopeSystem {
		return spec.Scope
	}
	if spec.Kind == KindServer && os.Geteuid() == 0 {
		return ScopeSystem
	}
	return ScopeUser
}

func darwinLabel(spec Spec) string {
	return "com.multishare." + spec.Name
}

func darwinPlistPath(spec Spec, scope Scope) (string, error) {
	fileName := darwinLabel(spec) + ".plist"
	if scope == ScopeSystem {
		return filepath.Join("/Library/LaunchDaemons", fileName), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("获取用户主目录失败: %w", err)
	}
	return filepath.Join(home, "Library", "LaunchAgents", fileName), nil
}

func enablePlatform(spec Spec) (Status, error) {
	scope := resolveDarwinScope(spec)
	return enableDarwinScope(spec, scope)
}

func disablePlatform(spec Spec) (Status, error) {
	if spec.Scope == ScopeAuto && spec.Kind == KindServer {
		if os.Geteuid() == 0 {
			_, _ = disableDarwinScope(spec, ScopeSystem)
		}
		_, _ = disableDarwinScope(spec, ScopeUser)
		return queryPlatform(spec)
	}
	return disableDarwinScope(spec, resolveDarwinScope(spec))
}

func queryPlatform(spec Spec) (Status, error) {
	if spec.Scope == ScopeAuto && spec.Kind == KindServer {
		if sysSt, err := queryDarwinScope(spec, ScopeSystem); err == nil && sysSt.Enabled {
			return sysSt, nil
		}
		if usrSt, err := queryDarwinScope(spec, ScopeUser); err == nil && usrSt.Enabled {
			return usrSt, nil
		}
		if os.Geteuid() == 0 {
			return queryDarwinScope(spec, ScopeSystem)
		}
		return queryDarwinScope(spec, ScopeUser)
	}
	return queryDarwinScope(spec, resolveDarwinScope(spec))
}

func enableDarwinScope(spec Spec, scope Scope) (Status, error) {
	plistPath, err := darwinPlistPath(spec, scope)
	if err != nil {
		return Status{}, err
	}
	if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
		return Status{}, fmt.Errorf("创建 Launchd 目录失败: %w", err)
	}
	label := darwinLabel(spec)
	if err := os.WriteFile(plistPath, []byte(RenderLaunchdPlist(spec, label)), 0o644); err != nil {
		return Status{}, fmt.Errorf("写入 plist 失败: %w", err)
	}
	if spec.StartNow {
		domain := "gui/" + strconv.Itoa(os.Getuid())
		if scope == ScopeSystem {
			domain = "system"
		}
		_ = exec.Command("launchctl", "bootout", domain, plistPath).Run()
		if err := exec.Command("launchctl", "bootstrap", domain, plistPath).Run(); err != nil {
			_ = exec.Command("launchctl", "load", "-w", plistPath).Run()
		}
	}
	return queryDarwinScope(spec, scope)
}

func disableDarwinScope(spec Spec, scope Scope) (Status, error) {
	plistPath, err := darwinPlistPath(spec, scope)
	if err != nil {
		return Status{}, err
	}
	domain := "gui/" + strconv.Itoa(os.Getuid())
	if scope == ScopeSystem {
		domain = "system"
	}
	_ = exec.Command("launchctl", "bootout", domain, plistPath).Run()
	_ = exec.Command("launchctl", "unload", "-w", plistPath).Run()
	if err := os.Remove(plistPath); err != nil && !os.IsNotExist(err) {
		return Status{}, fmt.Errorf("删除 plist 失败: %w", err)
	}
	return queryDarwinScope(spec, scope)
}

func queryDarwinScope(spec Spec, scope Scope) (Status, error) {
	plistPath, err := darwinPlistPath(spec, scope)
	if err != nil {
		return Status{}, err
	}
	backend := "macos-launchagent"
	if scope == ScopeSystem {
		backend = "macos-launchdaemon"
	}
	st := Status{
		Enabled:    false,
		Scope:      scope,
		Backend:    backend,
		TargetPath: plistPath,
	}
	raw, err := os.ReadFile(plistPath)
	if err != nil {
		if os.IsNotExist(err) {
			return st, nil
		}
		return st, err
	}
	enabled, cmd := ParseLaunchdPlistStatus(string(raw))
	st.Enabled = enabled
	st.Command = cmd
	if !enabled && cmd != "" {
		st.Detail = "plist 存在但 RunAtLoad 未启用或已设置 Disabled=true"
	}
	return st, nil
}
