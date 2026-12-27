//go:build linux

package autostart

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func resolveLinuxScope(spec Spec) Scope {
	if spec.Scope == ScopeUser || spec.Scope == ScopeSystem {
		return spec.Scope
	}
	if spec.Kind == KindServer && os.Geteuid() == 0 {
		return ScopeSystem
	}
	return ScopeUser
}

func hasSystemctl() bool {
	_, err := exec.LookPath("systemctl")
	return err == nil
}

func hasUserSystemd() bool {
	if !hasSystemctl() {
		return false
	}
	err := exec.Command("systemctl", "--user", "show-environment").Run()
	return err == nil
}

func systemdUnitName(spec Spec) string {
	return spec.Name + ".service"
}

func linuxSystemUnitPath(spec Spec) string {
	return filepath.Join("/etc/systemd/system", systemdUnitName(spec))
}

func linuxUserConfigDir() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return xdg, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("获取用户主目录失败: %w", err)
	}
	return filepath.Join(home, ".config"), nil
}

func linuxUserUnitPath(spec Spec) (string, error) {
	cfgDir, err := linuxUserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cfgDir, "systemd", "user", systemdUnitName(spec)), nil
}

func linuxXDGDesktopPath(spec Spec) (string, error) {
	cfgDir, err := linuxUserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cfgDir, "autostart", spec.Name+".desktop"), nil
}

func enablePlatform(spec Spec) (Status, error) {
	scope := resolveLinuxScope(spec)
	if scope == ScopeSystem {
		return enableLinuxSystemdSystem(spec)
	}
	if hasUserSystemd() {
		return enableLinuxSystemdUser(spec)
	}
	return enableLinuxXDG(spec)
}

func disablePlatform(spec Spec) (Status, error) {
	if spec.Scope == ScopeAuto && spec.Kind == KindServer {
		if os.Geteuid() == 0 {
			_, _ = disableLinuxSystemdSystem(spec)
		}
		_, _ = disableLinuxSystemdUser(spec)
		_, _ = disableLinuxXDG(spec)
		return queryPlatform(spec)
	}
	scope := resolveLinuxScope(spec)
	if scope == ScopeSystem {
		return disableLinuxSystemdSystem(spec)
	}
	if hasUserSystemd() {
		st, err := disableLinuxSystemdUser(spec)
		_, _ = disableLinuxXDG(spec)
		return st, err
	}
	return disableLinuxXDG(spec)
}

func queryPlatform(spec Spec) (Status, error) {
	if spec.Scope == ScopeAuto && spec.Kind == KindServer {
		if sysSt, err := queryLinuxSystemdSystem(spec); err == nil && sysSt.Enabled {
			return sysSt, nil
		}
		if hasUserSystemd() {
			if usrSt, err := queryLinuxSystemdUser(spec); err == nil && usrSt.Enabled {
				return usrSt, nil
			}
		}
		if xdgSt, err := queryLinuxXDG(spec); err == nil && xdgSt.Enabled {
			return xdgSt, nil
		}
		if os.Geteuid() == 0 {
			return queryLinuxSystemdSystem(spec)
		}
	}
	if resolveLinuxScope(spec) == ScopeSystem {
		return queryLinuxSystemdSystem(spec)
	}
	if hasUserSystemd() {
		if st, err := queryLinuxSystemdUser(spec); err == nil && (st.Enabled || st.Command != "") {
			return st, nil
		}
	}
	if st, err := queryLinuxXDG(spec); err == nil && (st.Enabled || st.Command != "") {
		return st, nil
	}
	if hasUserSystemd() {
		return queryLinuxSystemdUser(spec)
	}
	return queryLinuxXDG(spec)
}

func enableLinuxSystemdSystem(spec Spec) (Status, error) {
	unitPath := linuxSystemUnitPath(spec)
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		return Status{}, fmt.Errorf("创建 systemd 目录失败（需 root 权限，或改用 -autostart-scope user）: %w", err)
	}
	if err := os.WriteFile(unitPath, []byte(RenderSystemdUnit(spec, true)), 0o644); err != nil {
		return Status{}, fmt.Errorf("写入 systemd 服务文件失败（需 root 权限，或改用 -autostart-scope user）: %w", err)
	}
	if !hasSystemctl() {
		return Status{}, fmt.Errorf("未检测到 systemctl，无法启用系统级服务 %s", unitPath)
	}
	if out, err := exec.Command("systemctl", "daemon-reload").CombinedOutput(); err != nil {
		return Status{}, fmt.Errorf("systemctl daemon-reload 失败: %v: %s", err, strings.TrimSpace(string(out)))
	}
	args := []string{"enable"}
	if spec.StartNow {
		args = append(args, "--now")
	}
	args = append(args, systemdUnitName(spec))
	if out, err := exec.Command("systemctl", args...).CombinedOutput(); err != nil {
		return Status{}, fmt.Errorf("systemctl enable 失败: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return queryLinuxSystemdSystem(spec)
}

func disableLinuxSystemdSystem(spec Spec) (Status, error) {
	unitPath := linuxSystemUnitPath(spec)
	if hasSystemctl() {
		args := []string{"disable"}
		if spec.StartNow {
			args = append(args, "--now")
		}
		args = append(args, systemdUnitName(spec))
		_ = exec.Command("systemctl", args...).Run()
	}
	if err := os.Remove(unitPath); err != nil && !os.IsNotExist(err) {
		return Status{}, fmt.Errorf("删除 systemd 服务文件失败: %w", err)
	}
	if hasSystemctl() {
		_ = exec.Command("systemctl", "daemon-reload").Run()
	}
	return queryLinuxSystemdSystem(spec)
}

func queryLinuxSystemdSystem(spec Spec) (Status, error) {
	unitPath := linuxSystemUnitPath(spec)
	st := Status{
		Enabled:    false,
		Scope:      ScopeSystem,
		Backend:    "linux-systemd-system",
		TargetPath: unitPath,
	}
	if raw, err := os.ReadFile(unitPath); err == nil {
		st.Command = ParseExecStartFromUnit(string(raw))
	}
	if hasSystemctl() {
		out, err := exec.Command("systemctl", "is-enabled", systemdUnitName(spec)).Output()
		state := strings.TrimSpace(string(out))
		if err == nil && (state == "enabled" || state == "enabled-runtime" || state == "static") {
			st.Enabled = true
			return st, nil
		}
		if state != "" && state != "not-found" && st.Command != "" {
			st.Detail = "systemd 状态: " + state
		}
		return st, nil
	}
	wantsLink := filepath.Join("/etc/systemd/system/multi-user.target.wants", systemdUnitName(spec))
	if _, err := os.Lstat(wantsLink); err == nil && st.Command != "" {
		st.Enabled = true
	}
	return st, nil
}

func enableLinuxSystemdUser(spec Spec) (Status, error) {
	unitPath, err := linuxUserUnitPath(spec)
	if err != nil {
		return Status{}, err
	}
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		return Status{}, fmt.Errorf("创建用户级 systemd 目录失败: %w", err)
	}
	if err := os.WriteFile(unitPath, []byte(RenderSystemdUnit(spec, false)), 0o644); err != nil {
		return Status{}, fmt.Errorf("写入用户级 systemd 服务文件失败: %w", err)
	}
	if out, err := exec.Command("systemctl", "--user", "daemon-reload").CombinedOutput(); err != nil {
		return Status{}, fmt.Errorf("systemctl --user daemon-reload 失败: %v: %s", err, strings.TrimSpace(string(out)))
	}
	args := []string{"--user", "enable"}
	if spec.StartNow {
		args = append(args, "--now")
	}
	args = append(args, systemdUnitName(spec))
	if out, err := exec.Command("systemctl", args...).CombinedOutput(); err != nil {
		return Status{}, fmt.Errorf("systemctl --user enable 失败: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return queryLinuxSystemdUser(spec)
}

func disableLinuxSystemdUser(spec Spec) (Status, error) {
	unitPath, err := linuxUserUnitPath(spec)
	if err != nil {
		return Status{}, err
	}
	if hasUserSystemd() {
		args := []string{"--user", "disable"}
		if spec.StartNow {
			args = append(args, "--now")
		}
		args = append(args, systemdUnitName(spec))
		_ = exec.Command("systemctl", args...).Run()
	}
	if err := os.Remove(unitPath); err != nil && !os.IsNotExist(err) {
		return Status{}, fmt.Errorf("删除用户级 systemd 服务文件失败: %w", err)
	}
	if hasUserSystemd() {
		_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
	}
	return queryLinuxSystemdUser(spec)
}

func queryLinuxSystemdUser(spec Spec) (Status, error) {
	unitPath, err := linuxUserUnitPath(spec)
	if err != nil {
		return Status{}, err
	}
	st := Status{
		Enabled:    false,
		Scope:      ScopeUser,
		Backend:    "linux-systemd-user",
		TargetPath: unitPath,
	}
	if raw, err := os.ReadFile(unitPath); err == nil {
		st.Command = ParseExecStartFromUnit(string(raw))
	}
	if hasUserSystemd() {
		out, err := exec.Command("systemctl", "--user", "is-enabled", systemdUnitName(spec)).Output()
		state := strings.TrimSpace(string(out))
		if err == nil && (state == "enabled" || state == "enabled-runtime" || state == "static") {
			st.Enabled = true
			return st, nil
		}
		if state != "" && state != "not-found" && st.Command != "" {
			st.Detail = "systemd --user 状态: " + state
		}
	}
	return st, nil
}

func enableLinuxXDG(spec Spec) (Status, error) {
	desktopPath, err := linuxXDGDesktopPath(spec)
	if err != nil {
		return Status{}, err
	}
	if err := os.MkdirAll(filepath.Dir(desktopPath), 0o755); err != nil {
		return Status{}, fmt.Errorf("创建 XDG autostart 目录失败: %w", err)
	}
	if err := os.WriteFile(desktopPath, []byte(RenderXDGDesktop(spec)), 0o644); err != nil {
		return Status{}, fmt.Errorf("写入 XDG autostart 文件失败: %w", err)
	}
	return queryLinuxXDG(spec)
}

func disableLinuxXDG(spec Spec) (Status, error) {
	desktopPath, err := linuxXDGDesktopPath(spec)
	if err != nil {
		return Status{}, err
	}
	if err := os.Remove(desktopPath); err != nil && !os.IsNotExist(err) {
		return Status{}, fmt.Errorf("删除 XDG autostart 文件失败: %w", err)
	}
	return queryLinuxXDG(spec)
}

func queryLinuxXDG(spec Spec) (Status, error) {
	desktopPath, err := linuxXDGDesktopPath(spec)
	if err != nil {
		return Status{}, err
	}
	st := Status{
		Enabled:    false,
		Scope:      ScopeUser,
		Backend:    "linux-xdg-autostart",
		TargetPath: desktopPath,
	}
	raw, err := os.ReadFile(desktopPath)
	if err != nil {
		if os.IsNotExist(err) {
			return st, nil
		}
		return st, err
	}
	enabled, cmd := ParseXDGDesktopStatus(string(raw))
	st.Enabled = enabled
	st.Command = cmd
	if !enabled && cmd != "" {
		st.Detail = "桌面自启动文件已标记为 Hidden=true 或 X-GNOME-Autostart-enabled=false"
	}
	return st, nil
}
