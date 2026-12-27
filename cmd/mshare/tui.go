package main

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/iGwkang/multi-share/internal/autostart"
	"github.com/iGwkang/multi-share/internal/core"
	"github.com/iGwkang/multi-share/internal/storage/clientdb"
	"github.com/iGwkang/multi-share/pkg/protocol"
	"github.com/spf13/cobra"
)

func newTUICmd() *cobra.Command {
	return &cobra.Command{
		Use:   "tui",
		Short: "启动四区域交互式终端面板",
		Run: func(cmd *cobra.Command, args []string) {
			eng, err := openEngine(true)
			if err != nil {
				printErrAndExit(err)
			}
			defer eng.Close()
			p := tea.NewProgram(initialTUIModel(eng), tea.WithAltScreen())
			if _, err := p.Run(); err != nil {
				printErrAndExit(err)
			}
		},
	}
}

type tickMsg time.Time

type domainShareItem struct {
	serverName string
	domainName string
	share      protocol.DomainShareView
}

type tuiModel struct {
	eng              *core.Engine
	focus            int // 0=服务端与域 1=域内分享 2=我的分享
	cursors          [3]int
	width            int
	height           int
	searching        bool
	searchQuery      string
	statusMsg        string
	autostartEnabled bool
	autostartKnown   bool
	tickCount        int
}

func initialTUIModel(eng *core.Engine) tuiModel {
	m := tuiModel{
		eng:       eng,
		statusMsg: "Tab 切区 | j/k 移动 | / 搜索 | y 复制链接 | r 续期 | d 删除 | a 自启动 | q 退出",
	}
	return m.refreshAutostartState()
}

func (m tuiModel) refreshAutostartState() tuiModel {
	spec, err := cliAutostartSpec(false)
	if err != nil {
		return m
	}
	if st, err := autostart.Query(spec); err == nil {
		m.autostartEnabled = st.Enabled
		m.autostartKnown = true
	}
	return m
}

func (m tuiModel) handleToggleAutostart() tuiModel {
	spec, err := cliAutostartSpec(false)
	if err != nil {
		m.statusMsg = fmt.Sprintf("自启动操作失败: %v", err)
		return m
	}
	cur, err := autostart.Query(spec)
	if err != nil {
		m.statusMsg = fmt.Sprintf("读取自启动状态失败: %v", err)
		return m
	}
	var st autostart.Status
	if cur.Enabled {
		st, err = autostart.Disable(spec)
	} else {
		st, err = autostart.Enable(spec)
	}
	if err != nil {
		m.statusMsg = fmt.Sprintf("切换开机自启动失败: %v", err)
		return m.refreshAutostartState()
	}
	m.autostartEnabled = st.Enabled
	m.autostartKnown = true
	if st.Enabled {
		m.statusMsg = fmt.Sprintf("已开启 CLI 开机自启动（%s）", st.Backend)
	} else {
		m.statusMsg = fmt.Sprintf("已关闭 CLI 开机自启动（%s）", st.Backend)
	}
	return m
}

func (m tuiModel) Init() tea.Cmd {
	return tea.Tick(1*time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m tuiModel) filteredDomainShares() []domainShareItem {
	kw := strings.ToLower(strings.TrimSpace(m.searchQuery))
	var out []domainShareItem
	for _, dv := range m.eng.ListDomainViews() {
		for _, sh := range dv.Shares {
			title := sh.Title
			if title == "" && sh.E2EEEnabled {
				title = "加密分享(E2EE)"
			}
			if kw != "" && !strings.Contains(strings.ToLower(title), kw) && !strings.Contains(strings.ToLower(dv.DomainName), kw) {
				continue
			}
			out = append(out, domainShareItem{
				serverName: dv.ServerName,
				domainName: dv.DomainName,
				share:      sh,
			})
		}
	}
	return out
}

func (m tuiModel) filteredMyShares() []clientdb.LocalShareRecord {
	m.eng.RefreshShareSources(context.Background())
	shares, _ := m.eng.DB().ListLocalShares(context.Background(), "all")
	kw := strings.ToLower(strings.TrimSpace(m.searchQuery))
	if kw == "" {
		return shares
	}
	var out []clientdb.LocalShareRecord
	for _, s := range shares {
		if strings.Contains(strings.ToLower(s.Title), kw) || strings.Contains(strings.ToLower(s.ShareID), kw) {
			out = append(out, s)
		}
	}
	return out
}

func (m tuiModel) currentListLen() int {
	switch m.focus {
	case 0:
		return len(m.eng.ListServerStatuses())
	case 1:
		return len(m.filteredDomainShares())
	case 2:
		return len(m.filteredMyShares())
	}
	return 0
}

func (m tuiModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
	case tickMsg:
		m.tickCount++
		if m.tickCount%5 == 0 {
			m = m.refreshAutostartState()
		}
		return m, tea.Tick(1*time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
	case tea.KeyMsg:
		key := msg.String()
		if m.searching {
			switch key {
			case "esc":
				m.searching = false
				m.searchQuery = ""
				m.statusMsg = "已清除搜索过滤"
			case "enter":
				m.searching = false
				m.statusMsg = fmt.Sprintf("搜索过滤: %q（按 / 修改，Esc 清除）", m.searchQuery)
			case "backspace":
				r := []rune(m.searchQuery)
				if len(r) > 0 {
					m.searchQuery = string(r[:len(r)-1])
				}
			default:
				if len([]rune(key)) == 1 {
					m.searchQuery += key
				}
			}
			m.cursors[1] = 0
			m.cursors[2] = 0
			return m, nil
		}

		switch key {
		case "ctrl+c", "q":
			return m, tea.Quit
		case "tab":
			m.focus = (m.focus + 1) % 3
		case "/":
			m.searching = true
			m.statusMsg = "输入搜索关键词，Enter 确认，Esc 取消"
		case "j", "down":
			n := m.currentListLen()
			if n > 0 && m.cursors[m.focus] < n-1 {
				m.cursors[m.focus]++
			}
		case "k", "up":
			if m.cursors[m.focus] > 0 {
				m.cursors[m.focus]--
			}
		case "y":
			m = m.handleCopyURL()
		case "r":
			m = m.handleRenewSelected()
		case "d", "x":
			m = m.handleDeleteSelected()
		case "a":
			m = m.handleToggleAutostart()
		}
	}
	return m, nil
}

func (m tuiModel) handleCopyURL() tuiModel {
	if m.focus == 1 {
		items := m.filteredDomainShares()
		idx := clampIdx(m.cursors[1], len(items))
		if idx < 0 {
			m.statusMsg = "当前没有可复制的域内分享"
			return m
		}
		u := items[idx].share.ShareBaseURL
		if err := copyToClipboard(u); err == nil {
			m.statusMsg = "已复制链接: " + u
		} else {
			m.statusMsg = "链接: " + u + "（剪贴板不可用）"
		}
		return m
	}
	if m.focus == 2 {
		items := m.filteredMyShares()
		idx := clampIdx(m.cursors[2], len(items))
		if idx < 0 {
			m.statusMsg = "当前没有可复制的本地分享"
			return m
		}
		targets, _ := m.eng.DB().ListShareTargets(context.Background(), items[idx].ShareID)
		seen := make(map[string]bool)
		var urls []string
		for _, t := range targets {
			u := t.ShareURL
			if u == "" {
				u = t.ShareBaseURL
			}
			if u != "" && !seen[u] {
				seen[u] = true
				urls = append(urls, u)
			}
		}
		if len(urls) == 0 {
			m.statusMsg = "该分享暂无已同步 URL"
			return m
		}
		joined := strings.Join(urls, "\n")
		if err := copyToClipboard(joined); err == nil {
			m.statusMsg = fmt.Sprintf("已复制 %d 条服务端链接: %s", len(urls), urls[0])
		} else {
			m.statusMsg = "链接: " + urls[0]
		}
		return m
	}
	m.statusMsg = "请先按 Tab 切至「域内分享」或「我的分享」再按 y 复制链接"
	return m
}

func (m tuiModel) handleRenewSelected() tuiModel {
	if m.focus != 2 {
		m.statusMsg = "已刷新 " + time.Now().Format("15:04:05") + "（切至「我的分享」按 r 可一键续期 7 天）"
		return m
	}
	items := m.filteredMyShares()
	idx := clampIdx(m.cursors[2], len(items))
	if idx < 0 {
		m.statusMsg = "没有可续期的分享"
		return m
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	urls, rebuilt, err := m.eng.RenewShare(ctx, items[idx].ShareID, "7d", true)
	if err != nil {
		m.statusMsg = "续期失败: " + err.Error()
		return m
	}
	if rebuilt {
		m.statusMsg = fmt.Sprintf("墓碑已清理，已重建 %d 条新链接（7d）", len(urls))
	} else {
		m.statusMsg = fmt.Sprintf("续期成功（7d，已保留原链接，共 %d 个服务端）", len(urls))
	}
	return m
}

func (m tuiModel) handleDeleteSelected() tuiModel {
	if m.focus != 2 {
		m.statusMsg = "请先按 Tab 切至「我的分享」再按 d 删除分享"
		return m
	}
	items := m.filteredMyShares()
	idx := clampIdx(m.cursors[2], len(items))
	if idx < 0 {
		m.statusMsg = "没有可删除的分享"
		return m
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	title := items[idx].Title
	if err := m.eng.DeleteShare(ctx, items[idx].ShareID); err != nil {
		m.statusMsg = "删除失败: " + err.Error()
		return m
	}
	if m.cursors[2] > 0 {
		m.cursors[2]--
	}
	m.statusMsg = "已删除分享: " + title
	return m
}

func (m tuiModel) View() string {
	border := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)
	activeBorder := border.BorderForeground(lipgloss.Color("63"))
	selStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("229")).Background(lipgloss.Color("57")).Bold(true)
	errStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("196"))

	totalW := m.width
	if totalW < 88 {
		totalW = 92
	}
	leftW := 32
	rightW := totalW - leftW - 6
	if rightW < 48 {
		rightW = 48
	}

	// 1. 左侧：服务端与域
	statuses := m.eng.ListServerStatuses()
	sel0 := clampIdx(m.cursors[0], len(statuses))
	var leftLines []string
	leftLines = append(leftLines, lipgloss.NewStyle().Bold(true).Render("服务端与域"))
	for i, s := range statuses {
		relayTag := "[仅P2P]"
		if s.Capabilities.RelayEnabled {
			relayTag = "[中转开]"
		}
		connMark := "○"
		if s.Connected {
			connMark = "●"
		}
		line := fmt.Sprintf("%s %s %s", connMark, s.Name, relayTag)
		if m.focus == 0 && i == sel0 {
			line = selStyle.Render("▸ " + line)
		} else {
			line = "  " + line
		}
		leftLines = append(leftLines, line)
		for _, dn := range s.Domains {
			leftLines = append(leftLines, "    └ "+dn)
		}
	}
	if len(statuses) == 0 {
		leftLines = append(leftLines, "(暂无服务端)")
	}
	leftStyle := border.Width(leftW).Height(18)
	if m.focus == 0 {
		leftStyle = activeBorder.Width(leftW).Height(18)
	}

	// 2. 主视图：域内在线节点与可见分享
	domainShares := m.filteredDomainShares()
	sel1 := clampIdx(m.cursors[1], len(domainShares))
	var mainLines []string
	title1 := "域内在线节点与分享"
	if m.searchQuery != "" {
		title1 += fmt.Sprintf(" [过滤:%s]", m.searchQuery)
	}
	mainLines = append(mainLines, lipgloss.NewStyle().Bold(true).Render(title1))
	for _, dv := range m.eng.ListDomainViews() {
		mainLines = append(mainLines, fmt.Sprintf("[%s / %s] 在线节点:%d", dv.ServerName, dv.DomainName, len(dv.Peers)))
	}
	for i, it := range domainShares {
		t := it.share.Title
		if t == "" && it.share.E2EEEnabled {
			t = "加密分享(E2EE)"
		}
		line := fmt.Sprintf("[%s] %s (%s, %s)", it.domainName, t, it.share.Kind, formatSizeTUI(it.share.TotalSize))
		if m.focus == 1 && i == sel1 {
			line = selStyle.Render("▸ " + line)
		} else {
			line = "  • " + line
		}
		mainLines = append(mainLines, line)
	}
	if len(domainShares) == 0 {
		mainLines = append(mainLines, "(暂未加入域或无符合条件的分享)")
	}
	mainStyle := border.Width(rightW).Height(10)
	if m.focus == 1 {
		mainStyle = activeBorder.Width(rightW).Height(10)
	}

	// 3. 我的分享
	myShares := m.filteredMyShares()
	sel2 := clampIdx(m.cursors[2], len(myShares))
	var mineLines []string
	mineLines = append(mineLines, lipgloss.NewStyle().Bold(true).Render("我的分享（y 复制 | r 续期7天 | d 删除）"))
	for i, s := range myShares {
		tag := s.Status
		if tag == "source_missing" {
			tag = errStyle.Render("源文件缺失")
		} else if tag == "source_modified" {
			tag = errStyle.Render("源文件变更")
		}
		line := fmt.Sprintf("[%s] %s (%s, %s)", tag, s.Title, s.VisibilityMode, formatSizeTUI(s.TotalSize))
		if m.focus == 2 && i == sel2 {
			line = selStyle.Render("▸ " + line)
		} else {
			line = "  • " + line
		}
		mineLines = append(mineLines, line)
	}
	if len(myShares) == 0 {
		mineLines = append(mineLines, "(暂无分享)")
	}
	mineStyle := border.Width(rightW).Height(7)
	if m.focus == 2 {
		mineStyle = activeBorder.Width(rightW).Height(7)
	}

	// 4. 底部状态栏（含活跃传输速率与链路）
	transferSummary := "传输: 空闲"
	if tasks, err := m.eng.ListTransferTasks(context.Background()); err == nil {
		activeCnt := 0
		var totalSpeed int64
		var modes []string
		for _, tk := range tasks {
			if tk.Status == "running" || tk.Status == "connecting" {
				activeCnt++
				totalSpeed += tk.SpeedBps
				if tk.TransportMode != "" {
					modes = append(modes, tk.TransportMode)
				}
			}
		}
		if activeCnt > 0 {
			transferSummary = fmt.Sprintf("活跃传输: %d [%s] %s/s", activeCnt, strings.Join(modes, ","), formatSizeTUI(totalSpeed))
		}
	}

	rightCol := lipgloss.JoinVertical(lipgloss.Left,
		mainStyle.Render(strings.Join(mainLines, "\n")),
		mineStyle.Render(strings.Join(mineLines, "\n")),
	)
	body := lipgloss.JoinHorizontal(lipgloss.Top, leftStyle.Render(strings.Join(leftLines, "\n")), rightCol)
	searchLine := ""
	if m.searching {
		searchLine = lipgloss.NewStyle().Foreground(lipgloss.Color("220")).Render("/ " + m.searchQuery + "_") + "\n"
	}
	autostartLabel := "自启动: 未知"
	if m.autostartKnown {
		if m.autostartEnabled {
			autostartLabel = "自启动: 开"
		} else {
			autostartLabel = "自启动: 关"
		}
	}
	footer := lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render(
		fmt.Sprintf("NodeID: %s | %s | %s | %s", m.eng.NodeID()[:12], autostartLabel, transferSummary, m.statusMsg),
	)
	return lipgloss.JoinVertical(lipgloss.Left, body, searchLine+footer)
}

func clampIdx(cur, n int) int {
	if n <= 0 {
		return -1
	}
	if cur < 0 {
		return 0
	}
	if cur >= n {
		return n - 1
	}
	return cur
}

func formatSizeTUI(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	units := []string{"B", "KiB", "MiB", "GiB"}
	v := float64(n)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

func copyToClipboard(text string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("clip")
	case "darwin":
		cmd = exec.Command("pbcopy")
	default:
		if _, err := exec.LookPath("wl-copy"); err == nil {
			cmd = exec.Command("wl-copy")
		} else if _, err := exec.LookPath("xclip"); err == nil {
			cmd = exec.Command("xclip", "-selection", "clipboard")
		} else if _, err := exec.LookPath("xsel"); err == nil {
			cmd = exec.Command("xsel", "--clipboard", "--input")
		} else {
			return fmt.Errorf("未找到系统剪贴板命令")
		}
	}
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}
